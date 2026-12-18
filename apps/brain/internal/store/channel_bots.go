package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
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

// ErrNoBots is a bot asked of a channel whose provider has none: custom and
// the dashboard, which are answered by the agent a message names or a
// conversation was started with.
var ErrNoBots = errors.New("the channel's provider has no bots")

// OtherAccountError is a bot whose credentials are for another account than
// its channel's: a Slack app installed in another workspace.
type OtherAccountError struct {
	Channel, Bot string
}

func (e *OtherAccountError) Error() string {
	return "the bot is in account " + e.Bot + ", not the channel's " + e.Channel
}

// WordCheck decides whether a bot's word may stand beside the words of the
// channel's other bots and of the other channels linked to its number. It
// runs with both held, so no change slips in between.
type WordCheck func(siblings []db.Bot, sharers []db.ListWhatsAppSharersRow) error

// AddBot adds a bot to a channel, with an id of its own. account is the
// account its credentials are in ("" where the platform has none): the
// channel takes it if it has none yet and refuses another
// (*OtherAccountError). check, when given, decides on its word with the
// number and the channel held.
func (s *Store) AddBot(ctx context.Context, arg db.CreateOwnBotParams, account string, check WordCheck) (db.Bot, error) {
	var out db.Bot
	err := s.InTx(ctx, func(q *db.Queries) error {
		if err := holdForBot(ctx, q, arg.ChannelID, arg.TeamID, uuid.Nil, account, check); err != nil {
			return err
		}
		var err error
		out, err = q.CreateOwnBot(ctx, arg)
		return err
	})
	return out, err
}

// ChangeBot changes a bot of a channel, as AddBot adds one: account is the
// account of new credentials ("" for none sent), check decides on a new
// word. A bot of another channel or team is pgx.ErrNoRows.
func (s *Store) ChangeBot(
	ctx context.Context, channel uuid.UUID, arg db.UpdateBotParams, account string, check WordCheck,
) (db.Bot, error) {
	var out db.Bot
	err := s.InTx(ctx, func(q *db.Queries) error {
		if err := holdForBot(ctx, q, channel, arg.TeamID, arg.ID, account, check); err != nil {
			return err
		}
		if _, err := q.GetChannelBot(ctx, db.GetChannelBotParams{ID: arg.ID, ChannelID: channel, TeamID: arg.TeamID}); err != nil {
			return err
		}
		var err error
		out, err = q.UpdateBot(ctx, arg)
		return err
	})
	return out, err
}

// holdForBot takes, in the order a word change on a shared number takes
// them, the channel's number and then the channel, and checks what a bot
// added or changed (except, uuid.Nil for a new one) must agree with.
func holdForBot(
	ctx context.Context, q *db.Queries, channel, team, except uuid.UUID, account string, check WordCheck,
) error {
	if err := q.LockWhatsAppNumber(ctx, channel); err != nil {
		return err
	}
	if err := q.LockChannel(ctx, channel); err != nil {
		return err
	}
	ch, err := q.GetChannel(ctx, channel)
	if err != nil {
		return err
	}
	if ch.TeamID != team {
		return pgx.ErrNoRows
	}
	if !db.HasBots(ch.Provider) {
		return ErrNoBots
	}
	if account != "" {
		switch {
		case ch.AccountRef == nil:
			if err := q.SetChannelAccount(ctx, db.SetChannelAccountParams{ID: ch.ID, AccountRef: account}); err != nil {
				return err
			}
		case *ch.AccountRef != account:
			return &OtherAccountError{Channel: *ch.AccountRef, Bot: account}
		}
	}
	if check == nil {
		return nil
	}
	siblings, err := q.ListSiblingBots(ctx, db.ListSiblingBotsParams{ChannelID: ch.ID, Except: except})
	if err != nil {
		return err
	}
	sharers, err := q.ListWhatsAppSharers(ctx, ch.ID)
	if err != nil {
		return err
	}
	return check(siblings, sharers)
}
