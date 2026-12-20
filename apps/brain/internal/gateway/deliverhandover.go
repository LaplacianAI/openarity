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
	ClaimPendingHandover(ctx context.Context, skip []uuid.UUID) (db.Handover, error)
	BumpHandoverAttempts(ctx context.Context, id uuid.UUID) (int32, error)
	SettleHandover(ctx context.Context, arg db.SettleHandoverParams) (int64, error)
	LockSession(ctx context.Context, id uuid.UUID) (uuid.UUID, error)
	GetChainView(ctx context.Context, id uuid.UUID) (db.GetChainViewRow, error)
	ActiveAgentRun(ctx context.Context, arg db.ActiveAgentRunParams) (uuid.UUID, error)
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

// handedOut is what one delivery did, acted on once it commits.
type handedOut struct {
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
	for done < handoversPerDrain {
		var out handedOut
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
		why := fmt.Sprintf("its delivery failed %d times: %v", n, cause)
		_, err = q.SettleHandover(ctx, db.SettleHandoverParams{ID: ho.ID, State: HandoverRefused, Reason: &why})
		return err
	})
	h.logger.WarnContext(ctx, "hand-over not delivered", "handover", ho.ID, "err", cause)
	if err != nil {
		h.logger.WarnContext(ctx, "hand-over's failure not counted", "handover", ho.ID, "err", err)
	}
}

func (h *Handovers) follow(ctx context.Context, out handedOut) {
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
func deliverHandover(ctx context.Context, q HandoverQueries, ho db.Handover) (handedOut, error) {
	// The conversation first, as a post deciding hand-overs and a stop hold
	// it: a stop that committed meanwhile is read below.
	if _, err := q.LockSession(ctx, ho.SessionID); err != nil {
		return handedOut{}, fmt.Errorf("hold session %s: %w", ho.SessionID, err)
	}
	settle := func(state string, run *uuid.UUID, reason string) error {
		var why *string
		if reason != "" {
			why = &reason
		}
		if _, err := q.SettleHandover(ctx, db.SettleHandoverParams{ID: ho.ID, State: state, RunID: run, Reason: why}); err != nil {
			return fmt.Errorf("settle hand-over %s as %s: %w", ho.ID, state, err)
		}
		return nil
	}
	chain, err := q.GetChainView(ctx, ho.ChainID)
	if err != nil {
		return handedOut{}, fmt.Errorf("read chain %s: %w", ho.ChainID, err)
	}
	if chain.StoppedAt != nil {
		return handedOut{}, settle(HandoverRefused, nil, "the chain was stopped")
	}
	left := int64(chain.TokenBudget) - chain.Spent
	if left <= 0 {
		return handedOut{}, settle(HandoverRefused, nil, "the chain's budget is spent")
	}

	steerText := handedText(ho.FromAgent, ho.Text)
	switch active, err := q.ActiveAgentRun(ctx, db.ActiveAgentRunParams{SessionID: ho.SessionID, AgentID: &ho.ToAgentID, TeamID: ho.TeamID}); {
	case err == nil:
		if err := SteerTree(ctx, q, active, steerText); err != nil {
			return handedOut{}, fmt.Errorf("hand over to the run at work: %w", err)
		}
		woke, ok, err := q.WakeParked(ctx, active)
		if err != nil {
			return handedOut{}, fmt.Errorf("queue run %s again: %w", active, err)
		}
		if ok {
			return handedOut{resumed: &db.RequeueAnsweredRow{ID: woke.ID, Attempt: woke.Attempt}}, settle(HandoverWoken, &active, "")
		}
		return handedOut{}, settle(HandoverSteered, &active, "")
	case !errors.Is(err, pgx.ErrNoRows):
		return handedOut{}, fmt.Errorf("find the run agent %s has at work: %w", ho.ToAgentID, err)
	}

	id := uuid.New()
	_, err = q.CreateHandoverRun(ctx, db.CreateHandoverRunParams{
		ID: id, SessionID: ho.SessionID, AgentID: ho.ToAgentID, BotID: ho.ToBotID, FromRunID: ho.FromRunID,
		Input: steerText, TokenBudget: left, ChainID: ho.ChainID, Hop: ho.Hop,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return handedOut{}, settle(HandoverRefused, nil, "the agent or its conversation is gone")
	case err != nil:
		return handedOut{}, fmt.Errorf("start the run handed over by %s: %w", ho.FromAgent, err)
	}
	return handedOut{run: id}, settle(HandoverStarted, &id, "")
}

// A hand-over's states once delivered, as handovers.state writes them.
const (
	HandoverStarted = "started"
	HandoverSteered = "steered"
	HandoverWoken   = "woken"
	HandoverRefused = "refused"
)

// handedText is what the handed agent is given: who handed it over, and the
// post. Its conversation's catch-up comes before it, as for any message.
func handedText(from, text string) string {
	return from + " handed this to you:\n\n" + text
}
