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

// BindSender is ApproveSender, and then the channel user the sender spoke as
// deleted when it was their last binding: nobody can log in as one, so with
// no sender it is a member that can do nothing.
func (s *Store) BindSender(ctx context.Context, arg db.ApproveSenderParams) (db.ApproveSenderRow, error) {
	var row db.ApproveSenderRow
	err := s.InTx(ctx, func(q *db.Queries) error {
		var err error
		if row, err = q.ApproveSender(ctx, arg); err != nil {
			return err
		}
		return tidy(ctx, q, row.Linked > 0, arg.ExpectedHolder, arg.UserID)
	})
	return row, err
}

// BindSenderAsNew is ApproveSenderAsNew, tidied as BindSender is.
func (s *Store) BindSenderAsNew(ctx context.Context, arg db.ApproveSenderAsNewParams) (db.ApproveSenderAsNewRow, error) {
	var row db.ApproveSenderAsNewRow
	err := s.InTx(ctx, func(q *db.Queries) error {
		var err error
		if row, err = q.ApproveSenderAsNew(ctx, arg); err != nil {
			return err
		}
		return tidy(ctx, q, row.Linked > 0, arg.ExpectedHolder, row.UserID)
	})
	return row, err
}

// UnbindSender is RemoveSender, tidied as BindSender is.
func (s *Store) UnbindSender(ctx context.Context, arg db.RemoveSenderParams) (bool, error) {
	var removed bool
	err := s.InTx(ctx, func(q *db.Queries) error {
		var err error
		if removed, err = q.RemoveSender(ctx, arg); err != nil {
			return err
		}
		return tidy(ctx, q, removed, arg.ExpectedHolder, uuid.Nil)
	})
	return removed, err
}

// tidy settles the channel user a binding was taken from, if it was their
// last: moved to someone, everything they had goes with it (carry); then the
// user is deleted, unless they said something and nobody took it. Only a
// binding that moved, from a holder that is not its new one.
func tidy(ctx context.Context, q *db.Queries, moved bool, from *uuid.UUID, to uuid.UUID) error {
	if !moved || from == nil || *from == to {
		return nil
	}
	if to != uuid.Nil {
		if err := carry(ctx, q, *from, to); err != nil {
			return err
		}
	}
	if _, err := q.DeleteLostChannelUser(ctx, *from); err != nil {
		return fmt.Errorf("deleting the channel user %s left with no sender: %w", *from, err)
	}
	return nil
}

// carry hands everything a channel user had to the user their last sender
// was moved to, so they are one person with one history. A user who logs
// in, or a channel user still speaking through another sender, keeps theirs.
func carry(ctx context.Context, q *db.Queries, from, to uuid.UUID) error {
	h, err := q.UserHistory(ctx, from)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading what the channel user %s has: %w", from, err)
	}
	if !h.ChannelUser || h.Senders > 0 {
		return nil
	}
	clashes, err := q.UserNameClashes(ctx, db.UserNameClashesParams{FromUser: from, ToUser: to})
	if err != nil {
		return fmt.Errorf("checking the names the move would bring: %w", err)
	}
	if len(clashes) > 0 {
		c := &NameClash{}
		for _, row := range clashes {
			c.Names = append(c.Names, fmt.Sprintf("%s %q", row.Kind, row.Name))
		}
		return c
	}
	if err := q.CarryUser(ctx, db.CarryUserParams{FromUser: from, ToUser: to}); err != nil {
		return fmt.Errorf("handing the channel user %s's history on: %w", from, err)
	}
	return nil
}

// NameClash is a move refused because the user a sender moves to already
// has a schedule or watcher named as one the old user would bring: names are
// one a maker, and renaming someone's quietly would surprise them.
type NameClash struct {
	// Names are each one, as `schedule "Daily check-in"`.
	Names []string
}

func (e *NameClash) Error() string {
	return "they already have " + strings.Join(e.Names, ", ") + "; rename one of each, then move the sender"
}

// RemoveMember takes a user out of a team with what the team's agents
// remember about them, and deletes them when they are a channel user, who
// exists for that team alone, unless they said something.
func (s *Store) RemoveMember(ctx context.Context, teamID, userID uuid.UUID) error {
	return s.InTx(ctx, func(q *db.Queries) error {
		if err := q.RemoveTeamMember(ctx, db.RemoveTeamMemberParams{TeamID: teamID, UserID: userID}); err != nil {
			return err
		}
		if _, err := q.ForgetUserMemories(ctx, db.ForgetUserMemoriesParams{TeamID: teamID, UserID: &userID}); err != nil {
			return fmt.Errorf("forgetting what the team remembers about them: %w", err)
		}
		h, err := q.UserHistory(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading what they have: %w", err)
		}
		if !h.ChannelUser {
			return nil
		}
		// A channel user who said something is kept, so it stays said; out
		// of the team, they speak for nobody there.
		if err := q.UnbindTeamSenders(ctx, db.UnbindTeamSendersParams{TeamID: teamID, UserID: userID}); err != nil {
			return fmt.Errorf("taking their senders: %w", err)
		}
		return q.DeleteChannelUser(ctx, userID)
	})
}
