package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Settling a sender's lost user: who lost a binding, what of theirs moves,
// and whether they are deleted or kept out of the team.

// alwaysMayRead lets a history move with no check of the caller: an
// approval as someone new moves it to whoever speaks through the sender its
// user spoke through last.
func alwaysMayRead(context.Context) (bool, error) { return true, nil }

// lost is the user a binding that moved was taken from: its holder, when
// it moved and the holder is not its new user.
func lost(moved bool, holder *uuid.UUID, to uuid.UUID) (uuid.UUID, bool) {
	if !moved || holder == nil || *holder == to {
		return uuid.Nil, false
	}
	return *holder, true
}

// carryAndDrop hands a channel user's history to the user their last
// sender went to (carry), then deletes them, or keeps them out of the team
// when anything still names them (dropLost).
func carryAndDrop(ctx context.Context, q *db.Queries, from, to uuid.UUID, mayReadAll MayReadAll) error {
	if err := carry(ctx, q, from, to, mayReadAll); err != nil {
		return err
	}
	return dropLost(ctx, q, from)
}

// dropLost deletes a channel user no sender speaks as, unless anything
// names them (DeleteLostChannelUser); then they leave their teams instead,
// with what those teams remember about them and what they asked them to
// remember, as a member removed does.
func dropLost(ctx context.Context, q *db.Queries, user uuid.UUID) error {
	n, err := q.DeleteLostChannelUser(ctx, user)
	if err != nil {
		return fmt.Errorf("deleting the channel user %s left with no sender: %w", user, err)
	}
	if n > 0 {
		return nil
	}
	teams, err := q.DropLostChannelMember(ctx, user)
	if err != nil {
		return fmt.Errorf("taking the kept channel user %s out of their team: %w", user, err)
	}
	for _, team := range teams {
		if err := q.ForgetUserMemoryRequests(ctx, db.ForgetUserMemoryRequestsParams{TeamID: team, UserID: &user}); err != nil {
			return fmt.Errorf("forgetting what %s asked the team to remember: %w", user, err)
		}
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
	// from may be gone though locked: a removal or another approval deleted
	// them before the lock was granted, so LockUsers found no row to hold.
	// There is nothing of theirs left to carry (as in
	// TestAnApprovalRacingOneBeforeItCarriesNothing).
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
