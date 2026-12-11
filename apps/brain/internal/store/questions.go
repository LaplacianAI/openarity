package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/holds"
)

// AskQuestion keeps a run's question for its person, its session held first
// as every writer of a run takes it, so a cancel or an answer, which take the
// same lock, either comes before (and nothing is asked, the run no longer
// running) or after (and finds the question). Under the same lock its other
// questions are counted, so two calls at once never both pass most: full is
// a run that has asked most already, and nothing kept. The same call asked
// again is its own question, never refused. pgx.ErrNoRows is nothing asked.
func (s *Store) AskQuestion(ctx context.Context, arg db.InsertQuestionParams, most int64) (asked db.InsertQuestionRow, full bool, err error) {
	err = s.InTx(ctx, func(q *db.Queries) error {
		if _, err := q.LockRunSession(ctx, arg.RunID); err != nil {
			return fmt.Errorf("lock the session of run %s: %w", arg.RunID, err)
		}
		n, err := q.CountRunQuestions(ctx, db.CountRunQuestionsParams{RunID: arg.RunID, CallID: arg.CallID})
		if err != nil {
			return fmt.Errorf("count what run %s asked: %w", arg.RunID, err)
		}
		if n >= most {
			full = true
			return nil
		}
		asked, err = q.InsertQuestion(ctx, arg)
		if errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err != nil {
			return fmt.Errorf("keep the question of run %s: %w", arg.RunID, err)
		}
		return nil
	})
	return asked, full, err
}

// ExpireQuestionOf ends a question nobody answered in time, under its root's
// session as an answer is written, says so on the run that asked, and queues
// the root again when nothing else of its tree waits. False is a question
// answered or ended meanwhile, or not yet due by the database's clock.
func (s *Store) ExpireQuestionOf(ctx context.Context, id, root uuid.UUID) (bool, *db.RequeueAnsweredRow, error) {
	var (
		expired bool
		again   *db.RequeueAnsweredRow
	)
	err := s.InTx(ctx, func(q *db.Queries) error {
		// Queuing the root again writes its run, which a bind carrying the
		// run's user rewrites: the user first (store/members.go).
		if err := holds.UserOf(ctx, q, root); err != nil {
			return fmt.Errorf("hold the user of run %s: %w", root, err)
		}
		if _, err := q.LockRunSession(ctx, root); err != nil {
			return fmt.Errorf("lock the session of run %s: %w", root, err)
		}
		n, err := q.ExpireQuestion(ctx, id)
		if err != nil || n == 0 {
			return err
		}
		expired = true
		if err := q.AppendAnsweredEvent(ctx, id); err != nil {
			return fmt.Errorf("record that question %s went unanswered: %w", id, err)
		}
		row, err := q.RequeueAnswered(ctx, root)
		if err == nil {
			again = &row
			return nil
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("queue run %s again: %w", root, err)
	})
	return expired, again, err
}
