package store

import (
	"context"
	"fmt"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// StartChild starts a delegate under its parent, its session held first as
// every writer of a run takes it, and every run of a tree shares that
// session. Under the same lock the tree's runs are counted, so delegates a
// turn asks for at once never all pass at the limit: full is a tree that has
// started most runs already, and nothing started. pgx.ErrNoRows is a parent,
// or an agent in its team, that is not there.
func (s *Store) StartChild(ctx context.Context, arg db.StartChildRunParams, most int64) (child db.Run, full bool, err error) {
	err = s.InTx(ctx, func(q *db.Queries) error {
		if _, err := q.LockRunSession(ctx, arg.ParentID); err != nil {
			return fmt.Errorf("lock the session of run %s: %w", arg.ParentID, err)
		}
		parent, err := q.GetRun(ctx, arg.ParentID)
		if err != nil {
			return fmt.Errorf("read run %s: %w", arg.ParentID, err)
		}
		used, err := q.TreeUsage(ctx, parent.RootRunID)
		if err != nil {
			return fmt.Errorf("count the runs of tree %s: %w", parent.RootRunID, err)
		}
		if used.Runs >= most {
			full = true
			return nil
		}
		child, err = q.StartChildRun(ctx, arg)
		return err
	})
	return child, full, err
}
