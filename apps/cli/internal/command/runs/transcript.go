package runs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/ui"
)

const (
	textEvent = "text"

	fallbackWidth = 100
	maxArg        = 60
	maxValue      = 60
	previewLines  = 5
	graphTool     = "graph"
	delegateTool  = "delegate"
	planTool      = "plan"
	searchTool    = "web_search"
	fetchTool     = "web_fetch"
	runCodeTool   = "run_code"
	nested        = "  "

	bullet     = "⏺"
	elbow      = "  ⎿  "
	underElbow = "     "
	clearLine  = "\r\x1b[2K"
)

// paint is the styling a transcript applies, as functions so a test can see
// exactly where each style starts and ends.
type paint struct {
	mark, strong, code, muted, ok, warn, err func(string) string
}

func paintOf(s *ui.Styles) paint {
	return paint{
		mark: render(s.Mark), strong: render(s.Strong), code: render(s.Code),
		muted: render(s.Muted), ok: render(s.OK), warn: render(s.Warn), err: render(s.Err),
	}
}

func render(style lipgloss.Style) func(string) string {
	return func(s string) string { return style.Render(s) }
}

// transcript prints a run's events the way a person reads a conversation: a
// header, each tool call with its result beneath it, the answer, and one line
// saying how it ended. Every value in it came from the run, so each passes
// through cli.Lines or cli.Line before it is styled — styling never sees a
// byte the terminal would act on.
type transcript struct {
	w       io.Writer
	paint   paint
	width   int
	tty     bool
	verbose bool
	team    string

	printed bool
	live    bool
	err     error

	awaiting bool
	lastCall string
	calls    map[string]string

	// indent is what each line starts with while a script's call prints;
	// cell is the script whose calls were printed last, with nothing else
	// since, so its own result follows them without repeating its call;
	// headed is whether they sit under an "in script" line rather than the
	// script's own call, which its result then repeats.
	indent string
	cell   string
	headed bool

	// plan is the plan event that arrived while its own call waited for its
	// result, printed under that result rather than between the two.
	plan    []planEntry
	planned bool

	step      int
	steps     int
	stepShown bool
	tokens    int64

	// speaking is whether streamed text is mid-line on screen; said is the
	// text since the last call, which is the answer once the run ends.
	speaking bool
	said     strings.Builder

	// working is whether the last line was a step for the person's computer.
	working bool
}

// team is the team as it was typed, for the command a delegation's result
// names to read its child.
func newTranscript(w io.Writer, styles *ui.Styles, verbose bool, team string) *transcript {
	return &transcript{
		w: w, paint: paintOf(styles), width: ui.Width(w, fallbackWidth),
		tty: ui.IsTerminal(w), verbose: verbose, team: team,
		calls: map[string]string{},
	}
}

func (t *transcript) write(s string) {
	if t.err != nil {
		return
	}
	_, t.err = io.WriteString(t.w, s)
}

func (t *transcript) line(s string) {
	if s != "" {
		s = t.indent + s
	}
	t.write(s + "\n")
}

// settle takes the "running…" line back off the screen. Only a terminal ever
// has one: anywhere else \r and an erase are bytes in a log.
func (t *transcript) settle() {
	if t.live {
		t.write(clearLine)
		t.live = false
	}
}

// block starts something new: a blank line after whatever came before. It
// clears cell, headed and awaiting, so a result printed later repeats its
// call line, and a script's result its own.
func (t *transcript) block() {
	t.working = false
	t.cell, t.headed = "", false
	t.awaiting = false
	t.settle()
	t.showStep()
	if t.printed {
		t.line("")
	}
	t.printed = true
}

func (t *transcript) event(f frame, p payload) error {
	if t.speaking && f.event != textEvent {
		t.line("")
		t.speaking = false
	}
	switch f.event {
	case textEvent:
		t.text(p.Text)
	case "started":
		t.started(p)
	case "resumed":
		t.block()
		t.line(t.paint.muted("↻ resumed after " + strconv.Itoa(p.Messages) + " messages"))
	case "step":
		t.showStep()
		t.step, t.stepShown = p.Step, false
		t.working = t.working && !t.verbose // under --verbose the step has a line of its own
		t.steps = max(t.steps, p.Step)
	case "usage":
		t.tokens += p.InputTokens + p.OutputTokens
		if t.verbose {
			t.stepShown = true
			t.block()
			t.line(t.paint.muted(t.clip(t.stepName() + " · " + usageText(p))))
		}
	case "tool_call":
		// What it said before a call was on the way; the answer comes after.
		t.said.Reset()
		t.call(p)
	case "tool_result":
		t.result(p)
	case "delegated":
		// The child of a delegate call still running; its report names it too.
	case planTool:
		if t.awaiting {
			t.plan, t.planned = p.Items, true
			break
		}
		t.block()
		t.line(t.paint.mark(bullet) + " " + planTool)
		t.preview(planRows(p.Items), func(s string) string { return s })
	case "tool_unavailable":
		t.block()
		t.line(t.paint.warn(t.clip("⚠ " + cli.Line(p.Name) + " unavailable: " + cli.Line(p.Reason))))
	case "compacted":
		t.compacted(p)
	case "wrap_up":
		t.block()
		why := "asked to finish"
		switch p.Reason {
		case "budget":
			why = "token budget nearly spent"
		case "time":
			why = "time nearly up"
		case "steps":
			why = "steps nearly used up"
		case "stuck":
			why = "it got no further"
		case "asked":
			why = "its question waits for an answer"
		}
		t.line(t.paint.warn(t.clip("⚠ wrapping up · " + why)))
	case "approval_requested":
		t.approvalRequested(p)
	case "approval_prompted":
		t.approvalPrompted(p)
	case "reported":
		t.reportRead(p)
	case "approval_decided":
		t.approvalDecided(p)
	case waitingEvent:
		t.waiting(p)
	case "file_sent":
		t.fileSent(p)
	case "said":
		t.toldPerson(p)
	case "ui":
		// The A2UI message is for a client that draws it: the dashboard, or a
		// channel's text. A line says it was shown.
		t.block()
		t.line(t.paint.mark("›") + " " + t.clipAfter("› ", "showed the person a surface"))
	case "asked":
		t.asked(p)
	case "answered":
		t.answered(p)
	case "device":
		t.worked(p)
	case finishedEvent, endEvent:
	default:
		t.block()
		t.line(t.paint.muted(t.clip(strings.TrimSpace(cli.Line(f.event) + " " + cli.Line(f.data)))))
	}
	return t.err
}

// approvalRequested is a call held for a person: what it is, what it would
// do, the four characters that answer it in a chat, and the command that does.
func (t *transcript) approvalRequested(p payload) {
	t.block()
	t.settle()
	head := "? approval needed · " + cli.Line(p.Tool)
	if p.Class != "" {
		head += " (" + cli.Line(p.Class) + ")"
	}
	t.line(t.paint.warn(t.clip(head)))
	if p.Summary != "" {
		t.line(elbow + t.clipAfter(elbow, cli.Line(p.Summary)))
	}
	t.howToAnswer(p)
	if at, err := time.Parse(time.RFC3339, p.ExpiresAt); err == nil {
		t.line(t.paint.muted(underElbow + "expires " + at.UTC().Format("2006-01-02 15:04 UTC")))
	}
}

// approvalPrompted is a request a delegate working in the background put to
// the person through this run: who asks, for what, and how to answer it. The
// delegate waits for the answer; this run does not.
func (t *transcript) approvalPrompted(p payload) {
	t.block()
	t.settle()
	head := "? " + delegate(p.Agent) + ", in the background, needs approval"
	if tool := cli.Line(p.Tool); tool != "" {
		head += " · " + tool
	}
	t.line(t.paint.warn(t.clip(head)))
	t.howToAnswer(p)
}

// delegate names a delegate in the background by its agent, safe to print;
// a brain that sent none names it plainly.
func delegate(agent string) string {
	if who := cli.Line(agent); who != "" {
		return who
	}
	return "a delegate"
}

// howToAnswer is how a request is answered: the four characters in a chat,
// and the command.
func (t *transcript) howToAnswer(p payload) {
	if p.Code != "" {
		t.line(t.paint.muted(t.clip(underElbow + "reply " + cli.Line(p.Code) + " in chat")))
	}
	if p.ApprovalID != "" {
		t.line(t.paint.muted(t.clip(underElbow + "`oa approvals approve " + cli.Line(t.team) + " " + cli.Line(p.ApprovalID) + "`")))
	}
}

// reportRead is a delegate's report this run read, the delegate having run in
// the background: which one, for which call, and where to read its run.
func (t *transcript) reportRead(p payload) {
	t.block()
	line := "read " + delegate(p.Agent) + "'s report"
	if p.CallID != "" {
		line += " (call " + cli.Line(p.CallID) + ")"
	}
	t.line(t.paint.mark("↩") + " " + t.clipAfter("↩ ", line))
	if p.RunID != "" {
		t.line(t.paint.muted(t.clip(underElbow + "`oa runs get " + cli.Line(t.team) + " " + cli.Line(p.RunID) + "`")))
	}
}

// waiting is the run stopping for an answer, with what the agent said about
// it in its own words. The stream stays open: the run carries on once the
// answer is in.
func (t *transcript) waiting(p payload) {
	t.block()
	t.line(t.paint.warn("⏸ waiting " + waitedFor(p.Reason)))
	for _, l := range answer(t.paint, p.Said) {
		t.line(strings.TrimRight("  "+l, " "))
	}
}

// fileSent is a file the run handed its person, with the line it wrote for
// it under it.
func (t *transcript) fileSent(p payload) {
	t.block()
	if p.File == nil {
		t.line(t.paint.muted("↗ sent a file"))
		return
	}
	t.line(t.paint.mark("↗") + " " + t.clipAfter("↗ ", "sent "+cli.Line(p.File.Filename)+
		" ("+cli.Line(p.File.MediaType)+", "+sizeOf(p.File.Size)+")"))
	if p.Caption != "" {
		t.line(elbow + t.clipAfter(elbow, cli.Line(p.Caption)))
	}
}

// asked is a question the run asked its person, the brain's text made safe
// like an answer's.
func (t *transcript) asked(p payload) {
	t.block()
	t.line(t.paint.warn("?") + " " + t.clipAfter("? ", "asked the person"))
	for _, l := range answer(t.paint, p.Question) {
		t.line(strings.TrimRight("  "+l, " "))
	}
}

// worked is a step for the person's computer, as the agent wrote it, right under
// the one before it. A look there is a call as well, which has its line already.
func (t *transcript) worked(p payload) {
	if p.Do == "" {
		return
	}
	if !t.working {
		t.block()
	}
	t.working = true
	t.line(t.paint.mark("›") + " " + t.clipAfter("› ", "on the person's computer: "+cli.Line(p.Do)))
}

// answered is how a question ended. The answer itself is the person's
// message in the conversation, which a run's events do not carry.
func (t *transcript) answered(p payload) {
	t.block()
	switch p.Status {
	case "answered":
		t.line(t.paint.mark("✓") + " the person answered")
	case "expired":
		t.line(t.paint.muted("· nobody answered in time"))
	default:
		t.line(t.paint.muted("· the question was " + cli.Line(p.Status)))
	}
}

// toldPerson is what the run told its person while it worked, the brain's text
// made safe like an answer's.
func (t *transcript) toldPerson(p payload) {
	t.block()
	t.line(t.paint.mark("›") + " " + t.clipAfter("› ", "told the person"))
	for _, l := range answer(t.paint, p.Text) {
		t.line(strings.TrimRight("  "+l, " "))
	}
}

// approvalDecided says how a request ended: who answered and where, or that
// nobody did. A decision the brain made for itself carries no person.
func (t *transcript) approvalDecided(p payload) {
	t.block()
	text := cli.Line(p.Decision)
	switch p.Decision {
	case "approved", "denied":
		if p.Scope == "run" {
			text += " for the rest of the run"
		}
		if p.By != "" {
			text += " by " + cli.Line(p.By)
		}
		if p.Via != "" {
			text += " via " + cli.Line(p.Via)
		}
	case "expired":
		text = "expired, nobody answered in time"
	case "cancelled":
		text = "cancelled, the run no longer needs an answer"
	}
	if p.Superseded {
		text += " (superseded)"
	}
	style := t.paint.ok
	if p.Decision != "approved" {
		style = t.paint.warn
	}
	t.line(style(t.clip("◆ " + text)))
}

// compacted says how much of the run's context was set aside, and with -v the
// start of the summary that replaced it.
func (t *transcript) compacted(p payload) {
	t.block()
	if p.Error != "" {
		t.line(t.paint.warn(t.clip("⚠ compaction failed, the request went out whole: " + cli.Line(p.Error))))
		return
	}
	var parts []string
	if p.Folded > 0 {
		parts = append(parts, plural(p.Folded, "message")+" folded")
	}
	if p.Cleared > 0 {
		parts = append(parts, plural(p.Cleared, "old result")+" cleared")
	}
	line := "↧ compacted · " + strings.Join(parts, ", ") +
		" (≈" + approxTokens(p.Before) + " → " + approxTokens(p.After) + " tokens)"
	t.line(t.paint.muted(t.clip(line)))
	if !t.verbose || p.Summary == "" {
		return
	}
	for i, l := range strings.Split(strings.TrimSpace(p.Summary), "\n") {
		if i == 3 {
			t.line(t.paint.muted(t.clip("  …")))
			break
		}
		t.line(t.paint.muted(t.clip("  " + cli.Line(l))))
	}
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

// approxTokens is a token estimate as a person reads one: 101k, 950.
func approxTokens(n int) string {
	if n >= 1000 {
		return strconv.Itoa((n+500)/1000) + "k"
	}
	return strconv.Itoa(n)
}

func (t *transcript) started(p payload) {
	t.block()
	head := t.paint.strong(clipRunes(cli.Line(p.Agent), maxValue))
	for _, s := range []string{p.Model, p.Pattern} {
		if s != "" { // a yes that the brain took itself has neither
			head += t.paint.muted(" · ") + clipRunes(cli.Line(s), maxValue)
		}
	}
	t.line(head)
	if len(p.Tools) > 0 {
		t.line(t.paint.muted(t.clip("  tools " + cli.Line(strings.Join(p.Tools, ", ")))))
	}
	if len(p.Skills) > 0 {
		t.line(t.paint.muted(t.clip("  skills " + cli.Line(strings.Join(p.Skills, ", ")))))
	}
}

// text writes a piece of a streamed reply as it comes, with what a terminal
// would obey taken out, as the answer is.
func (t *transcript) text(s string) {
	if !t.speaking {
		t.block()
		t.write(t.paint.mark(bullet) + " ")
		t.speaking = true
	}
	t.said.WriteString(s)
	t.write(strings.Join(cli.Lines(s), "\n  "))
}

func (t *transcript) stepName() string {
	if t.step == 0 {
		return "usage"
	}
	return "step " + strconv.Itoa(t.step)
}

// showStep prints a step that has not been shown yet, under --verbose: one
// whose usage never came, before whatever the step did next.
func (t *transcript) showStep() {
	if !t.verbose || t.step == 0 || t.stepShown {
		return
	}
	t.stepShown = true
	t.block()
	t.line(t.paint.muted(t.stepName()))
}

func usageText(p payload) string {
	text := cli.Grouped(p.InputTokens) + " in / " + cli.Grouped(p.OutputTokens) + " out"
	if p.CachedInputTokens > 0 {
		text += " · " + cli.Grouped(p.CachedInputTokens) + " cached"
	}
	return text
}

func (t *transcript) call(p payload) {
	if p.Parent != "" {
		t.nestedCall(p)
		return
	}
	t.block()
	text := t.callLine(p)
	t.line(text)
	t.calls[p.ID] = text
	t.awaiting, t.lastCall = true, p.ID
	if p.Name == runCodeTool && t.verbose {
		for _, row := range sourceRows(p.Arguments) {
			t.line(t.paint.muted(strings.TrimRight(underElbow+row, " ")))
		}
	}
	if t.tty {
		t.write(t.paint.muted(elbow + "running…"))
		t.live = true
	}
}

// nestedCall is a call a script made, printed under its script: right under
// it while the script runs, or under a line naming it when the script had
// ended, as an approved call made after the wait is.
func (t *transcript) nestedCall(p payload) {
	t.settle()
	// Read before showStep, which may start a block of its own.
	under := t.awaiting && t.lastCall == p.Parent
	t.showStep()
	if t.cell != p.Parent {
		if under {
			t.awaiting = false
		} else {
			t.block()
			t.scriptHeader(p.Parent)
		}
	}
	t.cell = p.Parent
	t.indent = nested
	text := t.callLine(p)
	t.line(text)
	t.indent = ""
	t.calls[p.ID] = text
	t.awaiting, t.lastCall = true, p.ID
}

// scriptHeader names the script the calls under it belong to, when its own
// call line is not right above them.
func (t *transcript) scriptHeader(cell string) {
	t.line(t.paint.muted(t.clip("in script " + cli.Line(cell) + ":")))
	t.headed = true
}

func (t *transcript) callLine(p payload) string {
	args := p.Arguments
	switch p.Name {
	case delegateTool:
		args = briefOf(args)
	case planTool:
		// The whole list is the checklist printed under the result.
		args = ""
	case runCodeTool:
		return t.paint.mark(bullet) + strings.TrimPrefix(t.clip(bullet+" "+runCodeTool+"("+scriptSize(args)+")"), bullet)
	}
	text := t.clip(bullet + " " + cli.Line(p.Name) + "(" + arguments(args) + ")")
	return t.paint.mark(bullet) + strings.TrimPrefix(text, bullet)
}

// result goes straight under its call when nothing came between them. When
// another call did — the model asked for two tools at once — the call is
// repeated so the result is never read as the wrong one's.
func (t *transcript) result(p payload) {
	switch {
	case t.awaiting && t.lastCall == p.ID:
		t.settle()
	case p.Parent == "" && t.cell != "" && t.cell == p.ID && !t.headed:
		// Its calls were the last thing printed, under its own call line:
		// the result closes them.
		t.settle()
	default:
		// Only the script's own calls came between: it still reads as theirs.
		among := p.Parent != "" && t.cell == p.Parent
		headed := t.headed
		t.block()
		head, ok := t.calls[p.ID]
		if !ok {
			head = t.callLine(payload{Name: p.Name})
		}
		if p.Parent != "" {
			if among {
				// Still under its script's header, if it had one: the
				// script's own result must repeat its call all the same.
				t.headed = headed
			} else {
				t.scriptHeader(p.Parent)
			}
			t.indent = nested
		}
		t.line(head)
	}
	delete(t.calls, p.ID)
	t.awaiting = false
	if p.Parent != "" {
		t.cell = p.Parent
		t.indent = nested
		defer func() { t.indent = "" }()
	} else {
		t.cell = ""
	}

	tail := " · " + took(time.Duration(p.DurationMS)*time.Millisecond)
	if p.Truncated {
		tail += " · truncated by the brain"
	}

	if p.Error != "" {
		lines := trimBlank(cli.Lines(p.Error))
		if len(lines) == 0 {
			lines = []string{"failed"}
		}
		t.line(elbow + t.paint.err(t.clipAfter(elbow+tail, lines[0])) + t.paint.muted(tail))
		t.preview(lines[1:], t.paint.err)
		return
	}

	summary, rows := describe(p)
	if c, ok := cellIn(p.Output); ok && p.Name == runCodeTool {
		summary, rows = cellRows(c)
	}
	if r, ok := reportIn(p.Output); ok && p.Name == delegateTool {
		summary, rows = t.reported(r)
	}
	if pg, ok := pageIn(p.Output); ok && p.Name == fetchTool && t.verbose {
		rows = trimBlank(cli.Lines(pg.body))
	}
	if p.Name == planTool && t.planned {
		rows = planRows(t.plan)
		t.plan, t.planned = nil, false
	}
	t.line(elbow + t.clipAfter(elbow+tail, summary) + t.paint.muted(tail))
	t.preview(rows, func(s string) string { return s })
}

// preview prints the first few lines of a result, or all of them under
// --verbose, and says how many it left out.
func (t *transcript) preview(rows []string, style func(string) string) {
	shown := rows
	if !t.verbose && len(rows) > previewLines {
		shown = rows[:previewLines]
	}
	for _, row := range shown {
		if t.verbose {
			t.line(strings.TrimRight(underElbow+style(row), " "))
			continue
		}
		t.line(strings.TrimRight(underElbow+style(t.clipAfter(underElbow, row)), " "))
	}
	if hidden := len(rows) - len(shown); hidden > 0 {
		t.line(t.paint.muted(underElbow + "… +" + strconv.Itoa(hidden) + " lines (oa runs events --verbose to see all)"))
	}
}

// briefOf is a delegate call's arguments cut to whom it asked and what for:
// the rest of the brief is in the child's own input. Arguments that are not a
// JSON object are left for arguments to show as they are.
func briefOf(raw string) string {
	pairs, ok := inOrder(strings.TrimSpace(raw))
	if !ok {
		return raw
	}
	kept := make([]string, 0, 2)
	for _, kv := range pairs {
		if kv[0] == "agent" || kv[0] == "objective" {
			key, _ := json.Marshal(kv[0])
			kept = append(kept, string(key)+":"+kv[1])
		}
	}
	return "{" + strings.Join(kept, ",") + "}"
}

type report struct{ agent, run, status, body string }

var reportHead = regexp.MustCompile(`^<report agent="([^"]*)" run="([^"]*)" status="([^"]*)" end="([^"]*)">\n`)

// reportIn reads a delegate's output as the envelope the brain wraps a
// child's answer in. The body ends only at the closing tag carrying the
// envelope's own end, which the child never saw.
func reportIn(output string) (report, bool) {
	m := reportHead.FindStringSubmatch(output)
	if m == nil {
		return report{}, false
	}
	closing := "\n</report end=\"" + m[4] + "\">"
	if !strings.HasSuffix(output, closing) || len(output) < len(m[0])+len(closing) {
		return report{}, false
	}
	return report{
		agent:  html.UnescapeString(m[1]),
		run:    m[2],
		status: m[3],
		body:   output[len(m[0]) : len(output)-len(closing)],
	}, true
}

// reported is a delegate's report as how its child ended, the command that
// reads the child's run, and the child's answer beneath.
func (t *transcript) reported(r report) (string, []string) {
	summary := cli.Line(r.agent) + " " + cli.Line(r.status) +
		" · oa runs events " + cli.Line(t.team) + " " + cli.Line(r.run)
	return summary, trimBlank(cli.Lines(r.body))
}

// describe is a tool's output as a summary line and the rows under it.
func describe(p payload) (string, []string) {
	switch p.Name {
	case graphTool:
		if summary, rows, ok := graphRows(p.Output); ok {
			return summary, rows
		}
	case searchTool:
		if summary, rows, ok := searchRows(p.Output); ok {
			return summary, rows
		}
	case fetchTool:
		if pg, ok := pageIn(p.Output); ok {
			return pageRow(pg), nil
		}
	}

	text := p.Output
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var pretty bytes.Buffer
		if json.Indent(&pretty, []byte(trimmed), "", "  ") == nil {
			text = pretty.String()
		}
	}

	lines := trimBlank(cli.Lines(text))
	switch len(lines) {
	case 0:
		return "no output", nil
	case 1:
		return lines[0], nil
	default:
		return strconv.Itoa(len(lines)) + " lines", lines
	}
}

type graphHit struct {
	Kind  string  `json:"kind"`
	Name  string  `json:"name"`
	Score float64 `json:"score"`
	Path  []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"path"`
}

// graphRows reads the graph tool's {results: [...]} as aligned rows: kind,
// name, score, and the path that led to a match when it is more than the node
// itself. Output that is not that shape is not a graph result, and is shown
// like any other.
func graphRows(output string) (string, []string, bool) {
	var out struct {
		Results *[]graphHit `json:"results"`
	}
	if err := json.Unmarshal([]byte(output), &out); err != nil || out.Results == nil {
		return "", nil, false
	}

	hits := *out.Results
	if len(hits) == 0 {
		return "nothing in reach matched", nil, true
	}

	cells := make([][]string, 0, len(hits))
	widths := make([]int, 3)
	for _, h := range hits {
		row := []string{
			clipRunes(cli.Line(h.Kind), maxValue),
			clipRunes(cli.Line(h.Name), maxValue),
			strconv.FormatFloat(h.Score, 'f', 3, 64),
		}
		for i, cell := range row {
			widths[i] = max(widths[i], lipgloss.Width(cell))
		}
		if len(h.Path) > 1 {
			steps := make([]string, 0, len(h.Path)-1)
			for _, s := range h.Path[1:] {
				steps = append(steps, clipRunes(cli.Line(s.Kind), maxValue)+" "+clipRunes(cli.Line(s.Name), maxValue))
			}
			row = append(row, "via "+strings.Join(steps, ", "))
		}
		cells = append(cells, row)
	}

	rows := make([]string, 0, len(cells))
	for _, row := range cells {
		var b strings.Builder
		for i, cell := range row {
			if i > 0 {
				b.WriteString("  ")
			}
			b.WriteString(cell)
			if i < len(widths) && i < len(row)-1 {
				b.WriteString(strings.Repeat(" ", widths[i]-lipgloss.Width(cell)))
			}
		}
		rows = append(rows, b.String())
	}

	noun := " results"
	if len(hits) == 1 {
		noun = " result"
	}
	return strconv.Itoa(len(hits)) + noun, rows, true
}

// planRows is a plan as a checklist: ☑ done, ◐ in progress, ☐ anything
// else. Each item's text is the model's, one cleaned line.
func planRows(items []planEntry) []string {
	rows := make([]string, 0, len(items))
	for _, it := range items {
		mark := "☐"
		switch it.Status {
		case "done":
			mark = "☑"
		case "in_progress":
			mark = "◐"
		}
		rows = append(rows, mark+" "+cli.Line(it.Text))
	}
	return rows
}

var searchHead = regexp.MustCompile(`^<search_results query="([^"]*)" end="([^"]*)">\n`)

// searchRows reads web_search's envelope as one row per hit, title — url.
// The list ends only at the closing tag carrying the envelope's own end; a
// page's title or address is cleaned before a terminal sees it. Output that
// is not the envelope is not a search result, and is shown like any other.
func searchRows(output string) (string, []string, bool) {
	m := searchHead.FindStringSubmatch(output)
	if m == nil {
		return "", nil, false
	}
	closing := "\n</search_results end=\"" + m[2] + "\">"
	if !strings.HasSuffix(output, closing) || len(output) < len(m[0])+len(closing) {
		return "", nil, false
	}

	var rows []string
	title, field := "", 0
	for _, line := range strings.Split(output[len(m[0]):len(output)-len(closing)], "\n") {
		number, rest, numbered := strings.Cut(line, ". ")
		switch {
		case numbered && number != "" && strings.Trim(number, "0123456789") == "":
			title, field = html.UnescapeString(rest), 0
		case strings.HasPrefix(line, "   ") && field == 0:
			rows = append(rows, cli.Line(title)+" — "+cli.Line(html.UnescapeString(line[3:])))
			field++
		}
	}

	switch len(rows) {
	case 0:
		return "no results", nil, true
	case 1:
		return "1 result", rows, true
	default:
		return strconv.Itoa(len(rows)) + " results", rows, true
	}
}

type page struct {
	url, title, body string
	cut              bool
}

var (
	pageHead   = regexp.MustCompile(`^<page url="([^"]*)" title="([^"]*)" end="([^"]*)">\n`)
	pageTagEsc = regexp.MustCompile(`(?i)&lt;(/?page)`)
)

// pageCuts are the brain's cut lines: at 32 KiB of what the model reads, and
// at 2 MiB of the page when the plain fetch stopped there. A line the page
// wrote itself arrives escaped with a backslash, so it matches neither.
var pageCuts = []string{
	"\n[the page was cut at 32 KiB]",
	"\n[the page was cut: only its first 2 MiB were read]",
}

// pageIn reads web_fetch's envelope. The page ends only at the closing tag
// carrying the envelope's own end; both attributes are escaped in full by the
// brain, and the body has only the tags' < escaped.
func pageIn(output string) (page, bool) {
	m := pageHead.FindStringSubmatch(output)
	if m == nil {
		return page{}, false
	}
	closing := "\n</page end=\"" + m[3] + "\">"
	if !strings.HasSuffix(output, closing) || len(output) < len(m[0])+len(closing) {
		return page{}, false
	}
	body := output[len(m[0]) : len(output)-len(closing)]
	cut := false
	for _, line := range pageCuts {
		if trimmed, ok := strings.CutSuffix(body, line); ok {
			body, cut = trimmed, true
			break
		}
	}
	return page{
		url:   html.UnescapeString(m[1]),
		title: html.UnescapeString(m[2]),
		body:  pageTagEsc.ReplaceAllString(body, "<$1"),
		cut:   cut,
	}, true
}

// pageRow is a page as title — url · size, and whether the brain cut it. A
// page chose its title and its address, so both are cleaned.
func pageRow(pg page) string {
	row := cli.Line(pg.url)
	if pg.title != "" {
		row = cli.Line(pg.title) + " — " + row
	}
	row += " · " + sizeOf(len(pg.body))
	if pg.cut {
		row += " · cut"
	}
	return row
}

func sizeOf(n int) string {
	if n < 1024 {
		return strconv.Itoa(n) + " B"
	}
	return strconv.Itoa((n+512)/1024) + " KiB"
}

// finish prints the answer, when there is one, and how the run ended.
// waited is the reason of the run's last wait, for one that waits. unread is
// what to say when the run could not be read for its answer.
func (t *transcript) finish(status, failure, waited string, run *client.Run, unread string) error {
	t.block()

	switch client.RunStatus(status) {
	case client.RunStatusSucceeded:
		// An answer streamed as it was written is on screen already.
		streamed := run != nil && run.Output != nil && t.said.Len() > 0 &&
			strings.TrimSpace(t.said.String()) == strings.TrimSpace(*run.Output)
		if run != nil && run.Output != nil && !streamed {
			if lines := answer(t.paint, *run.Output); len(lines) > 0 {
				t.line(bullet + " " + lines[0])
				for _, l := range lines[1:] {
					t.line(strings.TrimRight("  "+l, " "))
				}
				t.line("")
			}
		}
		if unread != "" {
			t.line(t.paint.muted(t.clip(unread)))
			t.line("")
		}
		t.line(t.paint.ok(t.clip("✓ succeeded" + t.stats(run))))
	case client.RunStatusFailed:
		text := "✗ failed"
		if failure != "" {
			text += ": " + cli.Line(failure)
		}
		t.line(t.paint.err(t.clip(text)))
	case client.RunStatusCancelled:
		t.line(t.paint.warn("■ cancelled"))
	case client.RunStatusQueued, client.RunStatusRunning:
		t.line(t.paint.warn("? the stream ended with the run still " + status))
	case client.RunStatusWaiting:
		t.line(t.paint.warn(t.clip("⏸ the run is waiting " + waitedFor(waited))))
	default:
		t.line(t.paint.warn(t.clip("? the run ended as " + cli.Line(status))))
	}
	return t.err
}

func (t *transcript) stats(run *client.Run) string {
	var parts []string
	switch {
	case t.steps == 1:
		parts = append(parts, "1 step")
	case t.steps > 1:
		parts = append(parts, strconv.Itoa(t.steps)+" steps")
	}

	tokens := t.tokens
	if run != nil && run.InputTokens+run.OutputTokens > 0 {
		tokens = run.InputTokens + run.OutputTokens
	}
	if tokens > 0 {
		parts = append(parts, cli.Grouped(tokens)+" tokens")
	}

	if run != nil && run.StartedAt != nil && run.FinishedAt != nil && !run.FinishedAt.Before(*run.StartedAt) {
		parts = append(parts, took(run.FinishedAt.Sub(*run.StartedAt)))
	}

	if len(parts) == 0 {
		return ""
	}
	return " · " + strings.Join(parts, " · ")
}

// close leaves the screen clean when following stops before the end.
func (t *transcript) close() {
	t.settle()
}

func (t *transcript) clip(s string) string {
	return clipWidth(s, max(t.width-len(t.indent), 1))
}

// clipAfter cuts s to the columns left once prefix is on the line, and the
// indent of a script's call before it.
func (t *transcript) clipAfter(prefix, s string) string {
	return clipWidth(s, max(t.width-len(t.indent)-lipgloss.Width(prefix), 1))
}

// arguments is a tool call's JSON arguments as name: value pairs, in the
// order the model wrote them. Arguments that are not a JSON object — cut off
// by the brain, say — are shown as they are.
func arguments(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return ""
	}

	pairs, ok := inOrder(trimmed)
	if !ok {
		return clipRunes(cli.Line(trimmed), maxArg)
	}
	parts := make([]string, 0, len(pairs))
	for _, kv := range pairs {
		parts = append(parts, clipRunes(cli.Line(kv[0]), maxArg)+": "+argument(json.RawMessage(kv[1])))
	}
	return strings.Join(parts, ", ")
}

func inOrder(s string) ([][2]string, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}

	var pairs [][2]string
	for dec.More() {
		tok, err := dec.Token()
		key, isKey := tok.(string)
		if err != nil || !isKey {
			return nil, false
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, false
		}
		pairs = append(pairs, [2]string{key, string(value)})
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return pairs, true
}

func argument(value json.RawMessage) string {
	var s string
	if json.Unmarshal(value, &s) == nil {
		return `"` + clipRunes(cli.Line(s), maxArg) + `"`
	}
	var compact bytes.Buffer
	if json.Compact(&compact, value) != nil {
		return clipRunes(cli.Line(string(value)), maxArg)
	}
	return clipRunes(cli.Line(compact.String()), maxArg)
}

// answer is the run's output as terminal lines: sanitised first, then light
// markdown — **bold**, `code`, # headings and fenced blocks. The order is the
// guard: markdown only ever wraps text the sanitiser has already passed, so a
// ** around an escape sequence styles what is left of it, never the escape.
func answer(p paint, text string) []string {
	lines := trimBlank(cli.Lines(text))
	out := make([]string, 0, len(lines))
	fenced := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "```"):
			fenced = !fenced
			out = append(out, p.muted(line))
		case fenced:
			out = append(out, p.code(line))
		default:
			if title, ok := heading(line); ok {
				out = append(out, p.strong(title))
				continue
			}
			out = append(out, inline(p, line))
		}
	}
	return out
}

// heading is a markdown heading's text, and whether the line is one.
func heading(line string) (string, bool) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 {
		return "", false
	}
	level := len(trimmed) - len(strings.TrimLeft(trimmed, "#"))
	if level == 0 || level > 6 {
		return "", false
	}
	rest := trimmed[level:]
	if rest != "" && rest[0] != ' ' {
		return "", false
	}
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(rest), "#")), true
}

func inline(p paint, line string) string {
	var b strings.Builder
	for line != "" {
		switch {
		case strings.HasPrefix(line, "**"):
			if end := strings.Index(line[2:], "**"); end > 0 && hugs(line[2:2+end]) {
				b.WriteString(p.strong(line[2 : 2+end]))
				line = line[4+end:]
				continue
			}
			b.WriteString("**")
			line = line[2:]
		case line[0] == '`':
			if end := strings.IndexByte(line[1:], '`'); end > 0 {
				b.WriteString(p.code(line[1 : 1+end]))
				line = line[2+end:]
				continue
			}
			b.WriteByte('`')
			line = line[1:]
		default:
			next := strings.IndexAny(line[1:], "*`")
			if next < 0 {
				b.WriteString(line)
				return b.String()
			}
			b.WriteString(line[:1+next])
			line = line[1+next:]
		}
	}
	return b.String()
}

// hugs is whether emphasis wraps text tightly, as markdown requires: "** a **"
// is two pairs of asterisks, not bold.
func hugs(s string) bool {
	return strings.TrimSpace(s) == s
}

func trimBlank(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// clipWidth cuts s to width columns, the last of them an ellipsis. s is plain
// text — it is measured before it is styled.
func clipWidth(s string, width int) string {
	if width <= 0 || lipgloss.Width(s) <= width {
		return s
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		w := lipgloss.Width(string(r))
		if used+w > width-1 {
			break
		}
		b.WriteRune(r)
		used += w
	}
	return b.String() + "…"
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func took(d time.Duration) string {
	switch {
	case d < time.Second:
		return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
	case d < time.Minute:
		return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + "s"
	default:
		return fmt.Sprintf("%dm %02ds", int(d/time.Minute), int(d%time.Minute/time.Second))
	}
}
