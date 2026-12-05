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
)

var (
	// ErrNotPending is a request already answered, expired or cancelled.
	ErrNotPending = errors.New("the request is no longer waiting for an answer")
	// ErrExpired is a request answered after its time: it is marked expired
	// rather than decided, and its run is resumed with that.
	ErrExpired = errors.New("the request expired before it was answered")
	// errNotHeld rolls back a park that finds the run no longer its worker's
	// to park: another worker took it, it was cancelled while this one held
	// it, or it is gone. Nothing of the park is kept, its waiting event
	// included. It never leaves parkAndReply or parkChild, which report it as
	// nothing parked.
	errNotHeld = errors.New("the run is no longer this worker's to park")
)

// Resumed is a run queued again because nothing of its tree waits any more:
// the caller enqueues it, as this attempt, once the transaction commits.
type Resumed = db.RequeueAnsweredRow

// TxStore runs a function in one transaction; *store.Store is one.
type TxStore interface {
	InTx(ctx context.Context, fn func(*db.Queries) error) error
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

// output is what the run keeps as its output: what it said, or NULL when it
// said nothing but space, as requeueOrAsk then sends nothing.
func (p parking) output() *string {
	if strings.TrimSpace(p.said) == "" {
		return nil
	}
	return &p.said
}

// waitEvent is the waiting event a parked run's reply is named by, so the
// reply sender is kicked by it and a park retried sends it once.
type waitEvent struct {
	runID uuid.UUID
	seq   int32
}

// parkAndReply parks a top-level run whose turn ended waiting: its waiting
// event, then the run set waiting with no worker, what it said as its output.
// A decision can land before the run has parked; if nothing of the tree is
// pending any more, it is queued again in the same transaction rather than
// left waiting for an answer already given. Its conversation's reply is
// written in that transaction too (requeueOrAsk). Parked is false when this
// worker no longer held the run; replied is the waiting event's seq when a
// reply was queued, which names it to the reply sender, and 0 when none was.
func parkAndReply(ctx context.Context, s TxStore, p parking) (parked bool, again *Resumed, replied int32, err error) {
	err = s.InTx(ctx, func(q *db.Queries) error {
		seq, err := recordWaiting(ctx, q, p)
		if err != nil {
			return err
		}
		if err := stillHeld(q.ParkRun(ctx, db.ParkRunParams{ID: p.runID, Worker: p.worker, Said: p.output(), WaitingFor: string(p.why)})); err != nil {
			return err
		}
		var sent bool
		again, sent, err = requeueOrAsk(ctx, q, waitEvent{p.runID, seq}, p.said)
		if sent {
			replied = seq
		}
		return err
	})
	if errors.Is(err, errNotHeld) {
		return false, nil, 0, nil
	}
	if err != nil {
		return false, nil, 0, err
	}
	return true, again, replied, nil
}

// parkChild parks a delegate the same way, what it said kept as its report.
// It is never queued and replies to nobody: its parent's call takes it up
// again, and the root is what is queued. A delegate this worker no longer
// holds is left as it is.
func parkChild(ctx context.Context, s TxStore, p parking) error {
	err := s.InTx(ctx, func(q *db.Queries) error {
		if _, err := recordWaiting(ctx, q, p); err != nil {
			return err
		}
		return stillHeld(q.ParkChild(ctx, db.ParkChildParams{ID: p.runID, Worker: p.worker, Said: p.output(), WaitingFor: string(p.why)}))
	})
	if errors.Is(err, errNotHeld) {
		return nil
	}
	return err
}

// stillHeld is the outcome of setting a held run waiting: errNotHeld when no row
// was, so the park rolls back.
func stillHeld(n int64, err error) error {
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
// worker no longer holds the run.
func recordWaiting(ctx context.Context, q *db.Queries, p parking) (int32, error) {
	if _, err := q.LockRunSession(ctx, p.runID); errors.Is(err, pgx.ErrNoRows) {
		return 0, errNotHeld
	} else if err != nil {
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
// conversation: those words were written for the person, and the turn it
// resumes with takes them as read. Blank, nothing is sent, not even the
// waiting line, since it does not wait. With something pending, its
// conversation is asked. Sent is whether a reply was queued.
func requeueOrAsk(ctx context.Context, q *db.Queries, at waitEvent, said string) (*Resumed, bool, error) {
	row, err := q.RequeueAnswered(ctx, at.runID)
	if errors.Is(err, pgx.ErrNoRows) {
		sent, err := ask(ctx, q, at, said)
		return nil, sent, err
	}
	if err != nil {
		return nil, false, fmt.Errorf("queue it again: %w", err)
	}
	if strings.TrimSpace(said) == "" {
		return &row, false, nil
	}
	sent, err := sendSaid(ctx, q, at, said)
	return &row, sent, err
}

// ask queues the prompt a waiting top-level run's conversation is sent: what
// the run said, then the brain's footer for each request its tree still
// asks. Its person is asked to answer in the chat only where they may approve
// their own; otherwise the chat is told an approver was asked. A run that
// answers no channel inserts nothing.
func ask(ctx context.Context, q *db.Queries, at waitEvent, said string) (bool, error) {
	pending, err := q.ListTreePending(ctx, at.runID)
	if err != nil {
		return false, fmt.Errorf("list what it asks: %w", err)
	}
	questions, err := q.ListTreePendingQuestions(ctx, at.runID)
	if err != nil {
		return false, fmt.Errorf("list what it asks its person: %w", err)
	}
	said = withQuestions(said, questions)
	// Empty only when what the tree waits for is sandbox room or an answer:
	// a run that has just parked goes back to the queue when nothing of its
	// tree is pending and no room is still waited for.
	if len(pending) == 0 {
		return tellWaiting(ctx, q, at, said)
	}
	maySelf := map[uuid.UUID]bool{}
	reqs := make([]approval.PromptRequest, len(pending))
	for i, a := range pending {
		self := false
		if a.RequestedFor != nil {
			may, seen := maySelf[*a.RequestedFor]
			if !seen {
				if may, err = q.MemberMay(ctx, db.MemberMayParams{
					TeamID: a.TeamID, UserID: *a.RequestedFor, Action: "approval:self",
				}); err != nil {
					return false, fmt.Errorf("may %s approve their own: %w", *a.RequestedFor, err)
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
	detail, err := json.Marshal(approval.Prompt{Requests: reqs})
	if err != nil {
		return false, fmt.Errorf("encode the prompt: %w", err)
	}
	n, err := q.InsertApprovalPrompt(ctx, db.InsertApprovalPromptParams{
		RunID: at.runID, EventSeq: at.seq, Text: approval.PromptText(said, reqs, time.Now()), Detail: detail,
	})
	if err != nil {
		return false, fmt.Errorf("ask its conversation: %w", err)
	}
	return n > 0, nil
}

// withQuestions is what a run said as it parked, with each question its tree
// asks after it, as it was asked: a delegate's named, so the person knows
// who asks, and how to answer.
func withQuestions(said string, questions []db.ListTreePendingQuestionsRow) string {
	if len(questions) == 0 {
		return said
	}
	var b strings.Builder
	if s := strings.TrimSpace(said); s != "" {
		b.WriteString(s + "\n\n")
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
	if len(questions) > 1 {
		b.WriteString("\nReply here to answer the first; each message after answers the next.")
	} else {
		b.WriteString("\nReply here to answer.")
	}
	return b.String()
}

// tellWaiting sends a run's conversation what it said as it parked to wait
// for sandbox room or an answer, or, when it said nothing, that it waits.
func tellWaiting(ctx context.Context, q *db.Queries, at waitEvent, said string) (bool, error) {
	if strings.TrimSpace(said) == "" {
		said = waitingQuietly
	}
	return sendSaid(ctx, q, at, said)
}

// sendSaid queues what a top-level run said as it parked for its
// conversation, whatever the channel's reply mode, named by its waiting event
// so a park retried sends it once. A run that answers no channel it can post
// to inserts nothing.
func sendSaid(ctx context.Context, q *db.Queries, at waitEvent, said string) (bool, error) {
	n, err := q.InsertWaitingReply(ctx, db.InsertWaitingReplyParams{RunID: at.runID, EventSeq: at.seq, Text: said})
	if err != nil {
		return false, fmt.Errorf("queue its waiting reply: %w", err)
	}
	return n > 0, nil
}

// A decision is one person's answer to one request, as it is written.
type decision struct {
	ID, TeamID uuid.UUID
	By         uuid.UUID
	// Status is approved or denied.
	Status string
	// Scope is once or run.
	Scope  string
	Reason *string
	Via    string
	// Allowed is whether By may answer this request, asked once the row is
	// held so it reads what is decided, not what was read before the lock.
	Allowed func(db.Approval) error
}

// decideApproval answers a request, in one transaction: the session taken
// first, as every writer of a run's events takes it, then the request, held
// until the answer is written; the answer, its event on the asking run, and
// the root run queued again when nothing of its tree waits any more. A
// request past its time is marked expired instead, and the run resumes with
// that: ErrExpired, committed. Anything else no longer pending is
// ErrNotPending, with the request as it stands.
func decideApproval(ctx context.Context, s TxStore, d decision) (db.Approval, *Resumed, error) {
	var (
		out     db.Approval
		again   *Resumed
		outcome error
	)
	err := s.InTx(ctx, func(q *db.Queries) error {
		found, err := q.GetApproval(ctx, db.GetApprovalParams{ID: d.ID, TeamID: d.TeamID})
		if err != nil {
			return err
		}
		if _, err := q.LockRunSession(ctx, found.RunID); err != nil {
			return fmt.Errorf("lock the session of run %s: %w", found.RunID, err)
		}
		a, err := q.LockApproval(ctx, db.LockApprovalParams{ID: d.ID, TeamID: d.TeamID})
		if err != nil {
			return err
		}
		out = a
		if a.Status != "pending" {
			outcome = ErrNotPending
			return nil
		}

		status, via, by, scope, reason := d.Status, d.Via, &d.By, &d.Scope, d.Reason
		if !time.Now().Before(a.ExpiresAt) {
			status, via, by, scope, reason, outcome = "expired", "sweep", nil, nil, nil, ErrExpired
		} else if err := d.Allowed(a); err != nil {
			return err
		}

		if out, err = q.DecideApproval(ctx, db.DecideApprovalParams{
			ID: a.ID, TeamID: a.TeamID, Status: status, DecidedBy: by, DecidedVia: &via,
			DecisionScope: scope, Reason: reason,
		}); err != nil {
			return fmt.Errorf("record the answer: %w", err)
		}
		payload, err := json.Marshal(decided{
			ApprovalID: out.ID, Decision: out.Status, By: out.DecidedBy, Via: out.DecidedVia, Scope: out.DecisionScope,
		})
		if err != nil {
			return fmt.Errorf("encode the answer: %w", err)
		}
		if _, err := q.AppendBrainRunEvent(ctx, db.AppendBrainRunEventParams{
			RunID: a.RunID, Kind: "approval_decided", Payload: payload,
		}); err != nil {
			return fmt.Errorf("record the answer on run %s: %w", a.RunID, err)
		}
		row, err := q.RequeueAnswered(ctx, a.RootRunID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("queue run %s again: %w", a.RootRunID, err)
		}
		again = &row
		return nil
	})
	if err != nil {
		return db.Approval{}, nil, err
	}
	return out, again, outcome
}

// decided is the approval_decided event, as the run's trace and the
// conversation's stream show it.
type decided struct {
	ApprovalID uuid.UUID  `json:"approval_id"`
	Decision   string     `json:"decision"`
	By         *uuid.UUID `json:"by"`
	Via        *string    `json:"via"`
	Scope      *string    `json:"scope,omitempty"`
}
