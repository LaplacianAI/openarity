package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

const (
	// defaultCompactionTokensMin and defaultCompactionTokensMax hold a run's
	// token line for a team that never saved its settings: a run compacts
	// once its next request would read a tenth of its budget, never below the
	// least, since a compaction keeps the latest ~15,000 tokens, the prompt and
	// the tools and a lower line is crossed again at once, and never above the
	// most. A small budget is kept by its soft lines instead.
	//
	// 60,000, not more: a review delegate at 100,000 spent its last ten or
	// twenty steps rereading tool output it was done with, and a compaction
	// on staging left about 26,000, so this still leaves room for several
	// steps between compactions.
	defaultCompactionTokensMin = 50_000
	defaultCompactionTokensMax = 60_000
	// defaultCompactionMessages is team_settings.compaction_messages' default,
	// for a team that never saved its settings.
	defaultCompactionMessages = 100

	budgetWrapUp = "Your token budget is nearly spent. Stop calling tools and answer now with what you have."
	timeWrapUp   = "Your time is nearly up. Stop calling tools and answer now with what you have."
	stepsWrapUp  = "You are at step %d of %d. Stop calling tools and answer now with what you have."
	// stepsLeft is how many steps before MaxSteps a run is asked to finish:
	// the recorder hears of a step as it starts, so the ask can land a step
	// late, and the model still has a step to answer in.
	stepsLeft = 2
	// minReserve is the least the wrap-up keeps for the run's answer, before
	// it has written anything to measure.
	minReserve = 16_000
	// timeWrapBefore is how long before a run's wall clock it is asked to finish.
	timeWrapBefore = 2 * time.Minute
)

// compactedPayload is a compaction as the trace shows it. A resume needs none
// of it: the summary is in the transcript.
type compactedPayload struct {
	Reason  string `json:"reason"`
	Cleared int    `json:"cleared"`
	Folded  int    `json:"folded"`
	Before  int    `json:"before"`
	After   int    `json:"after"`
	Summary string `json:"summary,omitempty"`
	Error   string `json:"error,omitempty"`
}

type wrapUpPayload struct {
	Reason string `json:"reason"`
	Left   int64  `json:"left,omitempty"`
}

// teamSettings reads a team's settings once for a build: compaction and the
// web tools both need them. A team that never saved any has the defaults.
func (b *Builder) teamSettings(ctx context.Context, teamID uuid.UUID) (db.TeamSetting, error) {
	s, err := b.store.GetTeamSettings(ctx, teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultTeamSettings(), nil
	}
	if err != nil {
		return db.TeamSetting{}, fmt.Errorf("reading the team's settings: %w", err)
	}
	return s, nil
}

// defaultTeamSettings are a team's settings before it saves any.
func defaultTeamSettings() db.TeamSetting {
	return db.TeamSetting{
		SearchProvider:      noSearchProvider,
		BrowserProvider:     noBrowserProvider,
		CompactionMessages:  defaultCompactionMessages,
		CompactionTokensMin: defaultCompactionTokensMin,
		CompactionTokensMax: defaultCompactionTokensMax,
		// The column's default: a question asked waits this long for its
		// answer, as a request would were approvals on.
		ApprovalTtlMinutes: defaultApprovalTTLMinutes,
		// The columns' defaults: memory on, people's own included, held to
		// the memory rules' own defaults.
		Memory:            true,
		MemoryUser:        true,
		MemoryMaxChars:    memory.DefaultMaxChars,
		MemoryAlwaysBytes: memory.DefaultAlwaysBytes,
		MemoryMaxPerOwner: memory.DefaultMaxPerOwner,
	}
}

// defaultApprovalTTLMinutes is team_settings.approval_ttl_minutes's default.
const defaultApprovalTTLMinutes = 60

// previewOver is the size past which a tool result reaches the model as its
// first 4 KiB and last 2 KiB and a read_output handle: a large result is
// written to the cache whole and resent on every later call, and a model that
// needs the rest reads it by line or match. Why 8 KiB, and when it is undone,
// is in DECISIONS.md.
const previewOver = 8 << 10

// compactionFor is how a run compacts: past the team's message count, or past
// a tenth of the run's budget, held between the team's least and most tokens.
// The settings handler and the table keep least at or under most. A result
// over previewOver is previewed.
func compactionFor(s db.TeamSetting, budget int64) *agent.Compaction {
	return &agent.Compaction{
		AfterMessages:    int(s.CompactionMessages),
		AfterInputTokens: int(min(int64(s.CompactionTokensMax), max(budget/10, int64(s.CompactionTokensMin)))),
		Preview:          agent.Preview{Over: previewOver},
	}
}

// handle is what the recorder asks of a run while it is going.
type handle interface {
	CompactNow()
	WrapUp(text string) error
	Note(text string) error
}

// softLines asks a run to compact, and then to finish, before its budget is
// gone. Each line is crossed once. The run is set after it starts, so events
// that arrive before it is set are counted without asking anything.
type softLines struct {
	budget int64
	maxOut int64
	// steps is the agent's whole MaxSteps, set before the run starts; zero
	// asks nothing. The wrap-up is asked against it, by the run's overall
	// step.
	steps int
	// stepsBefore is the steps the run took in its earlier executions, set
	// before it starts: its steps are numbered on from them (numbered), and
	// this execution's first step is the one after them (firstStep).
	stepsBefore int
	// wrote is the most one of the run's calls has written: what an answer
	// is measured by, rather than the model's max_tokens, which is often far
	// more than any answer and would wrap a run up with much of its budget
	// unspent.
	wrote int64

	mu  sync.Mutex
	run handle

	compacted bool // touched only by the recorder
	wrapped   atomic.Bool
	// left is the budget less what the run has spent and the reserve for
	// its answer, as of its last usage: set by the recorder, read by a side
	// answer, which spends only within it.
	left atomic.Int64

	// nudger is the run's tree's nudge, for a run of a tree whose root
	// listens (nudge.go); nil nudges nothing. Set before it starts.
	nudger *nudging
	// step is the run's latest, and nudgedAt the step it was nudged at with
	// the stretch it was marked in: touched only by the recorder, and read
	// by ended once the recorder is done.
	step     int
	nudgedAt int
	nudgeGen uint64
}

// newSoftLines is a run's soft lines, of budget, with spent of it gone
// already: a resumed run's earlier executions spent it.
func newSoftLines(budget, spent, maxOut int64) *softLines {
	l := &softLines{budget: budget, maxOut: maxOut}
	l.left.Store(budget - spent - l.reserve())
	return l
}

func (l *softLines) hold(run handle) {
	l.mu.Lock()
	l.run = run
	l.mu.Unlock()
}

func (l *softLines) held() handle {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.run
}

// spent is called with each usage the run records. It returns the wrap-up to
// record when this call crossed that line.
func (l *softLines) spent(spent int64, e agent.UsageEvent) *wrapUpPayload {
	run := l.held()
	if run == nil {
		return nil
	}
	left := l.budget - spent

	if !l.compacted && left < l.budget/10 {
		l.compacted = true
		run.CompactNow()
	}
	// A summary call read the whole context, so its size says nothing of the
	// next call's, and what it wrote is no answer.
	if e.Summary {
		return nil
	}
	l.wrote = max(l.wrote, int64(e.Usage.OutputTokens))
	if left >= 2*costOf(e.Usage)+l.reserve() {
		return nil
	}
	if !l.wrap(budgetWrapUp) {
		return nil
	}
	return &wrapUpPayload{Reason: "budget", Left: left}
}

// numbered is e with its step counted from the run's first execution, not
// this one's: the SDK numbers each execution's steps from 1.
func (l *softLines) numbered(e agent.Event) agent.Event {
	if l == nil || l.stepsBefore == 0 {
		return e
	}
	switch e := e.(type) {
	case agent.StepEvent:
		e.Step += l.stepsBefore
		return e
	case agent.SkippedEvent:
		e.Step += l.stepsBefore
		return e
	}
	return e
}

// firstStep is whether the latest step is this execution's first: a
// resumed run's is the one after its earlier executions'.
func (l *softLines) firstStep() bool {
	return l.step-l.stepsBefore == 1
}

// stepped is called as each step starts. It returns the wrap-up to record
// when this step is stepsLeft from the run's last. A run of so few steps that
// the ask would refuse its tools almost at once is never asked.
func (l *softLines) stepped(step int) *wrapUpPayload {
	l.step = step
	if l.steps <= 2*stepsLeft-1 || step < l.steps-stepsLeft {
		return nil
	}
	if !l.wrap(fmt.Sprintf(stepsWrapUp, step, l.steps)) {
		return nil
	}
	return &wrapUpPayload{Reason: "steps"}
}

// nudge hands the run nudgeText as a step starts, when its tree has been
// quiet for too long (nudge.go). The step's request may already be on its
// way, so the note rides this request or the next: the recorder and the
// request race. Never once it is wrapping up: every tool, reply among them,
// refuses from then on.
func (l *softLines) nudge(ctx context.Context) {
	if l.nudger == nil || l.wrapped.Load() {
		return
	}
	run := l.held()
	if run == nil {
		return
	}
	// The first step of a run just asked something: the note rides the
	// step's request when it has not left yet, else the one after its first
	// tool calls. A run whose first step is its answer may end with the note
	// unread, having answered. A note refused has a finished run behind it,
	// which leaves the book: nothing to restore. A note carried is kept in
	// the transcript; compaction may later fold it into a summary, long
	// after the model has read it.
	if l.firstStep() && l.nudger.claimOpening() {
		_ = run.Note(openingNote)
		return
	}
	gen, ok := l.nudger.due(ctx)
	if !ok {
		return
	}
	if err := run.Note(nudgeText); err != nil {
		// The run has finished: nobody was nudged.
		l.nudger.unnudge(gen)
		return
	}
	l.nudgedAt, l.nudgeGen = l.step, gen
}

// ended takes back a nudge the run ended before carrying: given at its last
// step, its note had no request left to ride, and the tree's other runs may
// still be nudged in this stretch. Called once the recorder is done.
func (l *softLines) ended() {
	if l.nudger != nil && l.nudgedAt > 0 && l.nudgedAt == l.step {
		l.nudger.unnudge(l.nudgeGen)
	}
}

// costOf is what a call's input cost the budget, as harness.Spent counts
// it: a cached token a tenth. A provider counting more cached than it read,
// or less than none, is held between none and what it read.
func costOf(u agent.Usage) int64 {
	return harness.Spent(int64(u.InputTokens), int64(u.CachedInputTokens), 0)
}

// reserve is what one more call is kept for its answer: twice the most the
// run has written, at least minReserve, never more than max_tokens.
func (l *softLines) reserve() int64 {
	return min(l.maxOut, max(2*l.wrote, minReserve))
}

// wrap asks the run to finish, once, whichever line asks first.
func (l *softLines) wrap(text string) bool {
	run := l.held()
	if run == nil || !l.wrapped.CompareAndSwap(false, true) {
		return false
	}
	return run.WrapUp(text) == nil
}

// stopped says whether a run ended on one of its limits rather than on its
// own, so what it had is kept as its output.
func stopped(cause error) bool {
	return errors.Is(cause, ErrBudget) || errors.Is(cause, errWallClock)
}
