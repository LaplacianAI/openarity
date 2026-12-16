package store

import (
	"context"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// UpdateChannelOnItsNumber is UpdateChannelAndBot for a change to a
// channel's trigger word: every account on its number is held while check
// reads the other channels' words and while the change is made, so two
// edits on one number cannot each pass a check the other is about to make
// false. A channel no number is linked to has no others, and check sees
// none.
func (s *Store) UpdateChannelOnItsNumber(
	ctx context.Context, arg db.UpdateChannelParams, bot db.UpdateBotParams,
	check func(others []db.ListWhatsAppSharersRow) error,
) (db.Channel, *db.Bot, error) {
	var out db.Channel
	var got *db.Bot
	err := s.InTx(ctx, func(q *db.Queries) error {
		if err := q.LockWhatsAppNumber(ctx, arg.ID); err != nil {
			return err
		}
		others, err := q.ListWhatsAppSharers(ctx, arg.ID)
		if err != nil {
			return err
		}
		if err := check(others); err != nil {
			return err
		}
		out, got, err = updateChannelAndBot(ctx, q, arg, bot)
		return err
	})
	return out, got, err
}
