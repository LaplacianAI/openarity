package store

import (
	"context"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// UpdateChannelOnItsNumber is UpdateChannelAndBot for a change to a
// channel's trigger word, which is its first bot's: every account on its
// number and then the channel are held, as AddBot holds them, while check
// reads the words of the channel's other bots and of the other channels'
// bots, and while the change is made, so two edits cannot each pass a check
// the other is about to make false.
func (s *Store) UpdateChannelOnItsNumber(
	ctx context.Context, arg db.UpdateChannelParams, bot db.UpdateBotParams, check WordCheck,
) (db.Channel, *db.Bot, error) {
	var out db.Channel
	var got *db.Bot
	err := s.InTx(ctx, func(q *db.Queries) error {
		if _, err := holdNumberAndChannel(ctx, q, arg.ID); err != nil {
			return err
		}
		if err := checkWords(ctx, q, arg.ID, arg.ID, check); err != nil {
			return err
		}
		var err error
		out, got, err = updateChannelAndBot(ctx, q, arg, bot)
		return err
	})
	return out, got, err
}
