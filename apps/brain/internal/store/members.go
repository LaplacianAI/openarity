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

// BindSender is ApproveSender, with the user the sender spoke as settled
// when it was their last binding (settleLostSender): their history carried
// to the new user, then the user deleted, or kept out of the team for what
// they said. readAll is whether the caller may read every conversation in
// the team (session:read_all): a history of someone's own conversations
// and memories moves only for one who may, else ErrPrivateHistory.
func (s *Store) BindSender(ctx context.Context, arg db.ApproveSenderParams, readAll bool) (db.ApproveSenderRow, error) {
	var row db.ApproveSenderRow
	err := s.InTx(ctx, func(q *db.Queries) error {
		var err error
		if row, err = q.ApproveSender(ctx, arg); err != nil {
			return err
		}
		return settleLostSender(ctx, q, row.Linked > 0, arg.ExpectedHolder, arg.UserID, readAll)
	})
	return row, err
}

// BindSenderAsNew is ApproveSenderAsNew, settled as BindSender is. Whoever
// held the sender spoke through it last, so their history goes to the user
// the same sender speaks as now, and no caller's reach is asked.
func (s *Store) BindSenderAsNew(ctx context.Context, arg db.ApproveSenderAsNewParams) (db.ApproveSenderAsNewRow, error) {
	var row db.ApproveSenderAsNewRow
	err := s.InTx(ctx, func(q *db.Queries) error {
		var err error
		if row, err = q.ApproveSenderAsNew(ctx, arg); err != nil {
			return err
		}
		return settleLostSender(ctx, q, row.Linked > 0, arg.ExpectedHolder, row.UserID, true)
	})
	return row, err
}

// UnbindSender is RemoveSender, settled as BindSender is, with nobody to
// carry to.
func (s *Store) UnbindSender(ctx context.Context, arg db.RemoveSenderParams) (bool, error) {
	var removed bool
	err := s.InTx(ctx, func(q *db.Queries) error {
		var err error
		if removed, err = q.RemoveSender(ctx, arg); err != nil {
			return err
		}
		return settleLostSender(ctx, q, removed, arg.ExpectedHolder, uuid.Nil, false)
	})
	return removed, err
}

// ErrPrivateHistory is a move refused because it would hand someone's own
// conversations and memories to a user the caller could not read them for.
var ErrPrivateHistory = errors.New("moving this sender hands their own conversations and memories to that user; " +
	"only someone who may read every conversation in the team (session:read_all), such as an admin, may move it")

// settleLostSender settles the channel user a binding was taken from, if it
// was their last: moved to someone (to), everything they had goes with it
// (carry); removed (to is uuid.Nil), nothing does. Then the user is deleted,
// or, if they said something nobody took, kept out of the team. Only a
// binding that moved, from a holder that is not its new one. Both users are
// locked first, so what is checked holds until the transaction ends.
func settleLostSender(ctx context.Context, q *db.Queries, moved bool, from *uuid.UUID, to uuid.UUID, readAll bool) error {
	if !moved || from == nil || *from == to {
		return nil
	}
	if err := q.LockUsers(ctx, []uuid.UUID{*from, to}); err != nil {
		return fmt.Errorf("locking the users the move settles: %w", err)
	}
	if to != uuid.Nil {
		if err := carry(ctx, q, *from, to, readAll); err != nil {
			return err
		}
	}
	return dropLost(ctx, q, *from)
}

// dropLost deletes a channel user no sender speaks as, unless they said
// something; then they leave their teams instead, with what those teams
// remember about them, as a member removed does.
func dropLost(ctx context.Context, q *db.Queries, user uuid.UUID) error {
	if _, err := q.DeleteLostChannelUser(ctx, user); err != nil {
		return fmt.Errorf("deleting the channel user %s left with no sender: %w", user, err)
	}
	// Deleted, they are in no team to leave, and this finds nothing.
	teams, err := q.DropLostChannelMember(ctx, user)
	if err != nil {
		return fmt.Errorf("taking the kept channel user %s out of their team: %w", user, err)
	}
	for _, team := range teams {
		if _, err := q.ForgetUserMemories(ctx, db.ForgetUserMemoriesParams{TeamID: team, UserID: &user}); err != nil {
			return fmt.Errorf("forgetting what the team remembers about %s: %w", user, err)
		}
	}
	return nil
}

// carry hands everything a channel user had to the user their last sender
// was moved to, so they are one person with one history. A user who logs
// in, or a channel user still speaking through another sender, keeps theirs.
// It is the one place that decides whether a move carries.
func carry(ctx context.Context, q *db.Queries, from, to uuid.UUID, readAll bool) error {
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
	if h.Private && !readAll {
		return ErrPrivateHistory
	}
	clashes, err := q.UserNameClashes(ctx, db.UserNameClashesParams{FromUser: from, ToUser: to})
	if err != nil {
		return fmt.Errorf("checking the names the move would bring: %w", err)
	}
	if len(clashes) > 0 {
		user, err := q.GetUser(ctx, to)
		if err != nil {
			return fmt.Errorf("reading the user the sender moves to: %w", err)
		}
		c := &NameClash{User: "that user"}
		if user.Name != nil && *user.Name != "" {
			c.User = *user.Name
		}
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
// has a schedule or watcher named as one the old user would bring. A user
// has one schedule, and one watcher, by a name, and renaming someone's
// quietly would surprise them.
type NameClash struct {
	// User is the name of the user the sender moves to.
	User string
	// Names are each one, as `schedule "Daily check-in"`.
	Names []string
}

func (e *NameClash) Error() string {
	return e.User + " already has " + strings.Join(e.Names, ", ") +
		"; a user has one schedule or watcher by a name, so rename one of each, then move the sender"
}

// RemoveMember takes a user out of a team with what the team's agents
// remember about them. A channel user, who exists for that team alone,
// loses their senders there and is deleted, unless they said something.
func (s *Store) RemoveMember(ctx context.Context, teamID, userID uuid.UUID) error {
	return s.InTx(ctx, func(q *db.Queries) error {
		if err := q.RemoveTeamMember(ctx, db.RemoveTeamMemberParams{TeamID: teamID, UserID: userID}); err != nil {
			return err
		}
		if _, err := q.ForgetUserMemories(ctx, db.ForgetUserMemoriesParams{TeamID: teamID, UserID: &userID}); err != nil {
			return fmt.Errorf("forgetting what the team remembers about them: %w", err)
		}
		if err := q.UnbindTeamSenders(ctx, db.UnbindTeamSendersParams{TeamID: teamID, UserID: userID}); err != nil {
			return fmt.Errorf("taking their senders: %w", err)
		}
		// Locked only now, so the delete reads a message sent meanwhile. Not
		// first: an edit of their own memory holds their membership, then
		// writes a row naming them, and a lock on them taken before the
		// membership is removed would wait on it as it waits on this.
		if err := q.LockUsers(ctx, []uuid.UUID{userID}); err != nil {
			return fmt.Errorf("locking the user: %w", err)
		}
		if _, err := q.DeleteLostChannelUser(ctx, userID); err != nil {
			return fmt.Errorf("deleting the channel user: %w", err)
		}
		return nil
	})
}
