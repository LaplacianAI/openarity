package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Settling a sender's lost user: who lost a binding, what of theirs moves,
// and whether they are deleted or kept out of the team.

// shareChannel takes a bind's first locks, the channel's and its team's
// (ShareChannel, KeyShareTeam). A channel deleted meanwhile is ErrGone.
func shareChannel(ctx context.Context, q *db.Queries, channel uuid.UUID) error {
	team, err := q.ShareChannel(ctx, channel)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrGone
	}
	if err != nil {
		return fmt.Errorf("locking the channel: %w", err)
	}
	if err := q.KeyShareTeam(ctx, team); err != nil {
		return fmt.Errorf("locking the team: %w", err)
	}
	return nil
}

// lockUsers locks the holder a binding is taken from and the user it goes
// to, either nil for none (LockUsers), before the binding is written. A new
// user deleted meanwhile is ErrGone; a holder deleted meanwhile is found by
// the write, which then moves nothing.
func lockUsers(ctx context.Context, q *db.Queries, holder, to *uuid.UUID) error {
	var ids []uuid.UUID
	for _, id := range []*uuid.UUID{holder, to} {
		if id != nil {
			ids = append(ids, *id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	locked, err := q.LockUsers(ctx, ids)
	if err != nil {
		return fmt.Errorf("locking the users the move settles: %w", err)
	}
	if to != nil && !slices.Contains(locked, *to) {
		return ErrGone
	}
	return nil
}

// sameSender lets a history move to whoever speaks through the sender that
// its user spoke through last.
func sameSender(context.Context) (bool, error) { return true, nil }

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
	// ErrGone is a change refused because the channel, or the user a
	// sender moves to, was deleted while it was decided.
	ErrGone = errors.New("the channel or the user was deleted while this was being decided")
)

// carryAndDrop hands a channel user's history to the user their last
// sender went to (carry), then deletes them, or keeps them out of the team
// for what they said (dropLost).
func carryAndDrop(ctx context.Context, q *db.Queries, from, to uuid.UUID, mayReadAll MayReadAll) error {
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
func carry(ctx context.Context, q *db.Queries, from, to uuid.UUID, mayReadAll MayReadAll) error {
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
	if err := q.DropLeftRatings(ctx, from); err != nil {
		return fmt.Errorf("dropping the ratings the new user gave too: %w", err)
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
		"; a user has one schedule or watcher by a name, so rename one of each, then try again"
}
