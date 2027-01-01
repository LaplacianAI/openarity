package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Silent is the whole answer, once trimmed and as written (case counts), of
// a run a schedule or watcher started that has nothing to say: no reply is
// sent, and nobody is told.
const Silent = "[silent]"

// PauseAfter is how many of a schedule's fires in a row may fail before it
// pauses itself: a run that failed, or a fire that could not be tried.
const PauseAfter = 5

// finishFired records how a run a schedule or a watcher started ended, on
// its fire or check, and counts it on the schedule or watcher: a success
// clears its failures, a failure adds one and the fifth pauses it, a
// cancelled run is neither. It says whether the run was silent, so no reply
// is written for it. A run no schedule or watcher started changes nothing,
// and nor does an end already recorded: a finish that comes twice counts
// once.
func finishFired(ctx context.Context, q *db.Queries, run db.Run, finish db.FinishRunParams) (bool, error) {
	if run.ParentRunID != nil {
		return false, nil
	}
	silent := finish.Status == "succeeded" && answerWords(finish.Output) == Silent
	outcome := "failed"
	switch {
	case silent:
		outcome = "silent"
	case finish.Status == "succeeded":
		outcome = "answered"
	case finish.Status == "cancelled":
		outcome = "cancelled"
	}
	schedule, err := q.SetFireOutcome(ctx, db.SetFireOutcomeParams{Outcome: outcome, RunID: &run.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return finishWatched(ctx, q, run, finish, outcome, silent)
	}
	if err != nil {
		return false, fmt.Errorf("record how run %s's fire went: %w", run.ID, err)
	}
	if _, err := q.CountScheduleRun(ctx, db.CountScheduleRunParams{
		ID: schedule, Failed: finish.Status == "failed", Succeeded: finish.Status == "succeeded", PauseAfter: PauseAfter,
	}); err != nil {
		return false, fmt.Errorf("count run %s on its schedule: %w", run.ID, err)
	}
	return silent, nil
}

// finishWatched is finishFired for a run a watcher started: its check takes
// the outcome once, and the watcher counts it.
func finishWatched(ctx context.Context, q *db.Queries, run db.Run, finish db.FinishRunParams, outcome string, silent bool) (bool, error) {
	watcher, err := q.SetCheckOutcome(ctx, db.SetCheckOutcomeParams{Outcome: outcome, RunID: &run.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("record how run %s's check went: %w", run.ID, err)
	}
	if silent || finish.Status == "failed" {
		if _, err := q.WatcherLooksAgain(ctx, watcher); err != nil {
			return false, fmt.Errorf("have run %s's watcher look again: %w", run.ID, err)
		}
	}
	if _, err := q.CountWatcherRun(ctx, db.CountWatcherRunParams{
		ID: watcher, Failed: finish.Status == "failed", Succeeded: finish.Status == "succeeded", PauseAfter: PauseAfter,
	}); err != nil {
		return false, fmt.Errorf("count run %s on its watcher: %w", run.ID, err)
	}
	return silent, nil
}
