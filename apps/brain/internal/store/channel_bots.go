package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// CreateChannelWithBot makes a channel and, when bot is given, its bot, in
// one transaction: the bot takes the channel's id, team and name, so the
// hook URL and the secret path, which carry the channel's id, name the bot
// too. A channel with no bots (custom, the dashboard) is given none.
func (s *Store) CreateChannelWithBot(
	ctx context.Context, ch db.CreateChannelParams, bot *db.CreateBotParams,
) (db.Channel, *db.Bot, error) {
	var out db.Channel
	var made *db.Bot
	err := s.InTx(ctx, func(q *db.Queries) error {
		var err error
		if out, err = q.CreateChannel(ctx, ch); err != nil || bot == nil {
			return err
		}
		arg := *bot
		arg.ID, arg.TeamID, arg.ChannelID, arg.Name = out.ID, out.TeamID, out.ID, out.Name
		b, err := q.CreateBot(ctx, arg)
		if err != nil {
			return err
		}
		made = &b
		return nil
	})
	return out, made, err
}

// ErrNoBot is a change to a channel whose provider has bots but which has
// none: a fault, and nothing is changed.
var ErrNoBot = errors.New("the channel has no bot")

// UpdateChannelAndBot changes a channel and the bot of its id together; a
// bot sent no change is read, not written. A channel of a provider with no
// bots changes alone, and the bot it returns is nil; one whose provider has
// bots and that has none is ErrNoBot, and nothing is changed.
func (s *Store) UpdateChannelAndBot(
	ctx context.Context, ch db.UpdateChannelParams, bot db.UpdateBotParams,
) (db.Channel, *db.Bot, error) {
	var out db.Channel
	var got *db.Bot
	err := s.InTx(ctx, func(q *db.Queries) error {
		var err error
		out, got, err = updateChannelAndBot(ctx, q, ch, bot)
		return err
	})
	return out, got, err
}

func updateChannelAndBot(
	ctx context.Context, q *db.Queries, ch db.UpdateChannelParams, bot db.UpdateBotParams,
) (db.Channel, *db.Bot, error) {
	out, err := q.UpdateChannel(ctx, ch)
	if err != nil {
		return out, nil, err
	}
	bot.ID, bot.TeamID = out.ID, out.TeamID
	var b db.Bot
	if bot.AnswersIn == nil && bot.TriggerWord == nil && bot.AgentID == nil {
		b, err = q.GetBot(ctx, out.ID)
	} else {
		b, err = q.UpdateBot(ctx, bot)
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows) && db.HasBots(out.Provider):
		return out, nil, ErrNoBot
	case errors.Is(err, pgx.ErrNoRows):
		return out, nil, nil
	case err != nil:
		return out, nil, err
	}
	return out, &b, nil
}
