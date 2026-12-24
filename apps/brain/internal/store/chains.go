package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// StopRunChain stops the chain run is in: nothing more is handed over in it,
// its pending hand-overs are called off, and every run of it still at work
// is asked to stop as a cancel asks. by is the person who stopped it; who
// is the name the chat is told, by's own where it is empty or no name (if they
// have one, never their email). It says the chain, the runs it asked to stop and the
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
//
// The transaction runs under the caller's context: a caller gone before it
// commits leaves the chain as it was, and one gone during the commit cannot
// tell whether it stopped, which a stop sent again settles.
func (s *Store) StopChainRuns(ctx context.Context, id uuid.UUID, by *uuid.UUID, who string) (db.ChainStop, error) {
	st, err := s.stopInTx(ctx, id, by, who)
	if err != nil {
		return db.ChainStop{}, err
	}
	// The stop is committed: what follows is done for it whatever becomes
	// of the caller, so a client gone mid-stop leaves no run unasked; but
	// within stopTimeout, so a database that hangs holds nothing for
	// good. The asks and the line share it: asks that fail or hang leave the
	// stop part-way, and its line may be untold too, which a stop sent again
	// writes; asks that succeed but use it up leave the line untold alone,
	// which a stop sent again cannot write (nothing is left to stop).
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.stopTimeout())
	defer cancel()
	asked, failed := s.askRuns(ctx, st.live)
	stop := db.ChainStop{Chain: st.chain, Asked: asked, Refused: st.refused}
	line := StoppedChainLine(st.who, len(asked), len(failed), st.refused)
	if _, err := s.InsertChainLine(ctx, db.InsertChainLineParams{RunID: st.lineRun, Text: line}); err != nil {
		failed = append(failed, fmt.Errorf("chain line: %w: %w", db.ErrStopUntold, err))
	}
	return stop, errors.Join(failed...)
}

// defaultStopFinishWithin bounds what a committed stop does after: asking
// its runs and telling the chat (WithStopFinishWithin).
const defaultStopFinishWithin = 30 * time.Second

// stopTimeout is how long a committed stop has to finish: the store's
// stopFinishWithin, or the default when it is zero or less (an option given
// 0, or a Store built bare).
func (s *Store) stopTimeout() time.Duration {
	if s.stopFinishWithin <= 0 {
		return defaultStopFinishWithin
	}
	return s.stopFinishWithin
}

// committedStop is a chain's stop as its transaction committed it: what it
// has at work to ask, what it called off, the run its line goes as, and the
// stopper's name as the chat is told it.
type committedStop struct {
	chain   db.Chain
	live    []uuid.UUID
	lineRun uuid.UUID
	refused int64
	who     string
}

// stopInTx is StopChainRuns' transaction: the stopper, then the
// conversation, held; the chain read idle or stopped, and what it still had
// to hand over called off.
func (s *Store) stopInTx(ctx context.Context, id uuid.UUID, by *uuid.UUID, who string) (committedStop, error) {
	var st committedStop
	err := s.InTx(ctx, func(q *db.Queries) error {
		var err error
		if st.chain, err = q.GetChain(ctx, id); err != nil {
			return fmt.Errorf("read chain %s: %w", id, err)
		}
		if by, err = holdStopper(ctx, q, id, by); err != nil {
			return err
		}
		if _, err := q.LockSession(ctx, st.chain.SessionID); err != nil {
			return fmt.Errorf("hold the conversation of chain %s: %w", id, err)
		}
		if st.live, err = q.ChainLiveRuns(ctx, id); err != nil {
			return fmt.Errorf("read what chain %s has at work: %w", id, err)
		}
		pending, err := q.ChainPending(ctx, id)
		if err != nil {
			return fmt.Errorf("read what chain %s has to hand over: %w", id, err)
		}
		if len(st.live) == 0 && pending == 0 {
			return db.ErrChainIdle
		}
		switch st.chain, err = q.StopChain(ctx, db.StopChainParams{ID: id, By: by}); {
		case errors.Is(err, pgx.ErrNoRows):
			// Stopped already, by someone else a moment ago: its runs are
			// still asked after, as this stop asked.
			if st.chain, err = q.GetChain(ctx, id); err != nil {
				return fmt.Errorf("read chain %s: %w", id, err)
			}
		case err != nil:
			return fmt.Errorf("stop chain %s: %w", id, err)
		}
		if st.refused, err = q.RefuseChainHandovers(ctx, db.RefuseChainHandoversParams{ChainID: id, Reason: db.ReasonChainStopped}); err != nil {
			return fmt.Errorf("refuse what chain %s still had to hand over: %w", id, err)
		}
		// ChainLiveRuns is newest first, so the line goes as the run the
		// chain is at; with none at work, as its newest run.
		if len(st.live) > 0 {
			st.lineRun = st.live[0]
		} else if st.lineRun, err = q.ChainLastRun(ctx, id); err != nil {
			return fmt.Errorf("find a run of chain %s to say it stopped as: %w", id, err)
		}
		st.who, err = stopperName(ctx, q, id, by, who)
		return err
	})
	return st, err
}

// holdStopper holds the stopper before the conversation (members.go): the
// stop names them (stopped_by), and a bind of a chat's sender locks them,
// then rewrites their conversation. One deleted meanwhile is no one (nil).
func holdStopper(ctx context.Context, q *db.Queries, chain uuid.UUID, by *uuid.UUID) (*uuid.UUID, error) {
	if by == nil {
		return nil, nil
	}
	switch _, err := q.KeyShareUser(ctx, *by); {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("hold who stops chain %s: %w", chain, err)
	}
	return by, nil
}

// stopperName is who the chat is told stopped the chain: who, else the name of
// by's account, each only where it is a name (StopperName), so never an email
// or a number; as text whoever set it, never a line break, a control character
// or a mention of everyone. Empty: nobody it can name.
func stopperName(ctx context.Context, q *db.Queries, chain uuid.UUID, by *uuid.UUID, who string) (string, error) {
	if by == nil {
		// No account to tell its id from a name by.
		return "", nil
	}
	name, err := q.StopperName(ctx, db.StopperNameParams{ID: *by, Given: who})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("read who stopped chain %s: %w", chain, err)
	}
	return names.Shown(name), nil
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
