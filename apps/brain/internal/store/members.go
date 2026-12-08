package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Ask is a question about the caller the store asks in the transaction,
// only when its answer decides something: whether they may read every
// conversation in the team.
type Ask func(ctx context.Context) (bool, error)

// MayGrant is whether the caller may let someone speak with role.
type MayGrant func(ctx context.Context, role string) (bool, error)

// BindSender is ApproveSender. When it moved the last binding of a channel
// user, their history goes to the new user, and they are deleted, or kept
// out of the team for what they said (carryAndDrop). Their own
// conversations and memories move only when mayReadAll says yes, else
// ErrPrivateHistory. Both users are locked before the binding is written.
func (s *Store) BindSender(ctx context.Context, arg db.ApproveSenderParams, mayReadAll Ask) (db.ApproveSenderRow, error) {
	var row db.ApproveSenderRow
	err := s.InTx(ctx, func(q *db.Queries) error {
		if err := lockUsers(ctx, q, arg.ExpectedHolder, arg.UserID); err != nil {
			return err
		}
		var err error
		if row, err = q.ApproveSender(ctx, arg); err != nil {
			return err
		}
		if from, ok := lost(row.Linked > 0, arg.ExpectedHolder, arg.UserID); ok {
			return carryAndDrop(ctx, q, from, arg.UserID, mayReadAll)
		}
		return nil
	})
	return row, err
}

// BindSenderAsNew is ApproveSenderAsNew, settled as BindSender is. The
// sender's own channel user, found again while still in the team, keeps
// their role, so mayGrant must say yes to it, else ErrRoleNotCovered; it is
// read and locked in the transaction, so it is the role kept. The holder
// spoke through this sender last, so their history goes to whoever speaks
// through it now, and no caller's reach is asked.
func (s *Store) BindSenderAsNew(ctx context.Context, arg db.ApproveSenderAsNewParams, mayGrant MayGrant) (db.ApproveSenderAsNewRow, error) {
	var row db.ApproveSenderAsNewRow
	err := s.InTx(ctx, func(q *db.Queries) error {
		if arg.ExpectedHolder != nil {
			if err := q.LockUsersAndChannelUser(ctx, db.LockUsersAndChannelUserParams{
				Ids: []uuid.UUID{*arg.ExpectedHolder}, Subject: arg.ChannelID.String() + ":" + arg.SenderRef,
			}); err != nil {
				return fmt.Errorf("locking the users the approval settles: %w", err)
			}
		}
		kept, err := q.FindChannelUserRole(ctx, db.FindChannelUserRoleParams{ChannelID: arg.ChannelID, SenderRef: arg.SenderRef})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return fmt.Errorf("reading the sender's own user's role: %w", err)
		case kept != arg.Role:
			ok, err := mayGrant(ctx, kept)
			if err != nil {
				return err
			}
			if !ok {
				return ErrRoleNotCovered
			}
		}
		if row, err = q.ApproveSenderAsNew(ctx, arg); err != nil {
			return err
		}
		if from, ok := lost(row.Linked > 0, arg.ExpectedHolder, row.UserID); ok {
			return carryAndDrop(ctx, q, from, row.UserID, sameSender)
		}
		return nil
	})
	return row, err
}

// sameSender lets a history move to whoever speaks through the sender that
// its user spoke through last.
func sameSender(context.Context) (bool, error) { return true, nil }

// UnbindSender is RemoveSender, with the user who lost their last binding
// deleted, or kept out of the team for what they said (dropLost).
func (s *Store) UnbindSender(ctx context.Context, arg db.RemoveSenderParams) (bool, error) {
	var removed bool
	err := s.InTx(ctx, func(q *db.Queries) error {
		if err := lockUsers(ctx, q, arg.ExpectedHolder); err != nil {
			return err
		}
		var err error
		if removed, err = q.RemoveSender(ctx, arg); err != nil {
			return err
		}
		if removed && arg.ExpectedHolder != nil {
			return dropLost(ctx, q, *arg.ExpectedHolder)
		}
		return nil
	})
	return removed, err
}

// DeleteChannel deletes a channel, and its senders with it, then settles
// each channel user it leaves speaking as nobody as a removed sender's is.
func (s *Store) DeleteChannel(ctx context.Context, id uuid.UUID) error {
	return s.InTx(ctx, func(q *db.Queries) error {
		users, err := q.ListChannelUsersOf(ctx, id)
		if err != nil {
			return fmt.Errorf("reading the channel's users: %w", err)
		}
		if len(users) > 0 {
			if err := q.LockUsers(ctx, users); err != nil {
				return fmt.Errorf("locking the channel's users: %w", err)
			}
		}
		if err := q.DeleteChannel(ctx, id); err != nil {
			return err
		}
		for _, u := range users {
			if err := dropLost(ctx, q, u); err != nil {
				return err
			}
		}
		return nil
	})
}

// lockUsers locks the holder a binding is taken from and the users it goes
// to (LockUsers), before the binding is written. A binding held by nobody
// settles nobody, and locks nothing.
func lockUsers(ctx context.Context, q *db.Queries, holder *uuid.UUID, to ...uuid.UUID) error {
	if holder == nil {
		return nil
	}
	if err := q.LockUsers(ctx, append([]uuid.UUID{*holder}, to...)); err != nil {
		return fmt.Errorf("locking the users the move settles: %w", err)
	}
	return nil
}

// lost is the user a binding that moved was taken from: its holder, when
// it moved and the holder is not its new user.
func lost(moved bool, holder *uuid.UUID, to uuid.UUID) (uuid.UUID, bool) {
	if !moved || holder == nil || *holder == to {
		return uuid.Nil, false
	}
	return *holder, true
}

var (
	// ErrPrivateHistory is a move refused because it would hand someone's
	// own conversations and memories to a user the caller may not read them
	// for.
	ErrPrivateHistory = errors.New("moving this sender hands their own conversations and memories to that user")
	// ErrRoleNotCovered is an approval refused because the sender's own user
	// keeps a role the caller may not grant.
	ErrRoleNotCovered = errors.New("the sender's own user keeps a role the caller may not grant")
)

// carryAndDrop hands a channel user's history to the user their last
// sender went to (carry), then deletes them, or keeps them out of the team
// for what they said (dropLost).
func carryAndDrop(ctx context.Context, q *db.Queries, from, to uuid.UUID, mayReadAll Ask) error {
	if err := carry(ctx, q, from, to, mayReadAll); err != nil {
		return err
	}
	return dropLost(ctx, q, from)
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
func carry(ctx context.Context, q *db.Queries, from, to uuid.UUID, mayReadAll Ask) error {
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
	if h.Private {
		ok, err := mayReadAll(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return ErrPrivateHistory
		}
	}
	clashes, err := q.UserNameClashes(ctx, db.UserNameClashesParams{FromUser: from, ToUser: to})
	if err != nil {
		return fmt.Errorf("checking the names the move would bring: %w", err)
	}
	if len(clashes) > 0 {
		c := &NameClash{}
		if n := clashes[0].ToName; n != nil {
			c.User = *n
		}
		for _, row := range clashes {
			c.Names = append(c.Names, fmt.Sprintf("%s %q", row.Kind, row.Name))
		}
		return c
	}
	if err := q.CarryUser(ctx, db.CarryUserParams{FromUser: from, ToUser: to}); err != nil {
		if c, ok := clashOf(err); ok {
			return c
		}
		return fmt.Errorf("handing the channel user %s's history on: %w", from, err)
	}
	return nil
}

// clashOf is a carry refused by a name unique key: a schedule or watcher of
// the new user renamed, or restored, between the check and the carry, which
// the users' lock does not hold back.
func clashOf(err error) (*NameClash, bool) {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23505" {
		return nil, false
	}
	switch pg.ConstraintName {
	case "schedules_name_key":
		return &NameClash{Names: []string{"a schedule by a name this move would bring"}}, true
	case "watchers_name_key":
		return &NameClash{Names: []string{"a watcher by a name this move would bring"}}, true
	}
	return nil, false
}

// NameClash is a move refused because the user a sender moves to already
// has a schedule or watcher named as one the old user would bring. A user
// has one schedule, and one watcher, by a name, and renaming someone's
// quietly would surprise them.
type NameClash struct {
	// User is the name of the user the sender moves to, "" when unknown.
	User string
	// Names are each one, as `schedule "Daily check-in"`, or as "a schedule
	// by a name this move would bring" when which is not known.
	Names []string
}

func (e *NameClash) Error() string {
	who := e.User
	if who == "" {
		who = "the user the sender moves to"
	}
	return who + " already has " + strings.Join(e.Names, ", ") +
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
