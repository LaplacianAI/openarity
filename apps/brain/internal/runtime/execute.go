package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/runpanic"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

type Store interface {
	EventStore
	BuildStore
	DelegateStore
	CodeStore
	ToolCallParent(ctx context.Context, arg db.ToolCallParentParams) (string, error)
	LastStep(ctx context.Context, runID uuid.UUID) (int32, error)
	ClaimRun(ctx context.Context, arg db.ClaimRunParams) (db.ClaimRunRow, error)
	HeartbeatRun(ctx context.Context, arg db.HeartbeatRunParams) (*time.Time, error)
	LetGoOfRun(ctx context.Context, arg db.LetGoOfRunParams) (int64, error)
	RunStopAsked(ctx context.Context, id uuid.UUID) (db.RunStopAskedRow, error)
	FinishRun(ctx context.Context, arg db.FinishRunParams) (int64, error)
	FinishRunWithEvent(ctx context.Context, finish db.FinishRunParams, event db.AppendRunEventParams) (int64, uuid.UUID, error)
	catchUpStore
	ListAttachmentsByMessage(ctx context.Context, messageID uuid.UUID) ([]db.Attachment, error)
	LookStore
	BehindStore
	SetTranscriptFrom(ctx context.Context, arg db.SetTranscriptFromParams) error
	StartChild(ctx context.Context, arg db.StartChildRunParams, root uuid.UUID, most int64) (db.Run, bool, error)
	StartBackgroundChild(ctx context.Context, arg db.StartChildRunParams, root uuid.UUID, most, mostBackground int64) (db.Run, bool, bool, error)
	WakeParked(ctx context.Context, run uuid.UUID) (db.WakeForReportRow, bool, error)
	TakeUntoldReports(ctx context.Context, parent uuid.UUID) ([]db.TakeUntoldReportsRow, error)
	UntellReports(ctx context.Context, parent uuid.UUID, ids []uuid.UUID) error
	ReportedAlready(ctx context.Context, arg db.ReportedAlreadyParams) ([]uuid.UUID, error)
	HasSteers(ctx context.Context, session string) (bool, error)
	InPlaceStore
	ReapChildren(ctx context.Context, arg db.ReapChildrenParams) ([]uuid.UUID, error)
	TakeSteersUnlessCancelled(ctx context.Context, arg db.TakeSteersUnlessCancelledParams) ([]db.TakeSteersUnlessCancelledRow, error)
	GetRun(ctx context.Context, id uuid.UUID) (db.Run, error)
	RunShowsEvents(ctx context.Context, runID uuid.UUID) (bool, error)
	RunTriggerWord(ctx context.Context, runID uuid.UUID) (string, error)
	MessageSpeaker(ctx context.Context, messageID uuid.UUID) (db.MessageSpeakerRow, error)
	InsertEventReply(ctx context.Context, arg db.InsertEventReplyParams) (int64, error)
	IdleSessionOf(ctx context.Context, runID uuid.UUID) (db.IdleSessionOfRow, error)
	SessionIsIdle(ctx context.Context, sessionID uuid.UUID) (bool, error)
	TouchMemories(ctx context.Context, ids []uuid.UUID) error
	TxStore
	ListRunApprovals(ctx context.Context, runID uuid.UUID) ([]db.Approval, error)
	AdoptChild(ctx context.Context, arg db.AdoptChildParams) (db.Run, error)
	ListWaitingChildren(ctx context.Context, parentID uuid.UUID) ([]db.Run, error)
	ListOrphanedChildren(ctx context.Context, arg db.ListOrphanedChildrenParams) ([]db.Run, error)
	AdoptOrphan(ctx context.Context, arg db.AdoptOrphanParams) (db.Run, error)
	ListUntoldApprovals(ctx context.Context, runID uuid.UUID) ([]db.Approval, error)
	MarkApprovalsTold(ctx context.Context, ids []uuid.UUID) error
	ClaimApprovalUse(ctx context.Context, id uuid.UUID) (db.Approval, error)
	RunAwaits(ctx context.Context, id uuid.UUID) (db.RunAwaitsRow, error)
	ListUntoldRoomWaits(ctx context.Context, runID uuid.UUID) ([]db.RoomWait, error)
	MarkRoomWaitsTold(ctx context.Context, ids []uuid.UUID) error
	ListUntoldQuestions(ctx context.Context, runID uuid.UUID) ([]db.ListUntoldQuestionsRow, error)
	QuestionNotTheirs(ctx context.Context, runID uuid.UUID) (db.QuestionNotTheirsRow, error)
	MarkQuestionsTold(ctx context.Context, ids []uuid.UUID) error
	AsideStore
}

const (
	heartbeatEvery = 15 * time.Second
	// letGoTimeout is short: the process is stopping, and is killed if it
	// takes too long.
	letGoTimeout = 2 * time.Second
	// stopEvery is how often a run of a live tree looks for a stop between two
	// heartbeats: who says "stop" aloud goes on hearing it until then.
	stopEvery          = time.Second
	heartbeatLostAfter = 60 * time.Second
	maxWallClock       = 6 * time.Hour
	finishTimeout      = 10 * time.Second
)

var (
	ErrCancelled = errors.New("the run was cancelled")
	errWallClock = fmt.Errorf("the run ran past its wall clock of %s", maxWallClock)
)

const (
	reapReason  = "its parent was resumed after the worker stopped; the work was asked for again"
	endedReason = "its parent ended before it did"
)

type Lineage struct {
	Worker string
	Chain  []uuid.UUID
	Narrow *Narrowing
	// Live is that its tree answers someone at their computer. They hear the
	// root as it is written, and "stop" is for every run beneath it as well.
	Live bool
}

type Delegation struct {
	Parent  db.Run
	Agent   db.Agent
	Brief   string
	CallID  string
	Lineage Lineage
	// Budget is the child's token budget: its agent's, or the default.
	Budget int64
	// Background answers the call at once and runs the child on beside its
	// parent, its report a note to it (background.go).
	Background bool
}

type Executor struct {
	store   Store
	builder *Builder
	runner  *agent.Runner
	// streamer runs the runs a person is waiting on, so their text reaches
	// them as it is written. Nil, and they run as any other.
	streamer  *agent.Runner
	endpoint  agent.Endpoint
	sessions  agent.Store
	logger    *slog.Logger
	every     time.Duration
	stopEvery time.Duration
	lostAfter time.Duration
	// now is what a run is told today is.
	now func() time.Time

	// enqueue hands a run this executor started to the workers. Nil leaves it
	// to the sweep, which starts any queued run within a minute.
	enqueue func(uuid.UUID, int32) error

	// kickReply has a channel run's reply sent now. Nil leaves it to the
	// reply sweep, a minute at most.
	kickReply func(uuid.UUID) error
	// kickEvent has one step of a channel run sent now, named by the run
	// event it came from.
	kickEvent func(uuid.UUID, int32) error
	// kickFile has a file a channel run sent go out now, named by its call.
	kickFile func(uuid.UUID, string) error
	// kickHandovers has what a reply handed over delivered now, named by
	// the reply's event.
	kickHandovers func(uuid.UUID, int32) error
	// kickMemory has a run's memory request sorted now; nil until the job
	// registers, and outside a worker.
	kickMemory func(uuid.UUID) error

	// notes holds, for each run executing here, the channel its recorder takes
	// the brain's own events on, so they are written in order with the agent's.
	notes sync.Map
	// busy holds, for each run executing here, its open calls, so a root's
	// side answers can tell whether the run that reads a message, often a
	// delegate, is busy.
	busy sync.Map

	// asides makes the client a side answer asks with (aside.go). Nil, and
	// a busy run answers nothing until its call returns.
	asides agent.ClientFactory
	// asideEvery, asideAfter and asideModelWaitAfter are aside's timings,
	// shorter in a test.
	asideEvery, asideAfter, asideModelWaitAfter time.Duration
	// quiet is when each tree rooted here last spoke to its person, which
	// nudges a quiet one (nudge.go), on the executor's clock.
	quiet *quietBook

	// life is the worker's own context, which delegates in the background
	// run on, given by Job.Register; background is the goroutines they run
	// in, which the job drains as the worker stops.
	life       context.Context
	background sync.WaitGroup
	// mu guards background: once draining has begun no delegate is added,
	// as a WaitGroup may not grow from zero while it is waited on.
	mu       sync.Mutex
	draining bool
	// inBackground counts what background holds, for a drain whose time
	// is up to tell none left from one stalled.
	inBackground atomic.Int64
}

func NewExecutor(s Store, b *Builder, r *agent.Runner, endpoint agent.Endpoint,
	sessions agent.Store, logger *slog.Logger,
) *Executor {
	e := &Executor{
		store: s, builder: b, runner: r, endpoint: endpoint,
		sessions: sessions, logger: logger, every: heartbeatEvery, stopEvery: stopEvery,
		lostAfter: heartbeatLostAfter, now: time.Now,
		asideEvery: asideEvery, asideAfter: asideAfter, asideModelWaitAfter: asideModelWaitAfter,
	}
	// The book reads the executor's clock, so WithClock moves both.
	e.quiet = newQuietBook(func() time.Time { return e.now() })
	b.delegates = &DelegateDeps{Store: s, Run: e}
	b.inPlace = &inPlace{store: s, prompt: e.promptInPlace, logger: logger}
	b.looks, b.behind, b.logger = s, s, logger
	b.quiet = e.quiet
	b.note = e.note
	b.noteSeq = e.noteSeq
	// Read when a reply is sent, as the kicks are set once the job registers.
	b.kickEvent = func(id uuid.UUID, seq int32) {
		if e.kickEvent == nil {
			return
		}
		if err := e.kickEvent(id, seq); err != nil {
			e.logger.Warn("reply not kicked; the sweep will send it", "run", id, "seq", seq, "err", err)
		}
	}
	// Read when a run asks to remember, as the kicks are set once the job
	// registers.
	b.kickMemory = func(id uuid.UUID) {
		if e.kickMemory == nil {
			return
		}
		if err := e.kickMemory(id); err != nil {
			e.logger.Warn("memory request not kicked; the sweep will sort it", "request", id, "err", err)
		}
	}
	// Read when a reply hands over, as the kicks are set once the job
	// registers.
	b.kickHandovers = func(id uuid.UUID, seq int32) {
		if e.kickHandovers == nil {
			return
		}
		if err := e.kickHandovers(id, seq); err != nil {
			e.logger.Warn("hand-over not kicked; the sweep will deliver it", "run", id, "seq", seq, "err", err)
		}
	}
	// Read when the file is sent, as the kicks are set once the job registers.
	b.kickFile = func(id uuid.UUID, call string) {
		if e.kickFile == nil {
			return
		}
		if err := e.kickFile(id, call); err != nil {
			e.logger.Warn("file not kicked; the sweep will send it", "run", id, "call", call, "err", err)
		}
	}
	return e
}

// WithClock sets what a run is told today is.
func (e *Executor) WithClock(now func() time.Time) *Executor {
	e.now = now
	return e
}

// WithAsides has a root busy in a long call answer what its person writes
// meanwhile, with a request of its own through clients (aside.go).
func (e *Executor) WithAsides(clients agent.ClientFactory) *Executor {
	e.asides = clients
	return e
}

// WithStreaming has builder runs run on r, whose loops stream the model's
// text, recorded as it comes as text events.
func (e *Executor) WithStreaming(r *agent.Runner) *Executor {
	e.streamer = r
	return e
}

type startedPayload struct {
	Agent   string   `json:"agent"`
	Model   string   `json:"model"`
	Pattern string   `json:"pattern"`
	Tools   []string `json:"tools"`
	Skills  []string `json:"skills"`
	// Found is those of Tools and Skills the model is not sent but finds by
	// search when it needs one, as the SDK decides; empty when it is sent all.
	Found []string `json:"found,omitempty"`
}

type resumedPayload struct {
	Messages int `json:"messages"`
}

type unavailablePayload struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type finishedPayload struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type delegatedPayload struct {
	CallID string    `json:"call_id"`
	Agent  string    `json:"agent"`
	RunID  uuid.UUID `json:"run_id"`
	Depth  int32     `json:"depth"`
	// Background is a delegate whose call was answered at once.
	Background bool `json:"background,omitempty"`
}

func (e *Executor) Execute(ctx context.Context, runID uuid.UUID, worker string) error {
	row, err := e.store.ClaimRun(ctx, db.ClaimRunParams{
		ID: runID, Worker: worker, WallClockSeconds: maxWallClock.Seconds(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("claiming run %s: %w", runID, err)
	}

	remaining := time.Duration(row.RemainingSeconds * float64(time.Second))
	bounded, cancelClock := context.WithTimeoutCause(ctx, remaining, errWallClock)
	defer cancelClock()

	return e.hold(bounded, runOf(row), Lineage{Worker: worker, Chain: chainOf(row.AgentID), Live: row.Live})
}

// adopt takes up a child that waited, as its parent resumes: what it did
// stands, and it carries on from its own transcript to its report, or to
// waiting again.
func (e *Executor) adopt(ctx context.Context, child db.Run, l Lineage) (db.Run, error) {
	row, err := e.store.AdoptChild(ctx, db.AdoptChildParams{ID: child.ID, Worker: l.Worker})
	if err != nil {
		return db.Run{}, fmt.Errorf("taking up %s's run %s: %w", child.AgentName, child.ID, err)
	}
	return e.takeUp(ctx, row, l)
}

// takeUp runs a child its parent's worker now holds to its end, or to its
// wait, as one of the parent's own delegates.
func (e *Executor) takeUp(ctx context.Context, row db.Run, l Lineage) (db.Run, error) {
	if row.AgentID != nil {
		l.Chain = append(slices.Clone(l.Chain), *row.AgentID)
	}
	return e.held(ctx, row, l)
}

// Delegate starts d's child and runs it to its end, or to its wait, as one of
// the parent's own delegates; or, asked for in the background, answers at once
// with the child as it started, which runs on alone (runInBackground).
func (e *Executor) Delegate(ctx context.Context, d Delegation) (db.Run, error) {
	if d.Background {
		// Refused before anything is written; runInBackground checks again
		// under its lock, for a stop that begins in between.
		if err := e.mayRunInBackground(); err != nil {
			return db.Run{}, err
		}
	}
	child, l, err := e.startDelegate(ctx, d)
	if err != nil {
		return db.Run{}, err
	}
	if !d.Background {
		return e.held(ctx, child, l)
	}
	if err := e.runInBackground(ctx, child, l); err != nil {
		return db.Run{}, err
	}
	return child, nil
}

// startDelegate writes d's child and the delegated event its parent shows it
// by. The tree's runs, and its runs in the background, are counted where the
// child is started, under its session's lock: delegates asked for in one
// turn start at once, and an earlier count lets them all pass the limit.
func (e *Executor) startDelegate(ctx context.Context, d Delegation) (db.Run, Lineage, error) {
	l := Lineage{Worker: d.Lineage.Worker, Chain: append(slices.Clone(d.Lineage.Chain), d.Agent.ID), Live: d.Lineage.Live}

	id := uuid.New()
	arg := db.StartChildRunParams{
		ID: id, ParentID: d.Parent.ID, AgentID: d.Agent.ID, TeamID: d.Parent.TeamID,
		ParentToolCall: d.CallID + "#" + id.String(), Input: d.Brief, Worker: d.Lineage.Worker,
		TokenBudget: d.Budget,
	}
	var (
		child      db.Run
		full, busy bool
		err        error
	)
	if d.Background {
		child, full, busy, err = e.store.StartBackgroundChild(ctx, arg, d.Parent.RootRunID, maxTreeRuns, maxBackground)
	} else {
		child, full, err = e.store.StartChild(ctx, arg, d.Parent.RootRunID, maxTreeRuns)
	}
	switch {
	case err != nil:
		return db.Run{}, l, fmt.Errorf("starting %s under run %s: %w", d.Agent.Name, d.Parent.ID, err)
	case full:
		return db.Run{}, l, errTreeFull
	case busy:
		return db.Run{}, l, errBackgroundFull
	}

	err = e.note(ctx, d.Parent.ID, d.Lineage.Worker, "delegated", delegatedPayload{
		CallID: d.CallID, Agent: child.AgentName, RunID: child.ID, Depth: child.Depth, Background: d.Background,
	})
	if err != nil {
		// Its parent runs, so the session is not idle: nothing to stop.
		_, failed := e.finish(ctx, child.ID, d.Lineage.Worker, "failed", "", "its parent could not record it: "+err.Error())
		return db.Run{}, l, errors.Join(err, failed)
	}
	return child, l, nil
}

// held runs a delegate to its end, or to its wait, and reads what it left:
// a waiting one's output is what it said about what it waits for.
func (e *Executor) held(ctx context.Context, child db.Run, l Lineage) (db.Run, error) {
	if err := e.hold(ctx, child, l); err != nil {
		return db.Run{}, err
	}
	got, err := e.store.GetRun(context.WithoutCancel(ctx), child.ID)
	if err != nil {
		return db.Run{}, fmt.Errorf("reading run %s after it ran: %w", child.ID, err)
	}
	return got, nil
}

func (e *Executor) hold(ctx context.Context, row db.Run, l Lineage) error {
	runCtx, stop := context.WithCancelCause(ctx)
	defer stop(nil)

	beatCtx, stopBeat := context.WithCancel(runCtx)
	beating := make(chan struct{})
	go func() {
		defer close(beating)
		e.heartbeat(beatCtx, row.ID, l, stop)
	}()

	var model string
	output, summary, runErr := e.run(runCtx, row, l, stop, &model)
	// A panic ended the run, not the worker. Sealed now, however the run
	// ends below, a cancel or a stop included: the log is the one place what
	// it panicked with is kept, and from here it reads as none of the run's
	// own errors.
	runErr = runpanic.Seal(ctx, e.logger, "Run panicked", runErr,
		"run", row.ID, "team", row.TeamID, "agent", row.AgentName, "model", model)

	stopBeat()
	<-beating

	if ctx.Err() != nil && !ours(context.Cause(ctx)) {
		e.letGo(ctx, row, l)
		return fmt.Errorf("the worker stopped while running %s: %w", row.ID, context.Cause(ctx))
	}

	cause := context.Cause(runCtx)
	if errors.Is(cause, ErrLostRun) {
		return nil
	}
	if errors.Is(runErr, errNothingNew) && cause == nil {
		return e.parkForDelegates(ctx, row, l, outputOf(row), true)
	}
	status, failure := outcome(runErr, cause)
	// A turn that ended with a person still to answer, or with an answer the
	// model has not been told, or with a child that waits, is the run
	// waiting, not finished: it said what it waits for, and holds nothing.
	if status == "succeeded" {
		awaits, err := e.store.RunAwaits(context.WithoutCancel(ctx), row.ID)
		if err != nil {
			return fmt.Errorf("reading whether run %s waits: %w", row.ID, err)
		}
		if awaits.Awaits {
			why := waitsForRoom
			switch {
			case awaits.Question:
				why = waitsForQuestion
			case awaits.Person:
				why = waitsForPerson
			}
			return e.park(ctx, row, l, output, why)
		}
		// Only a root hands work to the background, so only a root parks for it.
		if isTopLevel(row) && (awaits.Delegates || awaits.Reported) {
			return e.parkForDelegates(ctx, row, l, output, false)
		}
	}
	// A panic was logged as it was sealed, with more than this says.
	if status == "failed" && !errors.Is(runErr, runpanic.ErrPanicked) {
		// The model is named, as a provider's own words are never kept: a
		// model the gateway cannot route reads only as its status.
		said, _ := clip(failure)
		e.logger.WarnContext(ctx, "Run failed",
			"run", row.ID, "team", row.TeamID, "agent", row.AgentName, "model", model, "error", said)
	}
	// MaxSteps is the run's own error, not a cause: a limit all the same.
	limited := stopped(cause) || errors.Is(runErr, agent.ErrMaxSteps)
	switch {
	case status == "succeeded":
	case limited && summary != "":
		// What it had, rather than nothing: a summary says what was found and
		// what was left, which the last few words before the cut rarely do.
		output = summary
	case limited:
	default:
		output = ""
	}
	ended, err := e.finish(ctx, row.ID, l.Worker, status, output, failure)
	if err != nil {
		return err
	}
	if row.ReplyToChannel && status != "cancelled" && e.kickReply != nil {
		if err := e.kickReply(row.ID); err != nil {
			e.logger.WarnContext(ctx, "reply not kicked; the sweep will send it", "run", row.ID, "err", err)
		}
	}
	// After the reply is on its way: a provider's pause can take a while,
	// and the person waiting for the answer should not wait for it too.
	if ended {
		e.stopWorkspace(ctx, row.ID)
	}
	return nil
}

// letGo leaves a run to the next worker as this one stops, a deploy say: its
// person would otherwise wait out the silence a dead worker is known by.
// Nothing of it writes any more: its loop, its recorder and its heartbeat
// have ended. One it fails to leave is taken over after that silence.
func (e *Executor) letGo(ctx context.Context, row db.Run, l Lineage) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), letGoTimeout)
	defer cancel()
	if _, err := e.store.LetGoOfRun(ctx, db.LetGoOfRunParams{ID: row.ID, Worker: l.Worker, StaleSeconds: staleAfter.Seconds()}); err != nil {
		e.logger.WarnContext(ctx, "A run was not let go of; it is taken over once it has been silent", "run", row.ID, "error", err)
	}
}

func ours(cause error) bool {
	return errors.Is(cause, ErrCancelled) || errors.Is(cause, ErrLostRun) ||
		errors.Is(cause, ErrBudget) || errors.Is(cause, errWallClock)
}

func chainOf(agentID *uuid.UUID) []uuid.UUID {
	if agentID == nil {
		return nil
	}
	return []uuid.UUID{*agentID}
}

// run is the run itself. model is set to the model it runs on once that is
// known, for Execute to name if the run fails.
func (e *Executor) run(ctx context.Context, row db.Run, l Lineage,
	stop context.CancelCauseFunc, model *string,
) (output, summary string, err error) {
	var works *computer // the one it works, once it is built
	sessionStore := cancelAwareStore{
		Store: e.sessions,
		take: func(ctx context.Context, key string) ([]string, error) {
			taken, err := e.store.TakeSteersUnlessCancelled(ctx, db.TakeSteersUnlessCancelledParams{Session: key, RunID: row.ID})
			return works.told(taken), err
		},
	}
	// Only a root hands work to the background, so only a root reads reports,
	// and only one has calls that go on behind it.
	var behind *lanes
	if isTopLevel(row) {
		sessionStore.notes = func(ctx context.Context) ([]string, error) {
			reports, err := e.reportNotes(ctx, row, l.Worker)
			if err != nil || behind == nil {
				return reports, err
			}
			return append(behind.notes(ctx), reports...), nil
		}
	}
	session, err := agent.Open(transcriptOf(row), sessionStore)
	if err != nil {
		return "", "", err
	}
	msgs, err := session.Messages(ctx)
	if err != nil {
		return "", "", fmt.Errorf("reading the transcript: %w", err)
	}

	built, err := e.builder.Build(ctx, row, session, l)
	if err != nil {
		return "", "", err
	}
	defer built.Close()
	works = built.works
	behind = built.behind
	built.Spec = forChannel(row, built.Spec)
	*model = built.Spec.Model.Name
	if len(built.memories) > 0 {
		// When each was last used, for the unused ones the improver proposes
		// to drop; a run is not held up by it.
		if err := e.store.TouchMemories(context.WithoutCancel(ctx), built.memories); err != nil {
			e.logger.WarnContext(ctx, "memories' use not recorded", "run", row.ID, "err", err)
		}
	}
	// Before a resume carries on the delegates its worker left, so a root
	// already listens for them.
	tell, known := e.tellerOf(context.WithoutCancel(ctx), row)
	nudger, leave := e.nudgerFor(row, built, tell != nil, known)
	defer leave()
	built.Spec = withOpeningLine(built.Spec, nudger)

	resuming, msgs, err := e.begin(ctx, row, built, msgs)
	if err != nil {
		return "", "", err
	}
	runner, streams := e.runner, false
	if e.streamer != nil && streamsText(row) {
		runner, streams = e.streamer, true
	}
	// A resumed run's steps go on from its last, and its earlier
	// executions' count against its agent's limit: the SDK counts each
	// execution's from 1. Read before anything is written, so a failure
	// leaves no resumed event behind.
	stepsBefore := 0
	if resuming {
		last, err := e.store.LastStep(ctx, row.ID)
		if err != nil {
			return "", "", fmt.Errorf("reading run %s's last step: %w", row.ID, err)
		}
		stepsBefore = int(last)
	}
	// Before remainingSteps cuts built's MaxSteps below: the recorder's wrap-up
	// keeps the agent's whole limit, copied here, as steps go on from before.
	rec := e.startRecording(ctx, row, l, built, nudger, tell, stop, streams, stepsBefore)
	defer rec.end()

	if resuming {
		if err := e.note(ctx, row.ID, l.Worker, "resumed", resumedPayload{Messages: len(msgs)}); err != nil {
			return "", "", err
		}
		built.Spec.MaxSteps = remainingSteps(built.Spec.MaxSteps, stepsBefore, leastSteps(built.Spec.Pattern))
		release := rec.calls.hold()
		var told bool
		msgs, told, err = e.resume(ctx, row, built, l, msgs)
		release()
		if err != nil {
			return "", "", err
		}
		if behind != nil {
			left, err := behind.leftBehind(ctx)
			if err != nil {
				return "", "", err
			}
			told = told || left
		}
		if !told {
			quiet, err := e.wokenForNothing(ctx, row)
			if err != nil {
				return "", "", err
			}
			if quiet {
				return "", "", errNothingNew
			}
		}
	} else if err := e.note(ctx, row.ID, l.Worker, "started", startedOf(built.Agent, built.Spec)); err != nil {
		return "", "", err
	}

	for _, u := range built.Unavailable {
		if err := e.note(ctx, row.ID, l.Worker, "tool_unavailable", unavailablePayload(u)); err != nil {
			return "", "", err
		}
	}

	// The model client reads the conversation's files for each request.
	// A script's calls are kept, so a resume after the worker stops during
	// one tells the model what it did.
	runCtx := agent.WithCallJournal(withSession(ctx, row.SessionID), journal{store: e.store, run: row.ID})
	// A run a person's message started opens with a line, sent by the brain
	// beside the loop once there is a loop to tell; one resumed by an
	// answer, an approval or a restart has been heard from already. Its
	// prompt is read before the loop has msgs. For a run that is not
	// resuming, begin ends msgs with the task's own message (firstMessage),
	// which the prompt takes from row.Input instead.
	opening := ""
	if rec.beside != nil && nudger.opens() && !resuming && len(msgs) > 0 {
		opening = openPrompt(row.Input, msgs[:len(msgs)-1])
	}
	var turns *staying
	if behind != nil {
		turns = &staying{e: e, run: row.ID, behind: behind}
		built.Spec.Stays = turns.stays
	}
	// One taken up again is its agent's: what the fast model was at is not known.
	// None is said too, as ctx may be that of a run with one.
	var fast *fastLane
	if !resuming {
		if fast = e.fastFor(row.ID, built, msgs); fast != nil {
			fast.began(row.Input)
		}
	}
	runCtx = withFast(runCtx, fast)
	run := runner.Start(runCtx, built.Spec, msgs, e.endpoint, rec.events)
	rec.lines.hold(run)
	if opening != "" {
		rec.beside.open(opening, nudger.heard)
	}
	if until, ok := ctx.Deadline(); ok {
		clock := time.AfterFunc(time.Until(until)-timeWrapBefore, func() {
			if rec.lines.wrap(timeWrapUp) {
				_ = e.note(ctx, row.ID, l.Worker, "wrap_up", wrapUpPayload{Reason: "time"})
			}
		})
		defer clock.Stop()
	}
	result, err := run.Wait()
	if behind != nil {
		behind.ends()
	}
	rec.end()
	rec.lines.ended()

	if works == nil {
		return result.Output, run.Summary(), err
	}
	// Its steps were for their computer, and are no answer.
	words, last := wordsOf(result.Output, works.mark)
	if turns != nil {
		words = turns.with(words, works.mark)
	}
	if err == nil && last != "" && (turns == nil || !turns.whole) {
		// The answer came to its end, so the step it ends with is whole.
		err = e.note(ctx, row.ID, l.Worker, kindDevice, works.step(last))
	}
	summary, _ = wordsOf(run.Summary(), works.mark)
	return words, summary, err
}

// remainingSteps is what is left of an agent's step limit after the steps a
// run took before, and never less than least, the fewest its pattern starts
// with: a run resumed at or past its limit is asked to wrap up in those
// steps (softLines.stepped) rather than refused before them, a grace of up
// to least steps. A limit of none is left as it is, for the SDK to refuse.
func remainingSteps(limit, before, least int) int {
	if limit <= 0 {
		return limit
	}
	return max(least, limit-before)
}

// recording is a run's recorder, its one writer of events, and the side
// answers that write beside its loop: started together before a resume's
// catch-up, which can carry a delegate on for minutes and writes through
// the recorder beside them, as an event's seq is the run's last plus one.
type recording struct {
	// events is the loop's. Unbuffered, so a tool runs only once the
	// recorder holds its call, and a note written from inside the tool
	// lands after it.
	events chan agent.Event
	lines  *softLines
	calls  *busyCalls
	// beside is the root's requests beside its loop, nil for a run with none.
	beside *beside
	// end stops the side answers and waits for them, then closes the
	// recorder, which they write through, waits for it, and takes the run
	// out of the executor's registries. Calls after the first do nothing.
	end func()
}

func (e *Executor) startRecording(ctx context.Context, row db.Run, l Lineage, built Built, nudger *nudging,
	tell func(seq int32, text string), stop context.CancelCauseFunc, streams bool, stepsBefore int,
) *recording {
	events := make(chan agent.Event)
	notes := make(chan note)
	e.notes.Store(row.ID, notes)
	lines := linesFor(row, int64(built.Spec.Model.MaxTokens))
	lines.steps = built.Spec.MaxSteps
	lines.stepsBefore = stepsBefore
	lines.nudger = nudger
	end := func(reason, text string) bool {
		if !lines.wrap(text) {
			return false
		}
		_ = e.note(ctx, row.ID, l.Worker, "wrap_up", wrapUpPayload{Reason: reason})
		return true
	}
	if built.works != nil {
		built.works.end = func(text string) bool { return end("stuck", text) }
	}
	if built.saying != nil {
		built.saying.enough = func() { end("asked", askedWrapUp) }
	}
	calls := newBusyCalls(time.Now)
	e.busy.Store(row.ID, calls)
	recorded := record(context.WithoutCancel(ctx), e.store, row.ID, l, lines,
		streams, tell, events, notes, stop, calls, built.works)
	side := e.startAside(withSession(ctx, row.SessionID), row, built, lines)
	return &recording{events: events, lines: lines, calls: calls, beside: side, end: sync.OnceFunc(func() {
		side.end()
		close(events)
		<-recorded
		e.busy.Delete(row.ID)
		e.notes.Delete(row.ID)
	})}
}

// resume is a resumed run's catch-up: what happened while it waited told,
// its children carried on, and what is left cut off. It returns the
// messages the loop goes on from.
func (e *Executor) resume(ctx context.Context, row db.Run, built Built, l Lineage, msgs []agent.Message) (_ []agent.Message, told bool, err error) {
	// While it waited: each child carries on, and each answer is acted
	// on, then told to the model as its next message. First, so a child
	// carried on below that waits is not taken up twice.
	c, err := e.catchUp(ctx, row, built, l)
	if err != nil {
		return nil, false, err
	}
	// What ran beneath the run when its worker stopped carries on, its
	// report its call's result, or a part of the catch-up when its call
	// was answered already; what is left running is cut off. One in the
	// background carries on in the background, and reports as a note.
	got, err := e.carryOn(ctx, row, msgs, l)
	if err != nil {
		return nil, false, err
	}
	msgs, told = got.msgs, got.inCalls
	if built.works != nil {
		cut, err := built.works.cutOff(ctx)
		if err != nil {
			return nil, false, err
		}
		if cut != "" {
			c.parts = append(c.parts, cut)
		}
	}
	if said := caughtUp(append(c.parts, got.reports...), c.files); len(said) > 0 {
		told = true
		msgs = append(msgs, agent.Message{Role: agent.RoleUser, Content: said})
		// Kept before the reap and the marks: a child carried on to its
		// end is never listed again, and an answer marked told is never
		// read again, so a telling held only in memory would be lost
		// with the worker.
		if err := e.saveFrom(ctx, transcriptOf(row), len(msgs)-1, msgs); err != nil {
			return nil, false, fmt.Errorf("keeping what run %s caught up on: %w", row.ID, err)
		}
	}
	if err := e.marked(ctx, row, c); err != nil {
		return nil, false, err
	}
	if _, err := e.store.ReapChildren(ctx, db.ReapChildrenParams{ParentID: row.ID, Reason: reapReason, KeepBackground: true}); err != nil {
		return nil, false, fmt.Errorf("reaping what the run started before its worker stopped: %w", err)
	}
	return msgs, told, nil
}

// errNothingNew ends a root's attempt before its model is asked anything: it
// was woken with nothing to read, and parks again quietly (parkForDelegates).
var errNothingNew = errors.New("the run was woken with nothing new to read")

// wokenForNothing is whether a resumed root has nothing for its model: its
// catch-up told it nothing (the caller knows), no report of a delegate in
// the background is untold, no message waits for it, nothing else of its
// tree waits, and a delegate of its is still at work in the background, as
// when the sweep woke it to carry a lost one on. Such a root waits again
// without a request its person would hear about.
func (e *Executor) wokenForNothing(ctx context.Context, row db.Run) (bool, error) {
	if !isTopLevel(row) {
		return false, nil
	}
	awaits, err := e.store.RunAwaits(ctx, row.ID)
	if err != nil {
		return false, fmt.Errorf("reading whether run %s has anything to read: %w", row.ID, err)
	}
	if awaits.Awaits || awaits.Reported || !awaits.Delegates {
		return false, nil
	}
	waiting, err := e.store.HasSteers(ctx, transcriptOf(row))
	if err != nil {
		return false, fmt.Errorf("reading whether a message waits for run %s: %w", row.ID, err)
	}
	return !waiting, nil
}

// nudgerFor is the run's nudge, and what leaves its tree's book once the run
// ends. A root that holds reply listens for its tree, unless its channel
// already shows the person every step (stepsShown), or might: one whose reply
// mode could not be read (modeKnown false). A delegate is nudged within its
// root's tree, when the root listens.
func (e *Executor) nudgerFor(row db.Run, built Built, stepsShown, modeKnown bool) (*nudging, func()) {
	leave := func() {}
	if e.quiet == nil || built.saying == nil {
		return nil, leave
	}
	if isTopLevel(row) {
		if stepsShown || !modeKnown {
			return nil, leave
		}
		leave = e.quiet.listen(row.RootRunID)
	} else if _, ok := e.quiet.of(row.RootRunID); !ok {
		return nil, leave
	}
	return &nudging{book: e.quiet, root: row.RootRunID, said: built.saying.store, isRoot: isTopLevel(row) && row.DeviceID == nil}, leave
}

// note writes one of the brain's own events through the run's recorder, its
// only writer while it runs: two writers would race for the next seq, and a
// delegated event could land before the call it belongs to. A run not
// executing here has no recorder, and is written to directly.
func (e *Executor) note(ctx context.Context, runID uuid.UUID, worker, kind string, payload any) error {
	_, err := e.noteSeq(ctx, runID, worker, kind, payload)
	return err
}

// noteSeq is note, returning the seq the event was written at, which a reply
// sent for it is named by.
func (e *Executor) noteSeq(ctx context.Context, runID uuid.UUID, worker, kind string, payload any) (int32, error) {
	notes, ok := e.recorderOf(runID)
	if !ok {
		return appendEventSeq(ctx, e.store, runID, worker, kind, payload)
	}
	d, err := send(ctx, notes, note{kind: kind, payload: payload})
	if err != nil {
		return 0, err
	}
	return d.seq, d.err
}

// noteUsage counts tokens spent beside a run's loop as the loop's are,
// through its recorder: only a run executing here has one.
func (e *Executor) noteUsage(ctx context.Context, runID uuid.UUID, u agent.UsageEvent) error {
	notes, ok := e.recorderOf(runID)
	if !ok {
		return fmt.Errorf("run %s is not executing here", runID)
	}
	d, err := send(ctx, notes, note{usage: &u})
	if err != nil {
		return err
	}
	return d.err
}

// recorderOf is where a run executing here takes the brain's own events.
func (e *Executor) recorderOf(runID uuid.UUID) (chan note, bool) {
	v, _ := e.notes.Load(runID)
	notes, ok := v.(chan note)
	return notes, ok
}

// send hands the recorder a note and waits for its write; an error is ctx
// ending first.
func send(ctx context.Context, notes chan note, n note) (noteWritten, error) {
	n.done = make(chan noteWritten, 1)
	select {
	case notes <- n:
	case <-ctx.Done():
		return noteWritten{}, context.Cause(ctx)
	}
	return <-n.done, nil
}

// busyOf is the open calls of a run executing here.
func (e *Executor) busyOf(runID uuid.UUID) (*busyCalls, bool) {
	calls, ok := e.busy.Load(runID)
	if !ok {
		return nil, false
	}
	busy, ok := calls.(*busyCalls)
	return busy, ok
}

// beside is a root's requests beside its loop: its side answers, watching
// from the start, and its opening, sent once the loop has started. It owns
// their context, which end cancels before it waits for them, as they write
// through the recorder that closes after. A run with none has a nil beside,
// which does nothing.
type beside struct {
	aside *aside
	ctx   context.Context
	stop  context.CancelFunc
	wg    sync.WaitGroup
}

// startAside starts a root's side answers, when it answers a person and
// there is a client to ask with.
func (e *Executor) startAside(ctx context.Context, row db.Run, built Built, lines *softLines) *beside {
	if e.asides == nil || built.saying == nil || !isTopLevel(row) {
		return nil
	}
	client, err := e.asides(e.endpoint)
	if err != nil {
		e.logger.WarnContext(ctx, "Side answers off for the run", "run", row.ID, "error", err)
		return nil
	}
	s := &beside{aside: &aside{
		store: e.store, client: client, model: built.Spec.Model, run: row, saying: built.saying,
		busyOf: e.busyOf, lines: lines, logger: e.logger, now: time.Now,
		busyFor: e.asideAfter, modelWaitFor: e.asideModelWaitAfter,
		spend: func(ctx context.Context, u agent.UsageEvent) error { return e.noteUsage(ctx, row.ID, u) },
	}}
	s.ctx, s.stop = context.WithCancel(ctx)
	s.wg.Go(func() { s.aside.watch(s.ctx, e.asideEvery) })
	return s
}

// open sends the root's opening beside its loop (opening.go), asked with
// prompt. A line that fails is logged and dropped: the system prompt still
// asks the model to open.
func (s *beside) open(prompt string, heard func() bool) {
	if s == nil {
		return
	}
	s.wg.Go(func() {
		if err := s.aside.open(s.ctx, prompt, heard); err != nil && s.ctx.Err() == nil {
			s.aside.logger.WarnContext(s.ctx, "Opening line not sent", "run", s.aside.run.ID, "error", err)
		}
	})
}

// end stops what runs beside the loop and waits for it.
func (s *beside) end() {
	if s == nil {
		return
	}
	s.stop()
	s.wg.Wait()
}

// linesFor is the run's soft lines. A resumed run has spent what it spent
// before: what is left counts from that, not from the whole budget, until its
// first call counts it anew.
func linesFor(row db.Run, maxOut int64) *softLines {
	return newSoftLines(harness.BudgetOf(row.TokenBudget),
		harness.Spent(row.InputTokens, row.CachedInputTokens, row.OutputTokens), maxOut)
}

func (e *Executor) heartbeat(ctx context.Context, runID uuid.UUID, l Lineage, stop context.CancelCauseFunc) {
	tick := time.NewTicker(e.every)
	defer tick.Stop()
	var stops <-chan time.Time
	if l.Live {
		t := time.NewTicker(e.stopEvery)
		defer t.Stop()
		stops = t.C
	}
	beaten := time.Now()

	for {
		select {
		case <-ctx.Done():
			return
		case <-stops:
			now, err := e.store.RunStopAsked(ctx, runID)
			switch {
			case err != nil: // the next heartbeat finds what this could not read
			case now.Ended:
				stop(ErrLostRun)
				return
			case now.Asked:
				stop(ErrCancelled)
				return
			}
			continue
		case <-tick.C:
		}

		cancelled, err := e.store.HeartbeatRun(ctx, db.HeartbeatRunParams{ID: runID, Worker: l.Worker})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			stop(ErrLostRun)
			return
		case err != nil && time.Since(beaten) >= e.lostAfter:
			e.logger.Error("Heartbeat lost; stopping before another worker takes the run over",
				"run", runID, "last_beat", beaten, "err", err)
			stop(ErrLostRun)
			return
		case err != nil:
			e.logger.Warn("heartbeat failed", "run", runID, "err", err)
		case cancelled != nil:
			stop(ErrCancelled)
			return
		default:
			beaten = time.Now()
		}
	}
}

func outcome(runErr, cause error) (string, string) {
	var files *filesRefused
	var unreachable *url.Error
	var answered *agent.ModelError
	switch {
	case errors.Is(cause, ErrCancelled):
		return "cancelled", ""
	case cause != nil:
		return "failed", cause.Error()
	case runErr == nil:
		return "succeeded", ""
	case errors.As(runErr, &files):
		return "failed", files.Error()
	case errors.As(runErr, &unreachable):
		return "failed", fmt.Sprintf("the model endpoint could not be reached: %v", unreachable.Err)
	case errors.As(runErr, &answered):
		return "failed", answered.Error()
	default:
		return "failed", runErr.Error()
	}
}

// finish records the run's end. ended is whether it finished here, so its
// session may now be idle; stopWorkspace asks whether it is, a follow-up
// queued included.
func (e *Executor) finish(ctx context.Context, runID uuid.UUID, worker, status, output, failure string) (ended bool, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()

	// Postgres text cannot hold a NUL, and a run whose finish fails stays running.
	output, failure = withoutNUL(output), withoutNUL(failure)
	p := db.FinishRunParams{ID: runID, Worker: worker, Status: status}
	// A run stopped at a limit keeps what it had; hold decides which.
	if status == "succeeded" || output != "" {
		p.Output = &output
	}
	if failure != "" {
		p.Error = &failure
	}

	said, _ := clip(failure)
	raw, err := json.Marshal(finishedPayload{Status: status, Error: said})
	if err != nil {
		return false, fmt.Errorf("encoding the finished event: %w", err)
	}

	n, followUp, err := e.store.FinishRunWithEvent(ctx, p, db.AppendRunEventParams{
		RunID: runID, Kind: "finished", Payload: raw, Worker: worker,
	})
	if err != nil {
		return false, fmt.Errorf("finishing run %s as %s: %w", runID, status, err)
	}
	if n == 0 {
		return false, nil
	}

	if _, err := e.store.ReapChildren(ctx, db.ReapChildrenParams{ParentID: runID, Reason: endedReason, IncludeWaiting: true}); err != nil {
		return false, fmt.Errorf("ending what run %s left running: %w", runID, err)
	}
	if followUp != uuid.Nil && e.enqueue != nil {
		if err := e.enqueue(followUp, 0); err != nil {
			e.logger.WarnContext(ctx, "run not enqueued; the sweep will start it", "run", followUp, "err", err)
		}
	}
	return true, nil
}

// stopTimeout bounds the stop of a session's workspace at its run's end.
const stopTimeout = time.Minute

// stopWorkspace stops the session's workspace room once its last run ends,
// so it gives its memory back while nobody is using it; its files stay, and
// the next call resumes it. The keeper asks again, under the room's lock,
// whether the session is still idle. Trouble is logged and never fails the
// run: the reaper stops a room left idle.
func (e *Executor) stopWorkspace(ctx context.Context, runID uuid.UUID) {
	ws := e.builder.workspaces
	if ws == nil {
		return
	}
	// A time of its own, not what is left of the run's finish: a provider's
	// pause takes seconds, and one cut off half way leaves the room stopped
	// with its row saying it runs.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
	defer cancel()
	s, err := e.store.IdleSessionOf(ctx, runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		e.logger.WarnContext(ctx, "the session's workspace was not stopped", "run", runID, "err", err)
		return
	}
	idle := func(ctx context.Context) (bool, error) { return e.store.SessionIsIdle(ctx, s.SessionID) }
	if err := ws.Rooms.Stop(ctx, s.TeamID, s.SessionID, idle); err != nil {
		e.logger.WarnContext(ctx, "the session's workspace was not stopped", "run", runID, "session", s.SessionID, "err", err)
	}
}

func startedOf(agentName string, spec agent.Spec) startedPayload {
	p := startedPayload{
		Agent: agentName, Model: spec.Model.Name, Pattern: string(spec.Pattern),
		Tools: make([]string, 0, len(spec.Tools)), Skills: make([]string, 0, len(spec.Skills)),
	}
	// Found by search or sent, they are the run's to use.
	if spec.Discovery != nil {
		for _, t := range spec.Discovery.Tools {
			p.Tools = append(p.Tools, t.Name)
		}
	}
	for _, t := range spec.Tools {
		p.Tools = append(p.Tools, t.Name)
	}
	for _, s := range spec.Skills {
		p.Skills = append(p.Skills, s.Name)
	}
	if spec.FoundBySearch() {
		for _, t := range spec.Discovery.Tools {
			p.Found = append(p.Found, t.Name)
		}
		p.Found = append(p.Found, p.Skills...)
	}
	return p
}

func runOf(r db.ClaimRunRow) db.Run {
	return db.Run{
		ID: r.ID, TeamID: r.TeamID, SessionID: r.SessionID, ParentRunID: r.ParentRunID,
		RootRunID: r.RootRunID, ParentToolCall: r.ParentToolCall, Depth: r.Depth,
		AgentID: r.AgentID, AgentName: r.AgentName, UserID: r.UserID, Status: r.Status,
		Input: r.Input, Output: r.Output, Error: r.Error, InputTokens: r.InputTokens,
		OutputTokens: r.OutputTokens, CachedInputTokens: r.CachedInputTokens, Worker: r.Worker, HeartbeatAt: r.HeartbeatAt,
		CancelRequestedAt: r.CancelRequestedAt, CreatedAt: r.CreatedAt,
		StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, TokenBudget: r.TokenBudget,
		Hub: r.Hub, MessageID: r.MessageID, ReplyToChannel: r.ReplyToChannel, Builder: r.Builder,
		Transcript: r.Transcript, TranscriptFrom: r.TranscriptFrom,
		Attempt: r.Attempt, Unattended: r.Unattended, WaitedSeconds: r.WaitedSeconds,
		WaitingSince: r.WaitingSince, WaitingFor: r.WaitingFor,
		Background: r.Background, ToldAt: r.ToldAt, BotID: r.BotID, ChainID: r.ChainID, ChainHop: r.ChainHop,
		DeviceID: r.DeviceID,
	}
}

// isTopLevel is whether a run is the root of its tree: one a person, a
// channel or a trigger started, not a delegate.
func isTopLevel(run db.Run) bool {
	return run.ParentRunID == nil
}

// streamsText is whether a run's text and reasoning are recorded as they are
// written: a run a person is waiting on, the builder or any top-level run. A
// delegated run's are its parent's to report.
func streamsText(row db.Run) bool {
	return row.Builder || isTopLevel(row)
}
