package store

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// BindSender is ApproveSender, and then the channel user the sender spoke as
// deleted when it was their last binding: nobody can log in as one, so with
// no sender it is a member that can do nothing.
func (s *Store) BindSender(ctx context.Context, arg db.ApproveSenderParams) (db.ApproveSenderRow, error) {
	var row db.ApproveSenderRow
	err := s.InTx(ctx, func(q *db.Queries) error {
		if err := lockChannelUsers(ctx, q, &arg.UserID, arg.ExpectedHolder); err != nil {
			return err
		}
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
		// The new user is the statement's own; only the one it may leave
		// with no sender is locked.
		if err := lockChannelUsers(ctx, q, arg.ExpectedHolder); err != nil {
			return err
		}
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
		if err := lockChannelUsers(ctx, q, arg.ExpectedHolder); err != nil {
			return err
		}
		var err error
		if removed, err = q.RemoveSender(ctx, arg); err != nil {
			return err
		}
		return tidy(ctx, q, removed, arg.ExpectedHolder, uuid.Nil)
	})
	return removed, err
}

// lockChannelUsers takes LockChannelUser for each user given, in the order
// of their ids, so two binds moving senders each way between two users
// cannot hold one each.
func lockChannelUsers(ctx context.Context, q *db.Queries, users ...*uuid.UUID) error {
	var ids []uuid.UUID
	for _, u := range users {
		if u != nil && !slices.Contains(ids, *u) {
			ids = append(ids, *u)
		}
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	for _, id := range ids {
		if err := q.LockChannelUser(ctx, id); err != nil {
			return fmt.Errorf("holding the channel user %s: %w", id, err)
		}
	}
	return nil
}

// tidy deletes the channel user a binding was taken from, if it was their
// last. Only a binding that moved, from a holder that is not its new one.
// The caller holds the user's LockChannelUser, so no sender is bound to them
// between the check and the delete.
func tidy(ctx context.Context, q *db.Queries, moved bool, from *uuid.UUID, to uuid.UUID) error {
	if !moved || from == nil || *from == to {
		return nil
	}
	lost, err := q.IsLostChannelUser(ctx, *from)
	if err != nil {
		return fmt.Errorf("reading whether the channel user %s has a sender left: %w", *from, err)
	}
	if !lost {
		return nil
	}
	// What the user's delete would cascade to, first, in memory's order:
	// the memberships, the requests, the memories, then the user.
	if err := q.ForgetChannelUserMemberships(ctx, *from); err != nil {
		return fmt.Errorf("removing the channel user %s from their teams: %w", *from, err)
	}
	if err := q.ForgetChannelUserMemoryRequests(ctx, *from); err != nil {
		return fmt.Errorf("forgetting what the channel user %s asked to remember: %w", *from, err)
	}
	if err := q.ForgetChannelUserMemories(ctx, *from); err != nil {
		return fmt.Errorf("forgetting the channel user %s's memories: %w", *from, err)
	}
	if _, err := q.DeleteLostChannelUser(ctx, *from); err != nil {
		return fmt.Errorf("deleting the channel user %s left with no sender: %w", *from, err)
	}
	return nil
}

// RemoveMember takes a user out of a team with what the team's agents
// remember about them, and deletes them when they are a channel user, who
// exists for that team alone.
func (s *Store) RemoveMember(ctx context.Context, teamID, userID uuid.UUID) error {
	return s.InTx(ctx, func(q *db.Queries) error {
		// Before the membership, as a bind takes it before tidying: a bind
		// moving this user's last sender would otherwise hold the sender's row
		// the user's delete cascades to, while waiting on the membership.
		if err := q.LockChannelUser(ctx, userID); err != nil {
			return fmt.Errorf("holding the channel user %s: %w", userID, err)
		}
		if err := q.RemoveTeamMember(ctx, db.RemoveTeamMemberParams{TeamID: teamID, UserID: userID}); err != nil {
			return err
		}
		// The membership, then the requests, then the memories: the order a
		// request being finished holds them in.
		if err := q.ForgetUserMemoryRequests(ctx, db.ForgetUserMemoryRequestsParams{TeamID: teamID, UserID: &userID}); err != nil {
			return fmt.Errorf("forgetting what they asked the team to remember: %w", err)
		}
		if _, err := q.ForgetUserMemories(ctx, db.ForgetUserMemoriesParams{TeamID: teamID, UserID: &userID}); err != nil {
			return fmt.Errorf("forgetting what the team remembers about them: %w", err)
		}
		return q.DeleteChannelUser(ctx, userID)
	})
}
