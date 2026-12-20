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

// HandoverQueries are what delivering a hand-over reads and writes, in one
// transaction per hand-over, holding its conversation as a message's
// delivery does.
type HandoverQueries interface {
	ClaimPendingHandovers(ctx context.Context, max int32) ([]db.Handover, error)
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
// says how many it settled. A hand-over that fails stays pending for the
// next drain.
func (h *Handovers) Drain(ctx context.Context) (int, error) {
	done := 0
	for {
		var out handedOut
		var settled bool
		err := h.store.InHandoverTx(ctx, func(q HandoverQueries) error {
			rows, err := q.ClaimPendingHandovers(ctx, 1)
			if err != nil || len(rows) == 0 {
				return err
			}
			settled = true
			out, err = deliverHandover(ctx, q, rows[0])
			return err
		})
		if err != nil {
			return done, err
		}
		if !settled {
			return done, nil
		}
		done++
		h.follow(ctx, out)
		if done >= handoversPerDrain {
			return done, nil
		}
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
	if _, err := q.LockSession(ctx, ho.SessionID); err != nil {
		return handedOut{}, fmt.Errorf("hold session %s: %w", ho.SessionID, err)
	}
	settle := func(state string, run *uuid.UUID, reason string) error {
		var why *string
		if reason != "" {
			why = &reason
		}
		_, err := q.SettleHandover(ctx, db.SettleHandoverParams{ID: ho.ID, State: state, RunID: run, Reason: why})
		return err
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
			return handedOut{}, err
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
		return handedOut{}, fmt.Errorf("the run %s has at work: %w", ho.ToAgentID, err)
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
