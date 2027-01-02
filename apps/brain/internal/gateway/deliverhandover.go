package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// handoversPerDrain is how many pending hand-overs one drain takes.
const handoversPerDrain = 20

// maxHandoverAttempts is how many deliveries of one hand-over may fail
// before it is refused: one that always fails would otherwise be retried on
// every drain forever.
const maxHandoverAttempts = 5

// HandoverQueries are what delivering a hand-over reads and writes, in one
// transaction per hand-over, holding its conversation as a message's
// delivery does.
type HandoverQueries interface {
	// HoldRunsUsers takes the people the runs name, before the
	// conversation, in the order of store/members.go (holds.RunsUsers).
	HoldRunsUsers(ctx context.Context, runIDs ...uuid.UUID) error
	Savepoint(ctx context.Context, name string) error
	ReleaseSavepoint(ctx context.Context, name string) error
	RollbackToSavepoint(ctx context.Context, name string) error
	ClaimPendingHandover(ctx context.Context, skip []uuid.UUID) (db.Handover, error)
	BumpHandoverAttempts(ctx context.Context, id uuid.UUID) (int32, error)
	SettleHandover(ctx context.Context, arg db.SettleHandoverParams) (int64, error)
	InsertChainLine(ctx context.Context, arg db.InsertChainLineParams) (int64, error)
	LockSession(ctx context.Context, id uuid.UUID) (uuid.UUID, error)
	GetChainView(ctx context.Context, id uuid.UUID) (db.GetChainViewRow, error)
	FromSignedOutDevice(ctx context.Context, runID uuid.UUID) (bool, error)
	ActiveAgentRun(ctx context.Context, arg db.ActiveAgentRunParams) (uuid.UUID, error)
	PersonOfRun(ctx context.Context, id uuid.UUID) (*uuid.UUID, error)
	SteerTree(ctx context.Context, arg db.SteerTreeParams) (string, error)
	WakeParked(ctx context.Context, run uuid.UUID) (db.WakeForReportRow, bool, error)
	CreateHandoverRun(ctx context.Context, arg db.CreateHandoverRunParams) (db.Run, error)
}

// HandoverStore runs a hand-over's delivery in a transaction.
type HandoverStore interface {
	InHandoverTx(ctx context.Context, fn func(HandoverQueries) error) error
}

// Handovers delivers pending hand-overs: each to its agent in its
// conversation, as a person's message to that agent is delivered.
type Handovers struct {
	store  HandoverStore
	runs   Enqueuer
	logger *slog.Logger
}

func NewHandovers(s HandoverStore, runs Enqueuer, logger *slog.Logger) *Handovers {
	return &Handovers{store: s, runs: runs, logger: logger}
}

// deliveryOutcome is what one delivery did, acted on once it commits.
type deliveryOutcome struct {
	run     uuid.UUID
	resumed *db.RequeueAnsweredRow
}

// Drain delivers what is pending now, one hand-over per transaction, and
// says how many it settled. A delivery that fails is rolled back and counted
// in a transaction of its own, then left for the next drain, each tried once
// a drain so a passing fault does not spend every attempt at once; past
// maxHandoverAttempts it is refused. One failing never holds up the rest.
func (h *Handovers) Drain(ctx context.Context) (int, error) {
	done := 0
	var failed []uuid.UUID
	for done < handoversPerDrain && len(failed) < handoversPerDrain {
		var out deliveryOutcome
		var ho db.Handover
		claimed := false
		err := h.store.InHandoverTx(ctx, func(q HandoverQueries) error {
			var err error
			switch ho, err = q.ClaimPendingHandover(ctx, failed); {
			case errors.Is(err, pgx.ErrNoRows):
				return nil
			case err != nil:
				return fmt.Errorf("claim a pending hand-over: %w", err)
			}
			claimed = true
			out, err = deliverHandover(ctx, q, ho)
			return err
		})
		switch {
		case err != nil && !claimed:
			return done, err
		case err != nil:
			failed = append(failed, ho.ID)
			h.failed(ctx, ho, err)
			continue
		case !claimed:
			return done, nil
		}
		done++
		h.follow(ctx, out)
	}
	return done, nil
}

// failed counts a delivery that failed, and refuses the hand-over once it
// has failed maxHandoverAttempts times. Counting it failing is logged, not
// returned: the drain goes on to the rest.
func (h *Handovers) failed(ctx context.Context, ho db.Handover, cause error) {
	// A drain cut short (shutdown) or a lock given up for another is no
	// fault of the hand-over's: it is left as it was, uncounted.
	if ctx.Err() != nil {
		h.logger.InfoContext(ctx, "hand-over left for the next drain", "handover", ho.ID, "err", cause)
		return
	}
	refused := false
	err := h.store.InHandoverTx(ctx, func(q HandoverQueries) error {
		n, err := q.BumpHandoverAttempts(ctx, ho.ID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil // settled meanwhile
		case err != nil:
			return err
		case n < maxHandoverAttempts:
			return nil
		}
		refused = true
		return settleRefused(ctx, q, ho, reasonFailed)
	})
	// Told after the refusal commits, in a transaction of its own: a chat
	// line that cannot be written must not undo the refusal, or the
	// hand-over would be tried forever.
	if err == nil && refused {
		if terr := h.store.InHandoverTx(ctx, func(q HandoverQueries) error { return tellRefused(ctx, q, ho, reasonFailed) }); terr != nil {
			h.logger.ErrorContext(ctx, "hand-over refused, but the chat not told", "handover", ho.ID, "err", terr)
		}
	}
	switch {
	case err != nil:
		h.logger.ErrorContext(ctx, "hand-over's failure not counted", "handover", ho.ID, "err", err, "cause", cause)
	case refused:
		h.logger.ErrorContext(ctx, "hand-over refused after its deliveries failed", "handover", ho.ID, "err", cause)
	default:
		h.logger.WarnContext(ctx, "hand-over not delivered; tried again at the next drain", "handover", ho.ID, "err", cause)
	}
}

// refuse settles a hand-over refused, with why, and tells the chat, as the
// agent it was handed to: the tagging agent was told it was handed over,
// and the chat would otherwise wait for an answer that never comes. A stop
// is told by its own line, so it is not told again here.
func refuse(ctx context.Context, q HandoverQueries, ho db.Handover, reason string) error {
	if err := settleRefused(ctx, q, ho, reason); err != nil {
		return err
	}
	return tellRefused(ctx, q, ho, reason)
}

// settleRefused marks the hand-over refused, with why, if it is still
// pending (errNotPending when it is not).
func settleRefused(ctx context.Context, q HandoverQueries, ho db.Handover, reason string) error {
	if err := settled(q.SettleHandover(ctx, db.SettleHandoverParams{ID: ho.ID, State: string(HandoverRefused), Reason: &reason})); err != nil {
		return fmt.Errorf("refuse hand-over %s: %w", ho.ID, err)
	}
	return nil
}

// tellRefused tells the chat a hand-over was refused, as the agent that
// handed it: every refusal but a stop's, which a stop's own line tells.
func tellRefused(ctx context.Context, q HandoverQueries, ho db.Handover, reason string) error {
	if reason == reasonStopped || ho.FromRunID == nil {
		return nil
	}
	line := fmt.Sprintf("%s's hand-over was not taken up: %s. Reply here to carry on.", ho.FromAgent, reason)
	if _, err := q.InsertChainLine(ctx, db.InsertChainLineParams{RunID: *ho.FromRunID, Text: line}); err != nil {
		return fmt.Errorf("tell the chat hand-over %s was refused: %w", ho.ID, err)
	}
	return nil
}

// settled is a settle's error, or that it changed nothing: the row is held
// from its claim, so a settle that finds it no longer pending is a fault.
func settled(n int64, err error) error {
	switch {
	case err != nil:
		return err
	case n == 0:
		return errNotPending
	}
	return nil
}

var errNotPending = errors.New("the hand-over was no longer pending")

// The reasons a hand-over is refused at its delivery, as handovers.reason
// keeps them: words of the brain's own, never an error's.
const (
	reasonStopped = db.ReasonChainStopped
	reasonSpent   = "the chain's budget is spent"
	reasonFailed  = "its delivery kept failing"
	// reasonSignedOut: a lost computer's orders do not go on. A sign-out stops
	// the chains it finds; this is one begun as it looked.
	reasonSignedOut = "the device it was asked from was signed out"
)

func (h *Handovers) follow(ctx context.Context, out deliveryOutcome) {
	if h.runs == nil {
		return
	}
	switch {
	case out.run != uuid.Nil:
		if err := h.runs.Enqueue(ctx, out.run); err != nil {
			h.logger.WarnContext(ctx, "handed run not enqueued; the sweep will start it", "run", out.run, "err", err)
		}
	case out.resumed != nil:
		if err := h.runs.Resume(ctx, out.resumed.ID, out.resumed.Attempt); err != nil {
			h.logger.WarnContext(ctx, "handed run not resumed; the sweep will start it", "run", out.resumed.ID, "err", err)
		}
	}
}

// deliverHandover hands one over: refused when its chain was stopped since
// it was written; else the agent's run at work in the conversation is
// steered with the post (woken when it waits on its delegates), and with
// none a run starts, its input the post, on what the chain has left.
func deliverHandover(ctx context.Context, q HandoverQueries, ho db.Handover) (deliveryOutcome, error) {
	// The people first, then the conversation (store/members.go), as a post
	// deciding hand-overs and a stop hold them: a stop that committed
	// meanwhile is read below. The people are the tagging run's, whom a
	// handed run names, and the handed agent's run at work's, which a steer
	// or a wake writes: found before the conversation is held, and found
	// again after, held afresh when another began meanwhile.
	active, person, err := holdDeliveryPeople(ctx, q, ho)
	if err != nil {
		return deliveryOutcome{}, err
	}
	settle := func(state HandoverState, run *uuid.UUID) error {
		if err := settled(q.SettleHandover(ctx, db.SettleHandoverParams{ID: ho.ID, State: string(state), RunID: run})); err != nil {
			return fmt.Errorf("settle hand-over %s as %s: %w", ho.ID, state, err)
		}
		return nil
	}
	chain, err := q.GetChainView(ctx, ho.ChainID)
	if err != nil {
		return deliveryOutcome{}, fmt.Errorf("read chain %s: %w", ho.ChainID, err)
	}
	if chain.StoppedAt != nil {
		return deliveryOutcome{}, refuse(ctx, q, ho, reasonStopped)
	}
	if ho.FromRunID != nil {
		switch out, err := q.FromSignedOutDevice(ctx, *ho.FromRunID); {
		case err != nil:
			return deliveryOutcome{}, fmt.Errorf("where run %s was asked from: %w", *ho.FromRunID, err)
		case out:
			return deliveryOutcome{}, refuse(ctx, q, ho, reasonSignedOut)
		}
	}
	left := int64(chain.TokenBudget) - chain.Spent
	if left <= 0 {
		return deliveryOutcome{}, refuse(ctx, q, ho, reasonSpent)
	}

	steerText := handedText(ho.FromAgent, ho.Text)
	if active != uuid.Nil {
		if err := SteerTree(ctx, q, active, steerText, person); err != nil {
			return deliveryOutcome{}, fmt.Errorf("hand over to the run at work: %w", err)
		}
		woke, ok, err := q.WakeParked(ctx, active)
		if err != nil {
			return deliveryOutcome{}, fmt.Errorf("queue run %s again: %w", active, err)
		}
		if ok {
			return deliveryOutcome{resumed: &db.RequeueAnsweredRow{ID: woke.ID, Attempt: woke.Attempt}}, settle(HandoverWoken, &active)
		}
		return deliveryOutcome{}, settle(HandoverSteered, &active)
	}

	id := uuid.New()
	_, err = q.CreateHandoverRun(ctx, db.CreateHandoverRunParams{
		ID: id, SessionID: ho.SessionID, AgentID: ho.ToAgentID, BotID: ho.ToBotID, FromRunID: ho.FromRunID,
		Input: steerText, TokenBudget: left, ChainID: ho.ChainID, Hop: ho.Hop,
	})
	// No row here would be an agent or a conversation gone, which cannot
	// be: deleting either deletes this hand-over (ON DELETE CASCADE), and
	// waits for the row this delivery holds. So it is a failure like any
	// other, tried again and refused after maxHandoverAttempts.
	if err != nil {
		return deliveryOutcome{}, fmt.Errorf("start the run handed over by %s: %w", ho.FromAgent, err)
	}
	return deliveryOutcome{run: id}, settle(HandoverStarted, &id)
}

// holdDeliveryPeople holds the people a delivery writes for, then its
// conversation, and says the handed agent's run at work there, uuid.Nil for
// none, and the person the work is for. Only its run for their access is the
// one at work: what is handed on for a guest never joins an admin's. A run
// that began between the look and the conversation's lock names a person not
// held: each try is made under a savepoint, whose rollback lets go of what it
// took, so no lock is kept out of order while the next try waits.
func holdDeliveryPeople(ctx context.Context, q HandoverQueries, ho db.Handover) (uuid.UUID, *uuid.UUID, error) {
	var person *uuid.UUID
	activeRun := func() (uuid.UUID, error) {
		if ho.FromRunID != nil {
			var err error
			if person, err = q.PersonOfRun(ctx, *ho.FromRunID); err != nil {
				return uuid.Nil, fmt.Errorf("whom run %s is for: %w", *ho.FromRunID, err)
			}
		}
		id, err := q.ActiveAgentRun(ctx, db.ActiveAgentRunParams{SessionID: ho.SessionID, AgentID: &ho.ToAgentID, TeamID: ho.TeamID, Person: person})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return uuid.Nil, nil
		case err != nil:
			return uuid.Nil, fmt.Errorf("find the run agent %s has at work: %w", ho.ToAgentID, err)
		}
		return id, nil
	}
	for range deliveryHoldTries {
		seen, err := activeRun()
		if err != nil {
			return uuid.Nil, nil, err
		}
		runs := []uuid.UUID{}
		if ho.FromRunID != nil {
			runs = append(runs, *ho.FromRunID)
		}
		if seen != uuid.Nil {
			runs = append(runs, seen)
		}
		if err := q.Savepoint(ctx, deliveryHold); err != nil {
			return uuid.Nil, nil, fmt.Errorf("mark before holding hand-over %s's people: %w", ho.ID, err)
		}
		if err := q.HoldRunsUsers(ctx, runs...); err != nil {
			return uuid.Nil, nil, fmt.Errorf("hold the people of hand-over %s: %w", ho.ID, err)
		}
		if _, err := q.LockSession(ctx, ho.SessionID); err != nil {
			return uuid.Nil, nil, fmt.Errorf("hold session %s: %w", ho.SessionID, err)
		}
		active, err := activeRun()
		if err != nil {
			return uuid.Nil, nil, err
		}
		if active == seen {
			if err := q.ReleaseSavepoint(ctx, deliveryHold); err != nil {
				return uuid.Nil, nil, fmt.Errorf("keep hand-over %s's holds: %w", ho.ID, err)
			}
			return active, person, nil
		}
		if err := q.RollbackToSavepoint(ctx, deliveryHold); err != nil {
			return uuid.Nil, nil, fmt.Errorf("let go of hand-over %s's holds: %w", ho.ID, err)
		}
	}
	return uuid.Nil, nil, fmt.Errorf("the run agent %s has at work kept changing while it was held", ho.ToAgentID)
}

// deliveryHold is the savepoint each try at a delivery's holds is made
// under, and deliveryHoldTries how many tries it has: a run of the handed
// agent beginning between the look and the lock takes one more.
const (
	deliveryHold      = "handover_hold"
	deliveryHoldTries = 3
)

// HandoverState is a hand-over's state once delivered, as handovers.state
// writes it (handovers_state_known).
type HandoverState string

const (
	HandoverStarted HandoverState = "started"
	HandoverSteered HandoverState = "steered"
	HandoverWoken   HandoverState = "woken"
	HandoverRefused HandoverState = "refused"
)

// handedText is what the handed agent is given: who handed it over, and the
// post. Its conversation's catch-up comes before it, as for any message.
func handedText(from, text string) string {
	return from + " handed this to you:\n\n" + text
}
