package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// RunCodeToolName is the tool a run with code mode on writes scripts with.
const RunCodeToolName = "run_code"

// CodeMode puts a run's tools behind run_code: a script the model writes
// calls them, and the model reads back one result. Nil leaves it off.
type CodeMode struct {
	Limits CodeLimits
	// Direct are tools kept beside run_code rather than in scripts, besides
	// Skill, SkillResource and read_output, which always are.
	Direct []string
}

// CodeLimits has no defaults, as MaxSteps has none: a zero refuses the run.
type CodeLimits struct {
	Wall         time.Duration // a cell start to end, its waits included
	Compute      time.Duration // the script's own time, paused while a call runs
	Memory       int64         // bytes, the runtime's to hold the cell to
	Source       int           // bytes of script
	Output       int           // bytes of value and logs in the result
	Bridge       int           // bytes of one call's arguments, and of its result
	CallsPerCell int
	CallsPerRun  int
}

// CodeRuntime runs one cell. Its error is a suspension, wrapping
// ErrSuspended, or the runtime itself failing; a script's own failure is a
// CellResult.
//
// The runtime defines one global function before it runs c.Prelude and then
// c.Source: __call(name, args), which sends args as JSON to h.Call and returns
// {ok: true, text} or {ok: false, error}. A suspension ends the cell instead.
// Date is frozen at c.Start and Math.random seeded from c.Seed.
type CodeRuntime interface {
	Run(ctx context.Context, c Cell, h CodeHost) (CellResult, error)
}

// CodeHost is the guest's only door out.
type CodeHost interface {
	// Call runs a tool by name. Its error is a failure the script sees as a
	// ToolError, or a suspension, which ends the cell.
	Call(ctx context.Context, name string, args json.RawMessage) (string, error)
}

type Cell struct {
	ID      string // the run_code call's id
	Source  string // the model's script: the body of an async function
	Prelude string // the SDK's JavaScript that defines tools and ToolError
	Start   time.Time
	Seed    int64
	Compute time.Duration
	Memory  int64
}

type CellStatus string

const (
	CellOK      CellStatus = "ok"
	CellError   CellStatus = "error"
	CellTimeout CellStatus = "timeout"
	CellLimit   CellStatus = "limit"
)

type CellResult struct {
	Status CellStatus
	Value  json.RawMessage // what the script returned, as JSON; empty for nothing
	Logs   string
	Error  *ScriptError
}

type ScriptError struct {
	Name    string `json:"name"`
	Message string `json:"message"`
	Frame   string `json:"frame,omitempty"`
}

// CallJournal keeps a cell's calls, so a cell run again after a suspension
// returns what its finished calls returned instead of calling them twice.
// It travels in the context; absent, cells are not durable.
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
}

type callJournalKey struct{}

func WithCallJournal(ctx context.Context, j CallJournal) context.Context {
	return context.WithValue(ctx, callJournalKey{}, j)
}

func CallJournalFrom(ctx context.Context) CallJournal {
	j, _ := ctx.Value(callJournalKey{}).(CallJournal)
	return j
}

// WithCode gives the runner the engine its runs' scripts run in. A run with
// Spec.Code and no engine is refused.
func (r *Runner) WithCode(rt CodeRuntime) *Runner {
	r.code = rt
	return r
}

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
		return fmt.Errorf("code mode is on, but its limits set no %s; none has a default", strings.Join(zero, ", "))
	}
	return nil
}

// alwaysDirect are the tools that are never reached from a script: they
// change what the model reads, not what the world holds.
var alwaysDirect = []string{SkillToolName, SkillResourceToolName, ReadOutputToolName}

// withCode puts the run's tools behind run_code, keeping the direct ones
// beside it. It runs last, so the tools a script reaches are the ones every
// other step already wrapped.
// search is the tool the run finds deferred tools with, empty when it sends
// them all.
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
	for _, t := range spec.Tools {
		if t.Name == RunCodeToolName {
			return Spec{}, fmt.Errorf("a tool is already named %q, which is the name code mode writes scripts with", t.Name)
		}
		if slices.Contains(direct, t.Name) {
			shown = append(shown, t)
		} else {
			guest = append(guest, t)
		}
	}
	for _, t := range guest {
		if clashes(t.Name, search) {
			return Spec{}, fmt.Errorf("a tool named %q clashes with tools.%s, which a script finds tools with", t.Name, t.Name)
		}
	}

	c := &coder{rt: rt, limits: spec.Code.Limits, guest: guest, search: search, emit: emit}
	c.byName = make(map[string]Tool, len(guest))
	for _, t := range guest {
		c.byName[t.Name] = t
	}
	c.prelude = prelude(guest, search)

	spec.Tools = slices.Concat(shown, wrap([]Tool{c.tool()}))
	spec.System = append(slices.Clone(spec.System), codeBlock(guest, search, spec.Code.Limits))
	return spec, nil
}

// clashes is whether a tool's name is one of the script's own helpers,
// which exist only when the run finds tools by search.
func clashes(name, search string) bool {
	if search == "" {
		return false
	}
	switch name {
	case "call", "describe":
		return true
	case "search":
		return search != "search"
	}
	return false
}

// coder is code mode for one run: its engine, its limits and its guest tools.
type coder struct {
	rt      CodeRuntime
	limits  CodeLimits
	guest   []Tool
	byName  map[string]Tool
	search  string
	prelude string
	emit    func(Event)

	mu    sync.Mutex
	calls int // across the run's cells
}

var runCodeSchema = `{"type":"object","properties":{` +
	`"source":{"type":"string","maxLength":%d,"description":"the script: the body of an async function; await each tools call; return its value"}},` +
	`"required":["source"],"additionalProperties":false}`

func (c *coder) tool() Tool {
	return Tool{
		Name: RunCodeToolName,
		Description: "Run a JavaScript script that calls your tools, as tools.<name>(args), and returns what you need. " +
			"Use it to make several calls, or to filter or combine results, in one step: only what the script " +
			"returns or logs comes back to you.",
		Schema: json.RawMessage(fmt.Sprintf(runCodeSchema, c.limits.Source)),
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
	journal := CallJournalFrom(ctx)
	start := time.Now()
	if journal != nil {
		var err error
		if start, err = journal.Open(ctx, id, start); err != nil {
			return "", fmt.Errorf("the script did not run: its record could not be opened: %w", err)
		}
	}

	h := &host{c: c, cell: id, journal: journal}
	cell := Cell{
		ID: id, Source: a.Source, Prelude: c.prelude, Start: start, Seed: seedOf(id),
		Compute: c.limits.Compute, Memory: c.limits.Memory,
	}
	wall, cancel := context.WithTimeout(ctx, c.limits.Wall)
	defer cancel()
	res, err := c.rt.Run(wall, cell, h)

	stop := h.stopped()
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case errors.Is(stop, ErrSuspended):
		return "", stop
	case stop != nil:
		res = CellResult{Status: CellError, Logs: res.Logs, Error: &ScriptError{Name: "RecordError", Message: stop.Error()}}
	case wall.Err() != nil:
		res = CellResult{
			Status: CellTimeout, Logs: res.Logs,
			Error: &ScriptError{Name: "TimeoutError", Message: fmt.Sprintf("the script ran past %s", c.limits.Wall)},
		}
	case err != nil:
		res = CellResult{Status: CellError, Logs: res.Logs, Error: &ScriptError{Name: "RuntimeError", Message: err.Error()}}
	}
	if why := h.limited(); why != "" {
		res.Status = CellLimit
		res.Error = &ScriptError{Name: "LimitError", Message: why}
	}
	return c.answer(res, h), nil
}

// answer is the cell's result as the model reads it, held to Output.
func (c *coder) answer(res CellResult, h *host) string {
	h.mu.Lock()
	out := cellOut{Status: res.Status, Error: res.Error, Calls: h.seq, Dropped: h.dropped}
	if res.Status != CellOK {
		out.Completed = slices.Clone(h.completed)
	}
	h.mu.Unlock()
	if out.Status == "" {
		out.Status = CellError
	}

	room := c.limits.Output
	value := res.Value
	if len(value) > room {
		out.Clipped = true
		cut, _ := json.Marshal(clip(string(value), room/2))
		value = cut
	}
	if len(value) > 0 {
		out.Value = value
		room -= len(value)
	}
	out.Logs = headTail(res.Logs, max(room, 0))
	b, _ := json.Marshal(out)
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

// seedOf is a cell's Math.random seed: the same on every run of the cell.
func seedOf(id string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(id))
	return int64(h.Sum64() >> 1)
}

// host is one cell's door to the run's tools.
type host struct {
	c       *coder
	cell    string
	journal CallJournal

	mu        sync.Mutex
	seq       int
	completed []completedCall
	dropped   int
	limit     string
	stop      error // a suspension, or a broken record: the cell ends
}

func (h *host) stopped() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stop
}

func (h *host) limited() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.limit
}

func (h *host) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	h.mu.Lock()
	if h.stop != nil {
		h.mu.Unlock()
		return "", h.stop
	}
	if h.limit != "" {
		h.mu.Unlock()
		return "", errors.New(h.limit)
	}
	h.seq++
	seq := h.seq
	h.mu.Unlock()

	if why := h.capped(seq, args); why != "" {
		h.mu.Lock()
		h.limit = why
		h.mu.Unlock()
		return "", errors.New(why)
	}

	call := ToolCall{ID: fmt.Sprintf("%s#%d", h.cell, seq), Name: name, Arguments: args}
	shown := Inner(call)

	if h.journal != nil {
		e, found, err := h.journal.Lookup(ctx, h.cell, seq)
		if err != nil {
			return "", h.halt(fmt.Errorf("the script's record could not be read at call %d: %w", seq, err))
		}
		switch {
		case found && e.Done:
			if e.Name != name || !sameJSON(e.Args, args) {
				return "", h.halt(fmt.Errorf("call %d is %s, but this script's record says %s: the script did not do the same thing again",
					seq, Inner(ToolCall{Name: name, Arguments: args}).Name, Inner(ToolCall{Name: e.Name, Arguments: e.Args}).Name))
			}
			h.done(seq, shown.Name, e.Failure == "")
			if e.Failure != "" {
				return "", errors.New(e.Failure)
			}
			return e.Output, nil
		case found && !e.Suspended:
			return "", h.halt(fmt.Errorf("call %d (%s) may or may not have happened: the worker stopped during it", seq, Inner(ToolCall{Name: e.Name, Arguments: e.Args}).Name))
		}
		if err := h.journal.Begin(ctx, h.cell, seq, name, args); err != nil {
			return "", h.halt(fmt.Errorf("call %d was not made: its record could not be written: %w", seq, err))
		}
	}

	h.c.emit(ToolCallEvent{ID: call.ID, Name: shown.Name, Arguments: shown.Arguments, ParentID: h.cell})
	started := time.Now()
	out, failure, files, suspended := h.invoke(ctx, call)
	if suspended != nil {
		if h.journal != nil {
			if err := h.journal.End(ctx, h.cell, seq, JournalEntry{Name: name, Args: args, Suspended: true}); err != nil {
				return "", h.halt(fmt.Errorf("call %d asked to wait, and its record could not be written: %w", seq, err))
			}
		}
		return "", h.halt(suspended)
	}
	h.c.emit(ToolResultEvent{ID: call.ID, Name: shown.Name, Output: out, Err: failure, Duration: time.Since(started), ParentID: h.cell})
	if h.journal != nil {
		e := JournalEntry{Name: name, Args: args, Done: true, Output: out, Failure: failure}
		if err := h.journal.End(ctx, h.cell, seq, e); err != nil {
			return "", h.halt(fmt.Errorf("call %d was made, but its record could not be written: %w", seq, err))
		}
	}
	h.mu.Lock()
	h.dropped += files
	h.mu.Unlock()
	h.done(seq, shown.Name, failure == "")
	if failure != "" {
		return "", errors.New(failure)
	}
	return out, nil
}

// capped is why a call may not be made, or empty.
func (h *host) capped(seq int, args json.RawMessage) string {
	l := h.c.limits
	h.c.mu.Lock()
	h.c.calls++
	run := h.c.calls
	h.c.mu.Unlock()
	switch {
	case seq > l.CallsPerCell:
		return fmt.Sprintf("a script makes %d calls at most", l.CallsPerCell)
	case run > l.CallsPerRun:
		return fmt.Sprintf("this task's scripts make %d calls at most between them", l.CallsPerRun)
	case len(args) > l.Bridge:
		return fmt.Sprintf("a call's arguments were %d bytes; a script sends %d at most", len(args), l.Bridge)
	}
	return ""
}

func (h *host) halt(err error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stop = err
	return err
}

func (h *host) done(seq int, name string, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.completed = append(h.completed, completedCall{Seq: seq, Tool: name, OK: ok})
}

// invoke makes one of the script's calls, as a pattern makes the model's.
func (h *host) invoke(ctx context.Context, call ToolCall) (out, failure string, files int, suspended error) {
	t, ok := h.c.byName[call.Name]
	if !ok {
		return "", fmt.Sprintf("there is no tool named %q a script can call", call.Name), 0, nil
	}
	r, callable, err := t.Call(WithToolCallID(ctx, call.ID), call.Arguments)
	switch {
	case !callable:
		return "", fmt.Sprintf("the tool %q cannot be called here", call.Name), 0, nil
	case errors.Is(err, ErrSuspended):
		return "", "", 0, err
	case err != nil:
		if s := err.Error(); s != "" {
			return "", s, 0, nil
		}
		return "", "the tool failed and said nothing about it", 0, nil
	case len(r.Output) > h.c.limits.Bridge:
		return "", fmt.Sprintf("the result was %d bytes; a script reads %d at most", len(r.Output), h.c.limits.Bridge), 0, nil
	}
	return r.Output, "", len(r.Attach), nil
}

// sameJSON is whether two arguments say the same, whatever their spacing or
// key order.
func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return string(a) == string(b)
	}
	xa, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return string(xa) == string(yb)
}
