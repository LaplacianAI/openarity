package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

type EventStore interface {
	AppendRunEvent(ctx context.Context, arg db.AppendRunEventParams) (int32, error)
	// AppendPostEvent is AppendRunEvent for an event that is also a post:
	// what an agent said to its conversation, kept with the event.
	AppendPostEvent(ctx context.Context, arg db.AppendRunEventParams, kind, text string) (int32, error)
	AddRunUsage(ctx context.Context, arg db.AddRunUsageParams) (int64, error)
	// ConsumeSteer records the run taking the message behind a steer it read.
	ConsumeSteer(ctx context.Context, runID uuid.UUID) error
}

const (
	maxEventText = 64 << 10
	maxTokens    = harness.DefaultTokenBudget
)

var (
	ErrLostRun = errors.New("another worker holds this run now")
	ErrBudget  = errors.New("the run has spent its token budget")
)

type stepPayload struct {
	Step int `json:"step"`
}

type toolCallPayload struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Truncated bool   `json:"truncated"`
	// Parent is the run_code call whose script made this call; empty for
	// the model's own.
	Parent string `json:"parent,omitempty"`
}

type toolResultPayload struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Output     string `json:"output"`
	Error      string `json:"error,omitempty"`
	Truncated  bool   `json:"truncated"`
	DurationMS int64  `json:"duration_ms"`
	Parent     string `json:"parent,omitempty"`
}

type usagePayload struct {
	Model             string `json:"model"`
	InputTokens       int    `json:"input_tokens"`
	OutputTokens      int    `json:"output_tokens"`
	CachedInputTokens int    `json:"cached_input_tokens"`
	// CacheWriteTokens is the part of InputTokens the call wrote to the
	// provider's cache. The budget counts it in full, as any fresh token.
	CacheWriteTokens int `json:"cache_write_tokens,omitempty"`
	// Spent is the run's total as its budget counts it, a cached token as a
	// tenth of one: not input plus output.
	Spent int64 `json:"spent"`
}

// note is one of the brain's own events, written in turn with the agent's;
// done gets what the write returned. usage, when set, is tokens spent beside
// the run's loop (aside.go), counted as the loop's are, and kind is unused.
type note struct {
	kind    string
	payload any
	usage   *agent.UsageEvent
	// turned is that a turn is over and the run may stay for another: what it
	// wrote last is whole. With steps it does, and they are what that turn took.
	turned *int
	done   chan noteWritten
}

// busyCalls is what a run is busy in, for a side answer to know: each tool
// call it is making, from when the recorder holds the call to its result,
// and its wait on its model (modelWaitSince, zero while it is in a call):
//   - a step's start sets the wait, as the step's request is built;
//   - each usage sets it again, as another request may follow in the same
//     step (a cut-off answer carried on, or the step's own request after a
//     compaction's summary), so each request is measured on its own;
//   - the response's first top-level call clears it;
//   - the last open call's result sets it, as a request follows.
type busyCalls struct {
	mu             sync.Mutex
	modelWaitSince time.Time
	began          map[string]time.Time
	// held is work outside the loop's calls (hold), by its own number.
	held map[int]time.Time
	next int
	now  func() time.Time
}

func newBusyCalls(now func() time.Time) *busyCalls {
	return &busyCalls{began: map[string]time.Time{}, held: map[int]time.Time{}, now: now}
}

func (o *busyCalls) track(e agent.Event) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	// A script's calls are inside its own run_code call, which is the one
	// that is busy.
	switch e := e.(type) {
	case agent.StepEvent, agent.UsageEvent:
		o.modelWaitSince = o.now()
	case agent.ToolCallEvent:
		if e.ParentID == "" {
			o.began[e.ID] = o.now()
			o.modelWaitSince = time.Time{}
		}
	case agent.ToolResultEvent:
		if _, open := o.began[e.ID]; open {
			delete(o.began, e.ID)
			if len(o.began) == 0 {
				o.modelWaitSince = o.now()
			}
		}
	}
}

// waitingOnModel is when the run began waiting on its model; false is a run
// in a call, or one that has made no request yet. A run whose request fails
// ends, and its busy calls with it.
func (o *busyCalls) waitingOnModel() (time.Time, bool) {
	if o == nil {
		return time.Time{}, false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.modelWaitSince, !o.modelWaitSince.IsZero()
}

// waitedOnModelFor is whether the run has been waiting on its model for at
// least d, by now.
func (o *busyCalls) waitedOnModelFor(now time.Time, d time.Duration) bool {
	since, waiting := o.waitingOnModel()
	return waiting && now.Sub(since) >= d
}

// hold counts work outside the loop's calls as one open call, until the
// release it returns: a resume's catch-up, before which the run reads no
// message.
func (o *busyCalls) hold() (release func()) {
	if o == nil {
		return func() {}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.next++
	id := o.next
	o.held[id] = o.now()
	return func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		delete(o.held, id)
	}
}

// oldest is when the longest-running call, or held work, still open began;
// false is none.
func (o *busyCalls) oldest() (time.Time, bool) {
	if o == nil {
		return time.Time{}, false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	var first time.Time
	earliest := func(at time.Time) {
		if first.IsZero() || at.Before(first) {
			first = at
		}
	}
	for _, at := range o.began {
		earliest(at)
	}
	for _, at := range o.held {
		earliest(at)
	}
	return first, !first.IsZero()
}

// noteWritten is where a note was written: its seq, or why it was not.
type noteWritten struct {
	seq int32
	err error
}

const (
	// textFlushBytes and textFlushEvery are how much of a streamed reply is
	// held before it is written: often enough to read as it is typed, rarely
	// enough that a reply is tens of rows, not thousands.
	textFlushBytes = 512
	textFlushEvery = 250 * time.Millisecond
	// lineEnds are what ends a line or a sentence, in more scripts than ours.
	lineEnds = "\n.?!…।॥。！？؟۔։።"
)

// textPayload is a piece of the model's text or reasoning, in the order it
// was written, and the step whose model call wrote it.
type textPayload struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
	Step      int    `json:"step,omitempty"`
}

// The kinds a run's gathered writing is recorded as.
const (
	kindText      = "text"
	kindReasoning = "reasoning"
)

// record writes a run's events in order, as its only writer. When streams is
// set, the model's text and reasoning are written too, each gathered into
// events of its own kind; what is gathered is flushed before any other event,
// and before the other kind, so the two never share a row and each stays in
// order with the call it led to. When tell is set, the steps a person would
// follow are told to the run's conversation, each after the event it comes
// from is written. calls, when set, is told of each call and its result. A live
// run's text is written as it begins, and as each line or sentence of it ends;
// a step in it for the computer it works is an event of its own.
func record(ctx context.Context, s EventStore, runID uuid.UUID, l Lineage, lines *softLines, streams bool,
	tell func(seq int32, text string), events <-chan agent.Event, notes <-chan note, stop context.CancelCauseFunc,
	calls *busyCalls, works *computer,
) <-chan struct{} {
	done, worker := make(chan struct{}), l.Worker
	go func() {
		defer close(done)
		r := &recorder{ctx: ctx, s: s, runID: runID, worker: worker, live: l.Live, first: true, stop: stop, tell: tell}
		if works != nil {
			r.works, r.steps = works, &stepping{mark: works.mark}
		}
		var tick <-chan time.Time
		if streams {
			t := time.NewTicker(textFlushEvery)
			defer t.Stop()
			tick = t.C
		}
		for {
			select {
			case e, ok := <-events:
				if !ok {
					r.over()
					return
				}
				if kind, delta, writing := writingOf(e); writing {
					if streams {
						r.gather(kind, delta)
					}
					continue
				}
				switch e.(type) {
				case agent.ToolCallEvent, agent.StepEvent:
					// The reply before it was finished, and its last line with it.
					// Usage says nothing of that: a reply cut off at its token
					// limit has it too, and goes on where it stopped.
					r.lineEnded()
				}
				r.flush()
				e = lines.numbered(e)
				calls.track(e)
				if s, isStep := e.(agent.StepEvent); isStep {
					r.step, r.first = s.Step, true
				}
				if !r.lost {
					seq, err := recordOne(ctx, s, runID, worker, lines, e)
					r.failed(err)
					if call, isCall := e.(agent.ToolCallEvent); isCall && err == nil {
						r.told(call, seq)
					}
				}
			case n := <-notes:
				r.flush()
				if n.usage != nil {
					// Counted as the loop's, but a side answer never ends the
					// run: only a run this worker lost stops here. Over the
					// budget, the loop's own next usage ends it.
					err := recordUsage(ctx, s, runID, worker, lines, *n.usage)
					if errors.Is(err, ErrLostRun) {
						r.failed(err)
					}
					n.done <- noteWritten{err: err}
					continue
				}
				if n.turned != nil {
					r.lineEnded()
					r.flush()
					lines.turned(*n.turned)
					n.done <- noteWritten{}
					continue
				}
				// A run this worker lost refuses the write itself, with ErrLostRun.
				seq, err := appendEventSeq(ctx, s, runID, worker, n.kind, n.payload)
				n.done <- noteWritten{seq, err}
			case <-tick:
				r.flush()
			}
		}
	}()
	return done
}

type recorder struct {
	ctx    context.Context
	s      EventStore
	runID  uuid.UUID
	worker string
	live   bool      // whether someone hears it as it is written
	first  bool      // whether the step has written no word yet
	works  *computer // the computer it works, nil for none
	steps  *stepping // tells steps for that from words
	stop   context.CancelCauseFunc
	text   strings.Builder
	kind   string // what text holds: kindText or kindReasoning
	step   int    // the step the model call writing is in
	lost   bool

	// tell, when set, sends a step to the conversation.
	tell func(seq int32, text string)
}

// told tells the conversation of a call a person would follow. What the step
// wrote before it is not told: the model writes it before it knows it will
// call, and it is as often a note to itself as words to the person. The
// step's text with no call after it is the answer, which goes as the answer.
func (r *recorder) told(call agent.ToolCallEvent, seq int32) {
	if r.tell == nil {
		return
	}
	if line, ok := spoken(call); ok {
		r.tell(seq, line)
	}
}

// writingOf is the kind and piece of an event that is the model writing.
func writingOf(e agent.Event) (kind, delta string, ok bool) {
	switch e := e.(type) {
	case agent.TextEvent:
		return kindText, e.Delta, true
	case agent.ReasoningEvent:
		return kindReasoning, e.Delta, true
	}
	return "", "", false
}

func (r *recorder) gather(kind, delta string) {
	if r.steps != nil && kind == kindText {
		r.steps.add(delta, r.words, r.deviceStep)
		return
	}
	r.hold(kind, delta)
}

func (r *recorder) words(w string) { r.hold(kindText, w) }

// deviceStep writes a step for their computer, after the words before it.
func (r *recorder) deviceStep(step string) {
	r.flush()
	if !r.lost {
		r.failed(appendEvent(r.ctx, r.s, r.runID, r.worker, kindDevice, r.works.step(step)))
	}
}

// lineEnded is that the line being written has ended, though with no break.
func (r *recorder) lineEnded() {
	if r.steps != nil {
		r.steps.end(r.words, r.deviceStep)
	}
}

// over writes what is left once the loop is over. A step whose line never
// ended is not passed on: "press 1" may have been to become "press 12". That
// of an answer which came to its end is written by run, which knows.
func (r *recorder) over() {
	if r.steps != nil && !r.steps.step {
		r.lineEnded()
	}
	r.flush()
}

func (r *recorder) hold(kind, delta string) {
	if kind != r.kind {
		r.flush()
		r.kind = kind
	}
	r.text.WriteString(delta)
	// It is what is held that has to say something, and not the piece: a line may
	// end in one of its own.
	said := r.live && kind == kindText && (r.first || strings.ContainsAny(delta, lineEnds)) && strings.TrimSpace(r.text.String()) != ""
	if said || r.text.Len() >= textFlushBytes {
		r.flush()
		r.first = r.first && kind != kindText // long thoughts are no word yet
	}
}

// flush writes what is gathered so far, if anything.
func (r *recorder) flush() {
	if r.text.Len() == 0 {
		return
	}
	text, cut := clip(r.text.String())
	r.text.Reset()
	if r.lost {
		return
	}
	r.failed(appendEvent(r.ctx, r.s, r.runID, r.worker, r.kind, textPayload{Text: text, Truncated: cut, Step: r.step}))
}

// failed stops the run on a write that failed; a run another worker holds
// now is written to no more.
func (r *recorder) failed(err error) {
	if err == nil {
		return
	}
	r.lost = errors.Is(err, ErrLostRun)
	r.stop(err)
}

// recordOne writes one event and returns its seq: a tool call's is what a
// step told of it is named by. It is 0 for an event written as none.
func recordOne(ctx context.Context, s EventStore, runID uuid.UUID, worker string, lines *softLines, e agent.Event) (int32, error) {
	if call, ok := e.(agent.ToolCallEvent); ok {
		args, cut := clip(string(call.Arguments))
		return appendEventSeq(ctx, s, runID, worker, "tool_call", toolCallPayload{
			ID: call.ID, Name: call.Name, Arguments: args, Truncated: cut, Parent: call.ParentID,
		})
	}
	return 0, recordOther(ctx, s, runID, worker, lines, e)
}

func recordOther(ctx context.Context, s EventStore, runID uuid.UUID, worker string, lines *softLines, e agent.Event) error {
	switch e := e.(type) {
	case agent.StepEvent:
		if err := appendEvent(ctx, s, runID, worker, "step", stepPayload{Step: e.Step}); err != nil {
			return err
		}
		if wrap := lines.stepped(e.Step); wrap != nil {
			return appendEvent(ctx, s, runID, worker, "wrap_up", wrap)
		}
		lines.nudge(ctx)
		return nil
	case agent.ToolResultEvent:
		output, cutOutput := clip(e.Output)
		failure, cutError := clip(e.Err)
		return appendEvent(ctx, s, runID, worker, "tool_result", toolResultPayload{
			ID: e.ID, Name: e.Name, Output: output, Error: failure,
			Truncated: cutOutput || cutError, DurationMS: e.Duration.Milliseconds(), Parent: e.ParentID,
		})
	case agent.UsageEvent:
		return recordUsage(ctx, s, runID, worker, lines, e)
	case agent.SteerEvent:
		if err := s.ConsumeSteer(ctx, runID); err != nil {
			return fmt.Errorf("recording the message behind a steer: %w", err)
		}
		return nil
	case agent.SkippedEvent:
		reason, _ := clip(e.Reason)
		return appendEvent(ctx, s, runID, worker, "skipped", skippedPayload{Step: e.Step, What: e.What, Reason: reason})
	case agent.CompactedEvent:
		return appendEvent(ctx, s, runID, worker, "compacted", compactedPayload{
			Reason: e.Reason, Cleared: e.Cleared, Folded: e.Folded, Before: e.Before, After: e.After,
			Summary: e.Summary, Error: e.Err,
		})
	}
	return nil
}

func recordUsage(ctx context.Context, s EventStore, runID uuid.UUID, worker string, lines *softLines, e agent.UsageEvent) error {
	spent, err := s.AddRunUsage(ctx, db.AddRunUsageParams{
		InputTokens: int64(e.Usage.InputTokens), OutputTokens: int64(e.Usage.OutputTokens),
		CachedInputTokens: int64(e.Usage.CachedInputTokens),
		ID:                runID, Worker: worker,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLostRun
	}
	if err != nil {
		return fmt.Errorf("counting the run's tokens: %w", err)
	}
	lines.left.Store(lines.budget - spent - lines.reserve())

	if err := appendEvent(ctx, s, runID, worker, "usage", usagePayload{
		Model: e.Model, InputTokens: e.Usage.InputTokens, OutputTokens: e.Usage.OutputTokens,
		CachedInputTokens: e.Usage.CachedInputTokens, CacheWriteTokens: e.Usage.CacheWriteTokens, Spent: spent,
	}); err != nil {
		return err
	}

	if spent > lines.budget {
		return ErrBudget
	}
	if wrap := lines.spent(spent, e); wrap != nil {
		return appendEvent(ctx, s, runID, worker, "wrap_up", wrap)
	}
	return nil
}

func appendEvent(ctx context.Context, s EventStore, runID uuid.UUID, worker, kind string, payload any) error {
	_, err := appendEventSeq(ctx, s, runID, worker, kind, payload)
	return err
}

// appendEventSeq is appendEvent, returning the seq the event was written at.
func appendEventSeq(ctx context.Context, s EventStore, runID uuid.UUID, worker, kind string, payload any) (int32, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("encoding the %s event: %w", kind, err)
	}

	arg := db.AppendRunEventParams{RunID: runID, Kind: kind, Payload: raw, Worker: worker}
	var seq int32
	if as, text, ok := postOf(payload); ok {
		seq, err = s.AppendPostEvent(ctx, arg, as, text)
	} else {
		seq, err = s.AppendRunEvent(ctx, arg)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrLostRun
	}
	if err != nil {
		return 0, fmt.Errorf("recording the %s event: %w", kind, err)
	}
	return seq, nil
}

// withoutNUL is s with each NUL written U+FFFD: Postgres refuses a NUL in
// text and in jsonb.
func withoutNUL(s string) string { return strings.ReplaceAll(s, "\x00", "\uFFFD") }

func clip(s string) (string, bool) {
	s = withoutNUL(s)
	if len(s) <= maxEventText {
		return s, false
	}

	cut := maxEventText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// skippedPayload is a pattern's own step left out, with the run going on
// from what it had: the review whose critique could not be read, say.
type skippedPayload struct {
	Step   int    `json:"step"`
	What   string `json:"what"`
	Reason string `json:"reason"`
}

// postOf is what an event says to the conversation, when it is a post: the
// post's kind and its words as people read them. A reply, a question, a file
// sent and a block shown are posts; an event with no words is not. The
// answer is a post too, written where the run finishes.
func postOf(payload any) (kind, text string, ok bool) {
	switch p := payload.(type) {
	case stream.Said:
		kind, text = db.PostSaid, p.Text
	case stream.Asked:
		kind, text = db.PostAsked, p.Question
	case stream.FileSent:
		kind, text = db.PostFile, fileLine(p)
	case stream.UI:
		s, _, err := surface.FromMessage(p.Spec)
		if err != nil {
			return "", "", false
		}
		kind, text = db.PostShow, s.Plain()
	default:
		return "", "", false
	}
	if strings.TrimSpace(text) == "" {
		return "", "", false
	}
	text, _ = clip(text)
	return kind, text, true
}

// fileLine is a file sent, as the conversation reads it: its name, and its
// caption when it has one.
func fileLine(f stream.FileSent) string {
	line := "Sent " + f.File.Filename
	if f.Caption != "" {
		line += ": " + f.Caption
	}
	return line
}
