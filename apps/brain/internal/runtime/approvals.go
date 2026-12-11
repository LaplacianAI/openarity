package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/holds"
)

var (
	// ErrNotPending is a request already answered, expired or cancelled.
	ErrNotPending = errors.New("the request is no longer waiting for an answer")
	// ErrExpired is a request answered after its time: it is marked expired
	// rather than decided, and its run is resumed with that.
	ErrExpired = errors.New("the request expired before it was answered")
	// ErrAnswererGone is a person deleted before their answer was written.
	ErrAnswererGone = errors.New("the person answering is no longer a user")
)

// Resumed is a run queued again because nothing of its tree waits any more:
// the caller enqueues it, as this attempt, once the transaction commits.
type Resumed = db.RequeueAnsweredRow

// TxStore runs a function in one transaction; *store.Store is one.
type TxStore interface {
	InTx(ctx context.Context, fn func(*db.Queries) error) error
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

// decideApproval answers a request, in one transaction: the person answering
// held first, then the session, as every writer of a run's events takes it,
// then the request, held until the answer is written; the answer, its event
// on the asking run, and the root run queued again when nothing of its tree
// waits any more. A request past its time is marked expired instead, and the
// run resumes with that: ErrExpired, committed. Anything else no longer
// pending is ErrNotPending, with the request as it stands.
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
		// The answer names its person, and queuing the root again writes the
		// root's run, which names its own: users come before the rows that
		// name them (store/members.go), so a sender's bind holding either is
		// waited for here, before the session is taken, both in id order.
		err = holds.RunUserAnd(ctx, q, found.RootRunID, d.By)
		if errors.Is(err, holds.ErrUserGone) {
			return ErrAnswererGone
		}
		if err != nil {
			return fmt.Errorf("hold the people of request %s: %w", found.ID, err)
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
