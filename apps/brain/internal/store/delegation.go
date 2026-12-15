package store

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// StartChild starts a delegate under its parent, whose tree is root: the
// parent's own root_run_id, which the caller holds with the parent's row (a
// root of another tree would count that tree's runs instead). The session is
// held first, as every writer of a run takes it, and every run of a tree
// shares that session. Under the same lock the tree's runs are counted, so
// delegates a turn asks for at once never all pass at the limit: full is a
// tree that has started most runs already, and nothing started, as
// AskQuestion says a run has asked enough. pgx.ErrNoRows is a parent, or an
// agent in its team, that is not there.
func (s *Store) StartChild(ctx context.Context, arg db.StartChildRunParams, root uuid.UUID, most int64) (child db.Run, full bool, err error) {
	arg.Background = false
	child, full, _, err = s.startChild(ctx, arg, root, most, 0)
	return child, full, err
}

// StartBackgroundChild starts a delegate in the background as StartChild
// starts one, under the same lock: full as there, and busy, nothing written,
// once mostBackground of root's background delegates are unfinished, so two
// asked for at once never both pass the last place.
func (s *Store) StartBackgroundChild(ctx context.Context, arg db.StartChildRunParams, root uuid.UUID, most, mostBackground int64) (child db.Run, full, busy bool, err error) {
	arg.Background = true
	return s.startChild(ctx, arg, root, most, mostBackground)
}

func (s *Store) startChild(ctx context.Context, arg db.StartChildRunParams, root uuid.UUID, most, mostBackground int64) (child db.Run, full, busy bool, err error) {
	err = s.InTx(ctx, func(q *db.Queries) error {
		if _, err := q.LockRunSession(ctx, arg.ParentID); err != nil {
			return fmt.Errorf("lock the session of run %s: %w", arg.ParentID, err)
		}
		used, err := q.TreeUsage(ctx, root)
		if err != nil {
			return fmt.Errorf("count the runs of tree %s: %w", root, err)
		}
		switch {
		case used.Runs >= most:
			full = true
			return nil
		case arg.Background && used.Background >= mostBackground:
			busy = true
			return nil
		}
		child, err = q.StartChildRun(ctx, arg)
		return err
	})
	return child, full, busy, err
}

// TakeUntoldReports takes the reports of parent's background children that
// have finished and that it has not been told, in the order they finished
// (then by id), each taken once and marked told. The take commits at once, so
// a retry never tells a report twice; a run that takes them and then fails
// before its transcript is saved loses them instead. A caller that must not
// lose them takes through Queries.TakeUntoldReports inside the same InTx as
// its transcript save.
func (s *Store) TakeUntoldReports(ctx context.Context, parent uuid.UUID) ([]db.TakeUntoldReportsRow, error) {
	reports, err := s.Queries.TakeUntoldReports(ctx, parent)
	if err != nil {
		return nil, fmt.Errorf("take the reports of run %s's background delegates: %w", parent, err)
	}
	return reports, nil
}

// ParkForDelegates parks run to wait for its background children, as the
// query says, with its row locked first; WakeForReport locks it too. An
// update skips a row that does not match in its snapshot without waiting for
// its lock, so without them a child finishing during a park could try to wake
// the run, find it still running, and pass; and the park, its snapshot taken
// before the finish, would then leave the run waiting for a report already
// in. Locked, whichever comes second sees what the first did: a park after the
// finish sees the report and refuses, and a wake after the park finds the run
// parked.
func (s *Store) ParkForDelegates(ctx context.Context, arg db.ParkForDelegatesParams) (parked int64, err error) {
	err = s.InTx(ctx, func(q *db.Queries) error {
		if err := q.LockRunRow(ctx, arg.ID); err != nil {
			return fmt.Errorf("lock run %s: %w", arg.ID, err)
		}
		n, err := q.ParkForDelegates(ctx, arg)
		if err != nil {
			return fmt.Errorf("park run %s for its delegates: %w", arg.ID, err)
		}
		parked = n
		return nil
	})
	if err != nil {
		return 0, err
	}
	return parked, nil
}

// WakeForReport queues run again if it is parked for its background
// children, as the query says, with its row locked first: see
// ParkForDelegates. pgx.ErrNoRows is a run not parked for them.
func (s *Store) WakeForReport(ctx context.Context, run uuid.UUID) (woke db.WakeForReportRow, err error) {
	err = s.InTx(ctx, func(q *db.Queries) error {
		if err := q.LockRunRow(ctx, run); err != nil {
			return fmt.Errorf("lock run %s: %w", run, err)
		}
		w, err := q.WakeForReport(ctx, run)
		if err != nil {
			return fmt.Errorf("wake run %s for a report: %w", run, err)
		}
		woke = w
		return nil
	})
	if err != nil {
		return db.WakeForReportRow{}, err
	}
	return woke, nil
}
