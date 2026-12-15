package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// RunCodeToolName is the tool a run with code mode on writes scripts with.
const RunCodeToolName = "run_code"

// CodeMode puts a run's tools behind run_code: a script the model writes
// calls them, and the model reads back one result. Nil leaves it off.
type CodeMode struct {
	Limits CodeLimits
	// Direct are tools kept beside run_code rather than in scripts, besides
	// Skill, SkillResource and read_output, which always are. A name no tool
	// of the run has is passed over, so one list serves every run. The
	// Discovery.Search tool named here is, in a run that finds tools by
	// search, the model's and a script's both: a script still finds tools
	// with it, as tools.search.
	Direct []string
}

// CodeLimits has no defaults, as MaxSteps has none: a zero or a negative
// refuses the run.
type CodeLimits struct {
	Wall    time.Duration // a script start to end, its calls' waits included: the context's deadline
	Compute time.Duration // the script's own time, paused while a call runs: the runtime's to hold it to
	Memory  int64         // bytes: the runtime's to hold it to
	Source  int           // bytes of script
	Output  int           // bytes of the whole result the model reads: 256 at least
	Bridge  int           // bytes of one call's arguments, and of its result
	// CallsPerCell is the most calls one script makes, and CallsPerRun the
	// most this run's scripts make between them. A run resumed after a wait
	// starts its count again; a call replayed from the record is not counted.
	CallsPerCell int
	CallsPerRun  int
}

// CodeRuntime runs one cell. A script's own failure is a CellResult; the
// error is the runtime failing, or the cell ended because a call asked to
// wait, which the SDK knows from the host and needs no error for.
//
// The runtime defines one global function before it runs c.Prelude and then
// c.Source: __call(name, args), which sends args as JSON to h.Call and returns
// {ok: true, text} or {ok: false, error}. Once a call has asked to wait, the
// script should end; every later call fails. It calls h.Call one call at a
// time, in the order the script makes them, and freezes Date at c.Start and
// seeds Math.random from c.Seed, so the same script runs the same way again.
type CodeRuntime interface {
	Run(ctx context.Context, c Cell, h CodeHost) (CellResult, error)
}

// CodeHost is the guest's only door out.
type CodeHost interface {
	// Call runs a tool by name. Its error is a failure the script sees as a
	// ToolError.
	Call(ctx context.Context, name string, args json.RawMessage) (string, error)
}

// Cell is one script to run: the run_code call's.
type Cell struct {
	ID      string // the run_code call's id
	Source  string // the model's script: the body of an async function
	Prelude string // the SDK's JavaScript that defines tools and ToolError
	Start   time.Time
	Seed    int64
	Compute time.Duration // CodeLimits.Compute
	Memory  int64         // CodeLimits.Memory
}

// CellStatus is how a script ended.
type CellStatus string

const (
	CellOK      CellStatus = "ok"      // it returned
	CellError   CellStatus = "error"   // it threw, did not parse, or could not run
	CellTimeout CellStatus = "timeout" // it ran past Wall or Compute
	CellLimit   CellStatus = "limit"   // it passed a cap on memory, calls or bytes
)

// CellResult is a script's outcome, as a runtime reports it.
type CellResult struct {
	Status CellStatus
	Value  json.RawMessage // what the script returned, as JSON; empty for nothing
	Logs   string
	Error  *ScriptError
}

// ScriptError is a script's error as the model reads it.
type ScriptError struct {
	Name    string `json:"name"`
	Message string `json:"message"`
	Frame   string `json:"frame,omitempty"`
}

// The names of the errors the SDK gives a script, beside its own.
const (
	recordErrorName  = "RecordError"
	timeoutErrorName = "TimeoutError"
	runtimeErrorName = "RuntimeError"
	limitErrorName   = "LimitError"
	waitErrorName    = "WaitError"
)

// CallJournal keeps a cell's calls as each begins and ends. It travels in the
// context, as a run's session does. Without one, a script cannot wait: a call
// that asks to fails the script instead.
//
// What a journal keeps, and whether a cell may run again from it, is the
// journal's to choose. One that keeps results lets a cell run again after a
// call asked to wait return what its finished calls returned instead of
// making them twice: Begin writes over an entry that asked to wait, and End
// over its Begin. One that keeps less, say only enough to tell what a stopped
// script did, refuses: Lookup returns an error for any call it holds, and the
// script stops there with nothing made again.
//
// A journal is one run's, and its cells are keyed by CellKey, so a run's
// call ids must be unique, as a gate's approval already needs: two run_code
// calls with one id and one script would share a record.
type CallJournal interface {
	// Open is when the cell first started, recording now if it never did.
	Open(ctx context.Context, cell string, now time.Time) (time.Time, error)
	Lookup(ctx context.Context, cell string, seq int) (JournalEntry, bool, error)
	Begin(ctx context.Context, cell string, seq int, name string, args json.RawMessage) error
	End(ctx context.Context, cell string, seq int, e JournalEntry) error
}

// JournalEntry is one call of a cell. Begun and never ended, it is neither
// Done nor Suspended: the worker stopped mid-call.
type JournalEntry struct {
	Name string
	Args json.RawMessage
	Done bool
	// Suspended is a call that asked to wait: it was not made, and the cell's
	// next run makes it.
	Suspended bool
	Output    string
	Failure   string
	Files     int // files the tool returned, which a script is not passed
}

type callJournalKey struct{}

// WithCallJournal is ctx carrying the journal its scripts' calls are kept in.
func WithCallJournal(ctx context.Context, j CallJournal) context.Context {
	return context.WithValue(ctx, callJournalKey{}, j)
}

// CallJournalFrom is the journal ctx carries, or nil.
func CallJournalFrom(ctx context.Context) CallJournal {
	j, _ := ctx.Value(callJournalKey{}).(CallJournal)
	return j
}

// WithCode gives the runner the engine its runs' scripts run in, as part of
// wiring it: call it before the runner serves a run, not beside one. A run
// with Spec.Code and no engine is refused.
func (r *Runner) WithCode(rt CodeRuntime) *Runner {
	r.code = rt
	return r
}

// minOutput is the least Output a result fits in once everything that can
// be cut is: its status, its counts and an error's empty fields.
const minOutput = 256

func (l CodeLimits) check() error {
	var zero []string
	for _, f := range []struct {
		name string
		ok   bool
	}{
		{"Wall", l.Wall > 0},
		{"Compute", l.Compute > 0},
		{"Memory", l.Memory > 0},
		{"Source", l.Source > 0},
		{"Output", l.Output > 0},
		{"Bridge", l.Bridge > 0},
		{"CallsPerCell", l.CallsPerCell > 0},
		{"CallsPerRun", l.CallsPerRun > 0},
	} {
		if !f.ok {
			zero = append(zero, f.name)
		}
	}
	if len(zero) > 0 {
		return fmt.Errorf("code mode is on, but its limits set no %s above zero; none has a default", strings.Join(zero, ", "))
	}
	if l.Output < minOutput {
		return fmt.Errorf("code mode's Output is %d bytes; a result needs %d at least", l.Output, minOutput)
	}
	return nil
}

// alwaysDirect are the tools that are never reached from a script: they
// change what the model reads, not what the world holds.
var alwaysDirect = []string{SkillToolName, SkillResourceToolName, ReadOutputToolName}

// withCode puts the run's tools behind run_code, keeping the direct ones
// beside it. It runs last, so the tools a script reaches are the ones every
// other step already wrapped.
//
// search is the tool the run finds deferred tools with, empty when it sends
// them all; emit tells the script's calls; wrap is what every other tool of
// the run went through, for run_code itself.
func withCode(spec Spec, search string, rt CodeRuntime, emit func(Event), wrap func([]Tool) []Tool) (Spec, error) {
	if spec.Code == nil {
		return spec, nil
	}
	if rt == nil {
		return Spec{}, errors.New("code mode is on, but this runner was given no CodeRuntime; give it one with WithCode")
	}
	if err := spec.Code.Limits.check(); err != nil {
		return Spec{}, err
	}

	direct := slices.Concat(alwaysDirect, spec.Code.Direct)
	var shown, guest []Tool
	var finder Tool
	searchDirect := false
	for _, t := range spec.Tools {
		if t.Name == RunCodeToolName {
			return Spec{}, fmt.Errorf("a tool is already named %q, which is the name code mode writes scripts with", t.Name)
		}
		switch {
		case search != "" && t.Name == search && slices.Contains(direct, t.Name):
			// A search tool the caller keeps direct is the model's, and a
			// script's still, as tools.search. In a run that does not find
			// tools by search it is a direct tool like any other.
			finder, searchDirect = t, true
			shown = append(shown, withScriptNote(t))
		case slices.Contains(direct, t.Name):
			shown = append(shown, t)
		default:
			guest = append(guest, t)
		}
	}
	for _, t := range guest {
		switch {
		case t.Name == "__proto__":
			return Spec{}, fmt.Errorf("a tool is named %q, which a script cannot be given: it would replace the tools object's prototype", t.Name)
		case slices.Contains(helperNames(search), t.Name) && t.Name != search:
			return Spec{}, fmt.Errorf("a tool named %q clashes with tools.%s, which a script finds tools with", t.Name, t.Name)
		}
	}

	c := &coder{rt: rt, limits: spec.Code.Limits, search: search, emit: emit, byName: make(map[string]Tool, len(guest)+1)}
	sc := &codeNames{access: make(map[string]string, len(guest)), tools: make(map[string]Tool, len(guest)), search: search}
	for _, t := range guest {
		c.byName[t.Name] = t
		sc.access[t.Name] = scriptCall(t.Name, search)
		// describe_tools and call_tool reach tools found by search, which
		// only a script calls: called directly, they are told where they are.
		if search != "" && (t.Name == DescribeToolsName || t.Name == CallToolName) {
			continue
		}
		sc.tools[t.Name] = directTool(t, sc.access[t.Name])
	}
	if searchDirect {
		c.byName[finder.Name] = finder
	}
	c.prelude = prelude(guest, search)

	spec.Tools = slices.Concat(shown, wrap([]Tool{c.tool()}))
	spec.System = append(slices.Clone(spec.System), codeBlock(guest, search, searchDirect, spec.Code.Limits))
	spec.codeNames = sc
	return spec, nil
}

// withScriptNote is the search tool as the model is given it in code mode.
// A tool it finds is run only from a script, so its description says so:
// without the note the model calls a found tool directly, and is told
// there is none.
func withScriptNote(t Tool) Tool {
	t.Description = strings.TrimRightFunc(t.Description, unicode.IsSpace) + "\n\nCall a tool it finds from " +
		RunCodeToolName + ", in a script: as tools.<name>(args) if run_code lists it, or as tools.call(name, args)."
	return t
}

// scriptCall is how a script calls a tool, for telling the model that
// called it directly: the helpers for describe_tools and call_tool, which
// the code block names, or the tool's own binding.
func scriptCall(name, search string) string {
	switch {
	case search != "" && name == DescribeToolsName:
		return "tools.describe(names)"
	case search != "" && name == CallToolName:
		return "tools.call(name, args)"
	}
	return jsAccess(name) + "(args)"
}

// helperNames are the script's own names for the tools that find tools,
// which it has only when the run finds them by search.
func helperNames(search string) []string {
	if search == "" {
		return nil
	}
	return []string{"search", "describe", "call"}
}

// coder is code mode for one run: its engine, its limits and its guest tools.
type coder struct {
	rt      CodeRuntime
	limits  CodeLimits
	byName  map[string]Tool
	search  string
	prelude string
	emit    func(Event)

	mu    sync.Mutex
	calls int // made by this run's scripts, replays not counted
}

// spend takes one call from the run's budget, for a call about to be made.
func (c *coder) spend() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.calls >= c.limits.CallsPerRun {
		return fmt.Errorf("this run's scripts make %d calls at most between them", c.limits.CallsPerRun)
	}
	c.calls++
	return nil
}

const runCodeSchemaFmt = `{"type":"object","properties":{` +
	`"source":{"type":"string","description":"the script, %d bytes at most: the body of an async function; ` +
	`await each tools call; return its value"}},"required":["source"],"additionalProperties":false}`

func (c *coder) tool() Tool {
	return Tool{
		Name: RunCodeToolName,
		Description: "Run a JavaScript script that calls your tools, as tools.<name>(args), and returns what you need. " +
			"Use it to make several calls, or to filter or combine results, in one step: only what the script " +
			"returns or logs comes back to you.",
		Schema: json.RawMessage(fmt.Sprintf(runCodeSchemaFmt, c.limits.Source)),
		Invoke: c.run,
	}
}

// cellOut is run_code's answer to the model.
type cellOut struct {
	Status    CellStatus      `json:"status"`
	Value     json.RawMessage `json:"value,omitempty"`
	Clipped   bool            `json:"clipped,omitempty"`
	Error     *ScriptError    `json:"error,omitempty"`
	Calls     int             `json:"calls"`
	Completed []completedCall `json:"completed,omitempty"`
	Dropped   int             `json:"files_dropped,omitempty"`
	Logs      string          `json:"logs,omitempty"`
}

type completedCall struct {
	Seq  int    `json:"seq"`
	Tool string `json:"tool"`
	OK   bool   `json:"ok"`
}

func (c *coder) run(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Source string `json:"source"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", fmt.Errorf("the arguments are not what %s takes, a source: %w", RunCodeToolName, err)
	}
	if strings.TrimSpace(a.Source) == "" {
		return "", errors.New("there is no script to run; write one in source")
	}
	if len(a.Source) > c.limits.Source {
		return "", fmt.Errorf("the script is %d bytes; one is %d at most, so do less in it", len(a.Source), c.limits.Source)
	}

	id := ToolCallID(ctx)
	key := CellKey(id, a.Source)
	journal := CallJournalFrom(ctx)
	start := time.Now()
	if journal != nil {
		var err error
		if start, err = journal.Open(ctx, key, start); err != nil {
			return "", fmt.Errorf("the script did not run: its record could not be opened: %w", err)
		}
	}

	h := &host{c: c, cell: id, key: key, journal: journal}
	cell := Cell{
		ID: id, Source: a.Source, Prelude: c.prelude, Start: start, Seed: seedOf(key),
		Compute: c.limits.Compute, Memory: c.limits.Memory,
	}
	wall, cancel := context.WithTimeout(ctx, c.limits.Wall)
	defer cancel()
	res, err := c.rt.Run(wall, cell, h)

	stop := h.stopped()
	var named *stopError
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case errors.Is(stop, ErrSuspended):
		return "", stop
	case wall.Err() != nil && (err != nil || res.Status == ""):
		res = CellResult{Status: CellTimeout, Logs: res.Logs, Error: &ScriptError{
			Name: timeoutErrorName, Message: fmt.Sprintf("the script ran past %s", c.limits.Wall),
		}}
	case errors.As(stop, &named):
		res = CellResult{Status: CellError, Logs: res.Logs, Error: &ScriptError{Name: named.name, Message: named.Error()}}
	case err != nil:
		res = CellResult{Status: CellError, Logs: res.Logs, Error: &ScriptError{Name: runtimeErrorName, Message: err.Error()}}
	}
	if why := h.limited(); why != nil {
		res.Status = CellLimit
		res.Error = &ScriptError{Name: limitErrorName, Message: why.Error()}
	}
	return c.answer(res, h), nil
}

// CellKey is the key a cell's calls are recorded under: its run_code call's
// id and its script, so a provider that reuses an id for another script
// starts another cell. A caller reads the record of an open run_code call by
// it, as when telling the model what a stopped worker's script had done.
func CellKey(id, source string) string {
	sum := sha256.Sum256([]byte(source))
	return id + "@" + hex.EncodeToString(sum[:8])
}

// seedOf is a cell's Math.random seed: the same on every run of the cell.
func seedOf(key string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	return int64(h.Sum64() >> 1)
}

// The most of a script's error the model reads, field by field.
const (
	errorNameMax    = 64
	errorMessageMax = 1000
	errorFrameMax   = 200
)

// answer is the cell's result as the model reads it, the whole of it held to
// Output: a value is given half of it at most, the logs what is left, cut at
// the head and the tail, and the value is cut further only if that is not
// enough; then the list of finished calls goes, and the error is cut.
func (c *coder) answer(res CellResult, h *host) string {
	if len(res.Value) > 0 && !json.Valid(res.Value) {
		// A value the runtime broke is dropped; a script that otherwise
		// finished failed, and one that already failed keeps why.
		res.Value = nil
		if res.Status == CellOK {
			res.Status, res.Error = CellError, &ScriptError{Name: runtimeErrorName, Message: "the script's value could not be read as JSON"}
		}
	}
	out := h.report(res.Status)
	if res.Error != nil {
		out.Error = &ScriptError{
			Name:    clip(res.Error.Name, errorNameMax),
			Message: clip(res.Error.Message, errorMessageMax),
			Frame:   clip(res.Error.Frame, errorFrameMax),
		}
	}
	if out.Status == "" {
		out.Status = CellError
	}
	out.Value, out.Logs = res.Value, res.Logs
	if len(out.Value) > c.limits.Output/2 {
		cut, _ := json.Marshal(clip(string(out.Value), c.limits.Output/4))
		out.Value, out.Clipped = cut, true
	}

	b, _ := json.Marshal(out)
	for len(b) > c.limits.Output {
		over := len(b) - c.limits.Output
		switch e := out.Error; {
		case out.Logs != "":
			out.Logs = headTail(out.Logs, max(len(out.Logs)-over, 0))
		case len(out.Value) > 0:
			text := string(out.Value)
			if out.Clipped {
				_ = json.Unmarshal(out.Value, &text)
			}
			cut := clip(text, max(len(text)-over-1, 0))
			out.Value, out.Clipped = nil, true
			if cut != "" {
				out.Value, _ = json.Marshal(cut)
			}
		case out.Completed != nil:
			out.Completed = nil
		case e != nil && e.Frame != "":
			e.Frame = clip(e.Frame, max(len(e.Frame)-over, 0))
		case e != nil && e.Message != "":
			e.Message = clip(e.Message, max(len(e.Message)-over, 0))
		case e != nil && e.Name != "":
			e.Name = clip(e.Name, max(len(e.Name)-over, 0))
		default:
			return string(b) // what is left is under minOutput
		}
		b, _ = json.Marshal(out)
	}
	return string(b)
}

// headTail keeps the start and the end of s within n bytes.
func headTail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	const gap = "\n…\n"
	if n <= len(gap) {
		return clip(s, n)
	}
	half := (n - len(gap)) / 2
	tail := s[len(s)-half:]
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return clip(s, half) + gap + tail
}
