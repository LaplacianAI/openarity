package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// StopRunChain stops the chain run is in: nothing more is handed over in it,
// its pending hand-overs are refused, and every run of it still at work is
// cancelled as a cancel does. by is the person who stopped it, and who the
// name the chat is told; empty is by's own name, if they have one set,
// never their email. It says the chain and the runs it ended.
func (s *Store) StopRunChain(ctx context.Context, run uuid.UUID, by *uuid.UUID, who string) (db.Chain, []uuid.UUID, error) {
	id, err := s.RunChain(ctx, run)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return db.Chain{}, nil, err
	case err != nil:
		return db.Chain{}, nil, fmt.Errorf("read the chain of run %s: %w", run, err)
	case id == nil:
		return db.Chain{}, nil, db.ErrNoChain
	}
	return s.StopChainRuns(ctx, *id, by, who)
}

// StopChainRuns is StopRunChain for a chain by its id: a Stop in the chat,
// whose conversation names its chain at work. A chain with nothing at work
// and nothing left to hand over is idle (db.ErrChainIdle), and is not
// stopped.
//
// The conversation is held first, as a post deciding hand-overs and a
// delivery hold it, so no run is handed over in the chain between the stop
// and the read of what it has at work. A pending hand-over a delivery holds
// is skipped, not waited for: the delivery reads the chain stopped once this
// commits, and refuses it.
func (s *Store) StopChainRuns(ctx context.Context, id uuid.UUID, by *uuid.UUID, who string) (db.Chain, []uuid.UUID, error) {
	var chain db.Chain
	var live []uuid.UUID
	var lineRun uuid.UUID
	err := s.InTx(ctx, func(q *db.Queries) error {
		var err error
		if chain, err = q.GetChain(ctx, id); err != nil {
			return fmt.Errorf("read chain %s: %w", id, err)
		}
		if _, err := q.LockSession(ctx, chain.SessionID); err != nil {
			return fmt.Errorf("hold the conversation of chain %s: %w", id, err)
		}
		if live, err = q.ChainLiveRuns(ctx, id); err != nil {
			return fmt.Errorf("read what chain %s has at work: %w", id, err)
		}
		pending, err := q.ChainPending(ctx, id)
		if err != nil {
			return fmt.Errorf("read what chain %s has to hand over: %w", id, err)
		}
		if len(live) == 0 && pending == 0 {
			return db.ErrChainIdle
		}
		switch chain, err = q.StopChain(ctx, db.StopChainParams{ID: id, By: by}); {
		case errors.Is(err, pgx.ErrNoRows):
			// Stopped already, by someone else a moment ago: its runs are
			// still cancelled below, as this stop asked.
			if chain, err = q.GetChain(ctx, id); err != nil {
				return fmt.Errorf("read chain %s: %w", id, err)
			}
		case err != nil:
			return fmt.Errorf("stop chain %s: %w", id, err)
		}
		if _, err := q.RefuseChainHandovers(ctx, db.RefuseChainHandoversParams{ChainID: id, Reason: "the chain was stopped"}); err != nil {
			return fmt.Errorf("refuse what chain %s still had to hand over: %w", id, err)
		}
		if len(live) > 0 {
			lineRun = live[0]
		} else if lineRun, err = q.ChainLastRun(ctx, id); err != nil {
			return fmt.Errorf("find a run of chain %s to say it stopped as: %w", id, err)
		}
		if who == "" && by != nil {
			if who, err = q.StopperName(ctx, *by); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read who stopped chain %s: %w", id, err)
			}
		}
		return nil
	})
	if err != nil {
		return db.Chain{}, nil, err
	}
	var ended []uuid.UUID
	for _, run := range live {
		switch _, err := s.RequestRunCancel(ctx, run); {
		case errors.Is(err, pgx.ErrNoRows):
			// Finished between the read and its cancel: nothing to end.
		case err != nil:
			return chain, ended, fmt.Errorf("cancel run %s of the stopped chain: %w", run, err)
		default:
			ended = append(ended, run)
		}
	}
	line := StoppedChainLine(who, len(ended))
	if _, err := s.InsertChainLine(ctx, db.InsertChainLineParams{RunID: lineRun, Text: line}); err != nil {
		return chain, ended, fmt.Errorf("tell the chat the chain stopped: %w", err)
	}
	return chain, ended, nil
}

// StoppedChainLine is what the chat is told when a person stops its chain.
func StoppedChainLine(who string, ended int) string {
	if who == "" {
		who = "someone in the team"
	}
	runs := "runs"
	if ended == 1 {
		runs = "run"
	}
	return fmt.Sprintf("Stopped by %s: %d %s in this chain ended, nothing more will be handed over.", who, ended, runs)
}
