package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/holds"
)

// waitingPayload is the waiting event: why the run waits, and what it said
// about it in its own words, for the stream and the channel to show beside
// the request. Said is kept as the run said it, as its output is; only what
// its conversation is sent is trimmed (sendSaid, approval.PromptText).
type waitingPayload struct {
	Reason string `json:"reason"`
	Said   string `json:"said,omitempty"`
}

// waitsFor is what a parked run waits for: a person's approval, a person's
// answer to what it asked, or room in the team's sandbox. A run that waits
// for a person and for room waits for the person, whose part is the one to
// act on; one asked for an approval and an answer waits for the approval,
// which says more. It is stored as runs.waiting_for and sent as the waiting
// event's reason, which the stream's run_waiting carries.
type waitsFor string

const (
	waitsForPerson    waitsFor = "approval"
	waitsForQuestion  waitsFor = "question"
	waitsForRoom      waitsFor = "sandbox"
	waitsForDelegates waitsFor = "delegates"
)

// errNotHeld rolls back a park that finds the run no longer its worker's to
// park: another worker took it, it was cancelled while this one held it, or
// it is gone. Nothing of the park is kept, its waiting event included. It
// never leaves parkAndReply or parkChild, which report it as nothing parked.
var errNotHeld = errors.New("the run is no longer this worker's to park")

// park ends a run's attempt without finishing it: its turn ended with a
// person still to answer, or with an answer it has not been told, with
// sandbox room still to come, or with a child that waits. What it said is
// kept as its output, and it waits holding no worker. A root whose answers all came before it parked goes straight back
// to the queue; a delegate is left for its parent, which reads what it said
// as its report and waits in turn.
func (e *Executor) park(ctx context.Context, row db.Run, l Lineage, said string, why waitsFor) error {
	ctx = context.WithoutCancel(ctx)
	p := parking{runID: row.ID, worker: l.Worker, why: why, said: said}
	var after *afterPark
	var err error
	if !isTopLevel(row) {
		err = parkChild(ctx, e.store, p)
	} else {
		after, err = parkAndReply(ctx, e.store, p)
	}
	if err != nil {
		return fmt.Errorf("parking run %s: %w", row.ID, err)
	}
	e.afterParking(ctx, row, after)
	return nil
}

// afterParking kicks the reply a root's park queued and enqueues it if the
// park queued it again. A delegate leaves nothing to do, and so does a run no
// longer held (nil).
func (e *Executor) afterParking(ctx context.Context, row db.Run, after *afterPark) {
	if after == nil {
		return
	}
	// Kicked by the waiting event, as a step is: kicked by the run, it would
	// take the run's own kick, and its answer would wait for the sweep.
	if after.reply != nil && e.kickEvent != nil {
		if err := e.kickEvent(after.reply.runID, after.reply.seq); err != nil {
			e.logger.WarnContext(ctx, "reply not kicked; the sweep will send it", "run", row.ID, "err", err)
		}
	}
	if after.again == nil || e.enqueue == nil {
		return
	}
	if err := e.enqueue(after.again.ID, after.again.Attempt); err != nil {
		e.logger.WarnContext(ctx, "run not enqueued; the sweep will start it", "run", after.again.ID, "err", err)
	}
}

// parkForDelegates parks a root whose turn ended with a delegate still at
// work in the background: it holds no worker, and the next report, a
// person's message or the sweep wakes it (Queries.WakeParked). What it said goes
// to its conversation, as any park's does, but never through requeueOrAsk,
// whose RequeueAnswered would queue it again at once: nothing of its tree is
// pending. quiet parks it again saying nothing new, as a root woken with
// nothing to read does.
//
// The run's row is locked before the park, as the wake locks it
// (Queries.ParkForDelegatesLocked), so a delegate finishing meanwhile is
// never missed: one that finished first
// leaves a report the park sees, and then the run is parked and queued again
// in the same step, to read it on a new attempt.
func (e *Executor) parkForDelegates(ctx context.Context, row db.Run, l Lineage, said string, quiet bool) error {
	ctx = context.WithoutCancel(ctx)
	p := parking{runID: row.ID, worker: l.Worker, why: waitsForDelegates, said: said}
	var after afterPark
	err := e.store.InTx(ctx, func(q *db.Queries) error {
		seq, err := recordWaiting(ctx, q, p)
		if err != nil {
			return err
		}
		parked, err := q.ParkForDelegatesLocked(ctx, db.ParkForDelegatesParams{ID: p.runID, Worker: p.worker, Said: p.output()})
		if err != nil {
			return fmt.Errorf("set it waiting for its delegates: %w", err)
		}
		if parked == 0 {
			// A report is in: parked and queued again at once.
			if err := notHeldIfNone(q.ParkRun(ctx, db.ParkRunParams{
				ID: p.runID, Worker: p.worker, Said: p.output(), WaitingFor: string(waitsForDelegates),
			})); err != nil {
				return err
			}
			// Parked for its delegates just now, under the lock: always woken.
			woke, _, err := q.WakeParked(ctx, p.runID)
			if err != nil {
				return fmt.Errorf("queue it again for a report: %w", err)
			}
			after.again = &Resumed{ID: woke.ID, Attempt: woke.Attempt}
		}
		if quiet || blank(said) {
			return nil
		}
		after.reply, err = sendSaid(ctx, q, waitEvent{runID: p.runID, seq: seq}, said)
		return err
	})
	if errors.Is(err, errNotHeld) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("parking run %s for its delegates: %w", row.ID, err)
	}
	e.afterParking(ctx, row, &after)
	return nil
}

// outputOf is what a run last said, kept as its output; empty for none.
func outputOf(row db.Run) string {
	if row.Output == nil {
		return ""
	}
	return *row.Output
}

// parking is a run's park as its turn ended: the run, the worker that holds
// it, what it waits for and what it said. Its waiting event carries the last
// two; what it said is also kept as its output.
type parking struct {
	runID  uuid.UUID
	worker string
	why    waitsFor
	said   string
}

// output is what the run keeps as its output: what it said, as it said it,
// or NULL when it said nothing but space.
func (p parking) output() *string {
	if blank(p.said) {
		return nil
	}
	return &p.said
}

// blank is whether a run said nothing but space.
func blank(said string) bool {
	return strings.TrimSpace(said) == ""
}

// waitEvent is the waiting event a parked run's reply is named by: the reply
// sender is kicked by it, and a reply queued twice for one event is one row.
// A park retried never gets that far, since the run is no longer held and
// the retry rolls back (errNotHeld); the key is what holds if it ever did.
type waitEvent struct {
	runID uuid.UUID
	seq   int32
}

// ifQueued is the event when its reply was queued, n rows inserted, and nil
// when nothing was.
func (at waitEvent) ifQueued(n int64) *waitEvent {
	if n == 0 {
		return nil
	}
	return &at
}

// afterPark is what a top-level run's park leaves for once it commits: the
// run to enqueue, when it was queued again, and the waiting event that names
// the reply to kick, when one was queued.
type afterPark struct {
	again *Resumed
	reply *waitEvent
}

// parkAndReply parks a top-level run whose turn ended waiting: its waiting
// event, then the run set waiting with no worker, what it said as its output.
// A decision can land before the run has parked; if nothing of the tree is
// pending any more, it is queued again in the same transaction rather than
// left waiting for an answer already given. Its conversation's reply is
// written in that transaction too (requeueOrAsk). Nil, and no error, when
// this worker no longer held the run, or it is gone.
func parkAndReply(ctx context.Context, s TxStore, p parking) (*afterPark, error) {
	var after afterPark
	err := s.InTx(ctx, func(q *db.Queries) error {
		seq, err := recordWaiting(ctx, q, p)
		if err != nil {
			return err
		}
		err = notHeldIfNone(q.ParkRun(ctx, db.ParkRunParams{
			ID: p.runID, Worker: p.worker, Said: p.output(), WaitingFor: string(p.why),
		}))
		if err != nil {
			return err
		}
		after.again, after.reply, err = requeueOrAsk(ctx, q, waitEvent{runID: p.runID, seq: seq}, p.said)
		return err
	})
	if errors.Is(err, errNotHeld) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &after, nil
}

// parkChild parks a delegate the same way, what it said kept as its report.
// It is never queued and replies to nobody: its parent's call takes it up
// again, and the root is what is queued. A delegate this worker no longer
// holds, or that is gone, is left as it is.
func parkChild(ctx context.Context, s TxStore, p parking) error {
	err := s.InTx(ctx, func(q *db.Queries) error {
		if _, err := recordWaiting(ctx, q, p); err != nil {
			return err
		}
		return notHeldIfNone(q.ParkChild(ctx, db.ParkChildParams{
			ID: p.runID, Worker: p.worker, Said: p.output(), WaitingFor: string(p.why),
		}))
	})
	if errors.Is(err, errNotHeld) {
		return nil
	}
	return err
}

// notHeldIfNone is the outcome of setting a held run waiting: errNotHeld when
// no row was updated, so the park rolls back.
func notHeldIfNone(n int64, err error) error {
	if err != nil {
		return fmt.Errorf("set it waiting: %w", err)
	}
	if n == 0 {
		return errNotHeld
	}
	return nil
}

// recordWaiting takes the run's session, as every writer of its events does,
// and appends its waiting event: why it waits and what it said, for the
// stream and the channel to show beside the request. errNotHeld when this
// worker no longer holds the run, or it is gone.
func recordWaiting(ctx context.Context, q *db.Queries, p parking) (int32, error) {
	// The park writes the run, which a bind carrying the run's user
	// rewrites: the user first (store/members.go).
	err := holds.UserOf(ctx, q, p.runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errNotHeld
	}
	if err != nil {
		return 0, fmt.Errorf("hold its user: %w", err)
	}
	_, err = q.LockRunSession(ctx, p.runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errNotHeld
	}
	if err != nil {
		return 0, fmt.Errorf("lock its session: %w", err)
	}
	payload, err := json.Marshal(waitingPayload{Reason: string(p.why), Said: p.said})
	if err != nil {
		return 0, fmt.Errorf("encode the waiting event: %w", err)
	}
	seq, err := q.AppendRunEvent(ctx, db.AppendRunEventParams{
		RunID: p.runID, Worker: p.worker, Kind: "waiting", Payload: payload,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errNotHeld
	}
	if err != nil {
		return 0, fmt.Errorf("record that it waits: %w", err)
	}
	return seq, nil
}

// requeueOrAsk follows a top-level run's park. With nothing of its tree
// pending any more it is queued again, and what it said still goes to its
// conversation: those words were written for the person. Blank, nothing is
// sent, not even the waiting line, since it does not wait. With something
// pending, its conversation is asked. The waiting event returned names the
// reply queued, nil when none was.
func requeueOrAsk(ctx context.Context, q *db.Queries, at waitEvent, said string) (*Resumed, *waitEvent, error) {
	row, err := q.RequeueAnswered(ctx, at.runID)
	if errors.Is(err, pgx.ErrNoRows) {
		reply, err := queuePrompt(ctx, q, at, said)
		return nil, reply, err
	}
	if err != nil {
		return nil, nil, fmt.Errorf("queue it again: %w", err)
	}
	if blank(said) {
		return &row, nil, nil
	}
	reply, err := sendSaid(ctx, q, at, said)
	return &row, reply, err
}

// queuePrompt queues the prompt a waiting top-level run's conversation is
// sent: what the run said, then the brain's footer for each request its tree
// still asks (promptRequests). A run that answers no channel inserts
// nothing, and returns nil.
func queuePrompt(ctx context.Context, q *db.Queries, at waitEvent, said string) (*waitEvent, error) {
	pending, err := q.ListTreePending(ctx, at.runID)
	if err != nil {
		return nil, fmt.Errorf("list what it asks: %w", err)
	}
	questions, err := q.ListTreePendingQuestions(ctx, at.runID)
	if err != nil {
		return nil, fmt.Errorf("list what it asks its person: %w", err)
	}
	if len(questions) > 0 {
		who, err := q.WhoAnswers(ctx, at.runID)
		if err != nil {
			return nil, fmt.Errorf("who can answer what it asks: %w", err)
		}
		said = withQuestions(said, questions, who)
	}
	// Empty only when what the tree waits for is sandbox room or an answer:
	// a run that has just parked goes back to the queue when nothing of its
	// tree is pending and no room is still waited for.
	if len(pending) == 0 {
		return tellWaiting(ctx, q, at, said)
	}
	reqs, err := promptRequests(ctx, q, pending)
	if err != nil {
		return nil, err
	}
	detail, err := json.Marshal(approval.Prompt{Requests: reqs, Said: approval.Said(said)})
	if err != nil {
		return nil, fmt.Errorf("encode the prompt: %w", err)
	}
	n, err := q.InsertApprovalPrompt(ctx, db.InsertApprovalPromptParams{
		RunID: at.runID, EventSeq: at.seq, Text: approval.PromptText(said, reqs, time.Now()), Detail: detail,
	})
	if err != nil {
		return nil, fmt.Errorf("ask its conversation: %w", err)
	}
	return at.ifQueued(n), nil
}

// promptRequests is each pending request as its prompt carries it. Its
// person is asked to answer in the chat only where they may approve their
// own; otherwise the chat is told an approver was asked.
func promptRequests(ctx context.Context, q *db.Queries, pending []db.Approval) ([]approval.PromptRequest, error) {
	maySelf := map[uuid.UUID]bool{}
	reqs := make([]approval.PromptRequest, len(pending))
	for i, a := range pending {
		self := false
		if a.RequestedFor != nil {
			may, seen := maySelf[*a.RequestedFor]
			if !seen {
				var err error
				if may, err = q.MemberMay(ctx, db.MemberMayParams{
					TeamID: a.TeamID, UserID: *a.RequestedFor, Action: "approval:self",
				}); err != nil {
					return nil, fmt.Errorf("may %s approve their own: %w", *a.RequestedFor, err)
				}
				maySelf[*a.RequestedFor] = may
			}
			self = may
		}
		r := approval.PromptRequest{
			ID: a.ID.String(), Tool: a.Tool, Summary: a.Summary, ExpiresAt: a.ExpiresAt,
			Ask: approval.AsksInChat(a.RequireOther, self),
		}
		if r.Ask {
			r.Code = a.Code
		}
		reqs[i] = r
	}
	return reqs, nil
}

// withQuestions is what a run said as it parked, with each question its tree
// asks after it, as it was asked: a delegate's named, so the person knows
// who asks, and how to answer: by the word the bot is called by, where it has
// one, and else by its name where several people are. There, who can, too: what a
// schedule or a watcher asks is its owner's to answer, as it always was.
func withQuestions(said string, questions []db.ListTreePendingQuestionsRow, who db.WhoAnswersRow) string {
	var b strings.Builder
	if !blank(said) {
		b.WriteString(strings.TrimSpace(said) + "\n\n")
	}
	for i, q := range questions {
		if len(questions) > 1 {
			fmt.Fprintf(&b, "%d. ", i+1)
		}
		if q.Delegated {
			b.WriteString(q.AgentName + " asks: ")
		}
		b.WriteString(q.Question + "\n")
	}
	how, call, next := "To answer", "", "."
	switch {
	case who.TriggerWord != "":
		call = ", write " + who.TriggerWord + " in your message here"
	case who.Shared:
		call = ", mention me here"
	default:
		how = "Reply here to answer"
	}
	if len(questions) > 1 {
		how, next = how+" the first", "; each message after answers the next."
	}
	b.WriteString("\n" + how + call + next)
	switch can := answerableBy(who.OpenTo); {
	case who.Shared && who.Fired:
		b.WriteString(" Only " + calledOr(who.AskedOf, "whoever set this up") + " can.")
	case who.Shared:
		b.WriteString(" " + strings.ToUpper(can[:1]) + can[1:] + " can.")
	}
	return b.String()
}

// tellWaiting sends a run's conversation what it said as it parked to wait
// for sandbox room or an answer, or, when it said nothing, that it waits.
func tellWaiting(ctx context.Context, q *db.Queries, at waitEvent, said string) (*waitEvent, error) {
	if blank(said) {
		said = waitingQuietly
	}
	return sendSaid(ctx, q, at, said)
}

// sendSaid queues what a top-level run said as it parked for its
// conversation, trimmed as a prompt is, whatever the channel's reply mode.
// It is named by its waiting event, returned, so a park retried sends it
// once. A run that answers no channel it can post to inserts nothing, and
// returns nil. said is never blank: its callers send nothing for that, or
// the waiting line.
func sendSaid(ctx context.Context, q *db.Queries, at waitEvent, said string) (*waitEvent, error) {
	n, err := q.InsertWaitingReply(ctx, db.InsertWaitingReplyParams{RunID: at.runID, EventSeq: at.seq, Text: strings.TrimSpace(said)})
	if err != nil {
		return nil, fmt.Errorf("queue its waiting reply: %w", err)
	}
	return at.ifQueued(n), nil
}
