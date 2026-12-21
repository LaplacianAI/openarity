// Package holds takes the user a run names before the rows that name them,
// in the order of store/members.go. It is the one lock primitive the store,
// the runtime and memory requests share, so it sits in a leaf package of its
// own that imports only db: a sender's bind locks a user, then rewrites the
// conversations and runs that name them, so a path that takes a conversation
// and then writes its run waits for the user first, holding nothing the bind
// wants.
//
// A hold reads the run again once the user is held and trusts what it sees:
// that is READ COMMITTED, the brain's isolation, where each statement sees
// what committed before it began. Each try is made under a savepoint, so a
// try that held the wrong user lets go of it before the next: no user is
// kept out of id order while another is waited for.
package holds

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// savepoint is the mark each try is made under.
const savepoint = "holds_try"

// Tries is how many times a run's user is held: the first try, then once
// more for each bind that moved the run while it waited, so it follows two
// moves. More is someone moving one sender back and forth.
const Tries = 3

// ErrRunGone is a run deleted while its user was waited for.
var ErrRunGone = errors.New("run gone")

// RunUser takes a key share on the user a run names and returns the run as
// it is once that is held. A bind that moved the run to another user before
// the hold leaves it naming someone else, or its old user deleted: the run is
// read again and its new user held. While the share is held, no bind can move
// the run away from its user, since a bind locks a user before it carries.
func RunUser(ctx context.Context, q *db.Queries, run db.Run) (db.Run, error) {
	for range Tries {
		if run.UserID == nil {
			return run, nil
		}
		if err := q.Savepoint(ctx, savepoint); err != nil {
			return run, fmt.Errorf("mark before holding the user of run %s: %w", run.ID, err)
		}
		held := *run.UserID
		_, err := q.KeyShareUser(ctx, held)
		gone := errors.Is(err, pgx.ErrNoRows)
		if err != nil && !gone {
			return run, fmt.Errorf("hold user %s of run %s: %w", held, run.ID, err)
		}
		run, err = q.GetRun(ctx, run.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return run, ErrRunGone
		}
		if err != nil {
			return run, fmt.Errorf("read run %s: %w", run.ID, err)
		}
		if !gone && run.UserID != nil && *run.UserID == held {
			return run, release(ctx, q)
		}
		if err := undo(ctx, q); err != nil {
			return run, err
		}
	}
	return run, fmt.Errorf("run %s kept moving to another user while it was held", run.ID)
}

// release keeps what a try held; undo lets go of it.
func release(ctx context.Context, q *db.Queries) error {
	if err := q.ReleaseSavepoint(ctx, savepoint); err != nil {
		return fmt.Errorf("keep the held user: %w", err)
	}
	return nil
}

func undo(ctx context.Context, q *db.Queries) error {
	if err := q.RollbackToSavepoint(ctx, savepoint); err != nil {
		return fmt.Errorf("let go of a user held for nothing: %w", err)
	}
	return nil
}

// UserOf is RunUser by the run's id, for a caller about to take the run's
// conversation and write the run: a park, a cancel, a steer taken, a
// question expired, a wait ended, a parent's delegates reaped. A run gone
// is pgx.ErrNoRows, as the conversation's lock would have said. A child is
// held too: a bind rewrites every run naming its user. A finish keeps its
// own call to RunUser, as it goes on with the run as it is once held.
func UserOf(ctx context.Context, q *db.Queries, runID uuid.UUID) error {
	run, err := q.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	_, err = RunUser(ctx, q, run)
	if errors.Is(err, ErrRunGone) {
		return pgx.ErrNoRows
	}
	return err
}

// ErrUserGone is the other user given to RunUserAnd, deleted.
var ErrUserGone = errors.New("user gone")

// RunUserAnd is UserOf for a path that also names another user, as an answer
// names whoever gave it: both are held, in the order of their ids, as a bind
// locks the two users it moves between, so neither waits on the other's
// bind. The other user deleted is ErrUserGone; a run its bind moved meanwhile
// is held again for its new user. uuid.Nil is no other user.
func RunUserAnd(ctx context.Context, q *db.Queries, runID, other uuid.UUID) error {
	for range Tries {
		run, err := q.GetRun(ctx, runID)
		if err != nil {
			return err
		}
		var ids []uuid.UUID
		if other != uuid.Nil {
			ids = append(ids, other)
		}
		if run.UserID != nil && *run.UserID != other {
			ids = append(ids, *run.UserID)
		}
		slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		if err := q.Savepoint(ctx, savepoint); err != nil {
			return fmt.Errorf("mark before holding the people of run %s: %w", runID, err)
		}
		moved := false
		for _, id := range ids {
			_, err := q.KeyShareUser(ctx, id)
			switch {
			case errors.Is(err, pgx.ErrNoRows) && id == other:
				return ErrUserGone
			case errors.Is(err, pgx.ErrNoRows):
				moved = true
			case err != nil:
				return fmt.Errorf("hold user %s: %w", id, err)
			}
		}
		again, err := q.GetRun(ctx, runID)
		if err != nil {
			return err
		}
		if !moved && userIs(again.UserID, run.UserID) {
			return release(ctx, q)
		}
		if err := undo(ctx, q); err != nil {
			return err
		}
	}
	return fmt.Errorf("run %s kept moving to another user while it was held", runID)
}

func userIs(a, b *uuid.UUID) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// RunsUsers is UserOf for a path that writes several runs, or a row that
// names several runs' people, under one conversation: a hand-over's
// delivery names the tagging run's person and writes the handed agent's run
// at work, whose person may be another in a group chat. Each user is held
// in the order of their ids, as a bind locks the users it moves between; a
// run its bind moved meanwhile is held again for its new user. A run gone is
// left out: nothing will write it.
func RunsUsers(ctx context.Context, q *db.Queries, runIDs ...uuid.UUID) error {
	for range Tries {
		users, err := usersOf(ctx, q, runIDs)
		if err != nil {
			return err
		}
		if err := q.Savepoint(ctx, savepoint); err != nil {
			return fmt.Errorf("mark before holding the people of %d runs: %w", len(runIDs), err)
		}
		moved := false
		for _, id := range users {
			switch _, err := q.KeyShareUser(ctx, id); {
			case errors.Is(err, pgx.ErrNoRows):
				moved = true
			case err != nil:
				return fmt.Errorf("hold user %s: %w", id, err)
			}
		}
		again, err := usersOf(ctx, q, runIDs)
		if err != nil {
			return err
		}
		if !moved && slices.Equal(users, again) {
			return release(ctx, q)
		}
		if err := undo(ctx, q); err != nil {
			return err
		}
	}
	return fmt.Errorf("the runs kept moving to other people while they were held")
}

// usersOf is the people the runs name, once each, in id order.
func usersOf(ctx context.Context, q *db.Queries, runIDs []uuid.UUID) ([]uuid.UUID, error) {
	var users []uuid.UUID
	for _, id := range runIDs {
		run, err := q.GetRun(ctx, id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			continue
		case err != nil:
			return nil, fmt.Errorf("read run %s: %w", id, err)
		}
		if run.UserID != nil && !slices.Contains(users, *run.UserID) {
			users = append(users, *run.UserID)
		}
	}
	slices.SortFunc(users, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return users, nil
}
