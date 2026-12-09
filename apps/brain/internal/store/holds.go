package store

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// The locks a sender's bind takes, in the order every path takes them
// (members.go): the channel, its team, then the users it settles.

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
