package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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

// UntellReports gives back reports a run took and could not pass on, so its
// next take reads them again: a report taken is told, and one never read
// would otherwise be lost.
func (s *Store) UntellReports(ctx context.Context, parent uuid.UUID, ids []uuid.UUID) error {
	if err := s.Queries.UntellReports(ctx, db.UntellReportsParams{ParentID: parent, Ids: ids}); err != nil {
		return fmt.Errorf("give back %d report(s): %w", len(ids), err)
	}
	return nil
}

// WakeParked queues run again if it is parked for its background delegates,
// with its row locked (Queries.WakeParked). ok is false for a run not parked
// for them.
func (s *Store) WakeParked(ctx context.Context, run uuid.UUID) (woke db.WakeForReportRow, ok bool, err error) {
	err = s.InTx(ctx, func(q *db.Queries) error {
		woke, ok, err = q.WakeParked(ctx, run)
		return err
	})
	if err != nil {
		return db.WakeForReportRow{}, false, err
	}
	return woke, ok, nil
}

// CancelPendingApproval takes back team's request id if nobody has answered
// it, and says so where it was asked: its approval_decided event closes the
// prompt in the conversation and the request in a trace, as any request's
// end does. The session is held first, as every writer of a run's events
// takes it. 0 is a request answered first, or not there: nothing changes.
func (s *Store) CancelPendingApproval(ctx context.Context, id, team uuid.UUID) (n int64, err error) {
	err = s.InTx(ctx, func(q *db.Queries) error {
		a, err := q.GetApproval(ctx, db.GetApprovalParams{ID: id, TeamID: team})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read request %s: %w", id, err)
		}
		if _, err := q.LockRunSession(ctx, a.RunID); err != nil {
			return fmt.Errorf("lock the session of run %s: %w", a.RunID, err)
		}
		if n, err = q.CancelPendingApproval(ctx, db.CancelPendingApprovalParams{ID: id, TeamID: team}); err != nil || n == 0 {
			return err
		}
		if err := q.AppendDecidedEvents(ctx, []uuid.UUID{id}); err != nil {
			return fmt.Errorf("record the end of request %s: %w", id, err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
