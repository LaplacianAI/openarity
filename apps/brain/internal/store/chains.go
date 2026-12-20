package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// StopRunChain stops the chain run is in: nothing more is handed over in it,
// its pending hand-overs are called off, and every run of it still at work
// is asked to stop as a cancel asks. by is the person who stopped it; who
// is the name the chat is told, by's own when empty (if they have one set,
// never their email). It says the chain, the runs it asked to stop and the
// hand-overs it called off. A run it could not ask leaves the stop part-way
// (db.ErrStopPartWay), which a stop sent again finishes; a chat line that
// could not be written is db.ErrStopUntold.
func (s *Store) StopRunChain(ctx context.Context, run uuid.UUID, by *uuid.UUID, who string) (db.ChainStop, error) {
	id, err := s.RunChain(ctx, run)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return db.ChainStop{}, err
	case err != nil:
		return db.ChainStop{}, fmt.Errorf("read the chain of run %s: %w", run, err)
	case id == nil:
		return db.ChainStop{}, db.ErrNoChain
	}
	return s.StopChainRuns(ctx, *id, by, who)
}

// StopChainRuns is StopRunChain for a chain by its id: a Stop in the chat,
// whose conversation names its chain at work. A chain with nothing left to
// stop is idle (db.ErrChainIdle), and is not stopped: no run at work but
// those a stop of it already asked, and nothing left to hand over.
//
// The stopper and then the conversation are held first, as a post deciding
// hand-overs and a delivery hold a run's people and then its conversation,
// so no run is handed over in the chain between the stop and the read of
// what it has at work. Its runs are asked to stop after, each as a cancel
// asks, holding its own person (RequestRunCancel). A pending hand-over a
// delivery holds is skipped, not waited for: the delivery reads the chain
// stopped once this commits, and refuses it.
func (s *Store) StopChainRuns(ctx context.Context, id uuid.UUID, by *uuid.UUID, who string) (db.ChainStop, error) {
	var chain db.Chain
	var live []uuid.UUID
	var lineRun uuid.UUID
	var refused int64
	err := s.InTx(ctx, func(q *db.Queries) error {
		var err error
		if chain, err = q.GetChain(ctx, id); err != nil {
			return fmt.Errorf("read chain %s: %w", id, err)
		}
		// The stopper first, then the conversation (members.go): the stop
		// names them (stopped_by), and a bind of a chat's sender locks them,
		// then rewrites their conversation. One deleted meanwhile is no one.
		if by != nil {
			switch _, err := q.KeyShareUser(ctx, *by); {
			case errors.Is(err, pgx.ErrNoRows):
				by = nil
			case err != nil:
				return fmt.Errorf("hold who stops chain %s: %w", id, err)
			}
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
			// still asked below, as this stop asked.
			if chain, err = q.GetChain(ctx, id); err != nil {
				return fmt.Errorf("read chain %s: %w", id, err)
			}
		case err != nil:
			return fmt.Errorf("stop chain %s: %w", id, err)
		}
		if refused, err = q.RefuseChainHandovers(ctx, db.RefuseChainHandoversParams{ChainID: id, Reason: "the chain was stopped"}); err != nil {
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
		// Whoever set it, a name goes to the chat as text: never a line
		// break, a control character or a mention of everyone.
		who = db.Shown(who)
		return nil
	})
	if err != nil {
		return db.ChainStop{}, err
	}
	asked, failed := s.askRuns(ctx, live)
	stop := db.ChainStop{Chain: chain, Asked: asked, Refused: refused}
	line := StoppedChainLine(who, len(asked), len(failed), refused)
	if _, err := s.InsertChainLine(ctx, db.InsertChainLineParams{RunID: lineRun, Text: line}); err != nil {
		failed = append(failed, fmt.Errorf("tell the chat the chain stopped: %w: %w", db.ErrStopUntold, err))
	}
	return stop, errors.Join(failed...)
}

// askRuns asks each of a stopped chain's runs to stop, whatever became of
// the one before: one that cannot be asked leaves the rest asked, and its
// failure says the stop is part-way (db.ErrStopPartWay). A stop sent again
// finds the chain still at work (ActiveSessionChain) and asks what this one
// could not.
func (s *Store) askRuns(ctx context.Context, live []uuid.UUID) (asked []uuid.UUID, failed []error) {
	for _, run := range live {
		switch _, err := s.RequestRunCancel(ctx, run); {
		case errors.Is(err, pgx.ErrNoRows):
			// Finished between the read and its cancel: nothing to ask.
		case err != nil:
			failed = append(failed, fmt.Errorf("ask run %s of the stopped chain to stop: %w: %w", run, db.ErrStopPartWay, err))
		default:
			asked = append(asked, run)
		}
	}
	return asked, failed
}

// StoppedChainLine is what the chat is told when a person stops its chain:
// who, how many runs were asked to stop (a running one stops at its next
// heartbeat, so "asked", not "ended"), how many could not be asked (still
// at work, so never "nothing was left"), and how many hand-overs on their
// way were called off.
func StoppedChainLine(who string, asked, couldNot int, refused int64) string {
	if who == "" {
		who = "someone in the team"
	}
	var done []string
	if asked > 0 {
		done = append(done, fmt.Sprintf("%s in this chain %s asked to stop", counted(int64(asked), "run", "runs"), wasWere(int64(asked))))
	}
	if couldNot > 0 {
		where := " in this chain"
		if asked > 0 {
			where = "" // said once, by the runs asked
		}
		done = append(done, fmt.Sprintf("%s%s could not be asked to stop (say stop again to retry)", counted(int64(couldNot), "run", "runs"), where))
	}
	if refused > 0 {
		done = append(done, fmt.Sprintf("%s on %s way %s called off", counted(refused, "hand-over", "hand-overs"), itsTheir(refused), wasWere(refused)))
	}
	if len(done) == 0 {
		done = append(done, "nothing was left at work")
	}
	return fmt.Sprintf("Stopped by %s: %s; nothing more will be handed over.", who, strings.Join(done, ", and "))
}

func counted(n int64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func wasWere(n int64) string {
	if n == 1 {
		return "was"
	}
	return "were"
}

func itsTheir(n int64) string {
	if n == 1 {
		return "its"
	}
	return "their"
}
