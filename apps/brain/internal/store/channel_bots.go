package store

import (
	"context"
	"errors"
	"fmt"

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
		if out, err = q.CreateChannel(ctx, ch); err != nil {
			return fmt.Errorf("create the channel: %w", err)
		}
		if bot == nil {
			return nil
		}
		arg := *bot
		arg.ID, arg.TeamID, arg.ChannelID, arg.Name = out.ID, out.TeamID, out.ID, out.Name
		if err := botRefFree(ctx, q, out.Provider, arg.BotRef, uuid.Nil); err != nil {
			return err
		}
		b, err := q.CreateBot(ctx, arg)
		if err != nil {
			return fmt.Errorf("create the channel's bot: %w", err)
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
		return out, nil, fmt.Errorf("the bot of channel %s: %w", out.ID, err)
	}
	return out, &b, nil
}

// ErrProviderHasNoBots is a bot asked of a channel whose provider has none:
// custom and the dashboard, which are answered by the agent a message names
// or a conversation was started with.
var ErrProviderHasNoBots = errors.New("the channel's provider has no bots")

// ErrBotTaken is a bot whose own user another bot on its platform is
// already: a Telegram bot or a Slack app has one webhook, so connecting it
// twice would take it from the first.
var ErrBotTaken = errors.New("that bot is connected already")

// OtherAccountError is a bot whose credentials are for another account than
// its channel's: a Slack app installed in another workspace.
type OtherAccountError struct {
	Channel, Bot string
}

func (e *OtherAccountError) Error() string {
	return "the bot is in account " + e.Bot + ", not the channel's " + e.Channel
}

// WordCheck decides whether a bot's word may stand beside the words of the
// channel's other bots and of the other channels' bots on its number. It
// runs with both held, so no change slips in between.
type WordCheck func(siblings []db.Bot, sharers []db.ListWhatsAppSharersRow) error

// BotGuard is what a bot added or changed must pass, with its channel and
// number held, and what runs before it commits.
type BotGuard struct {
	// Account is the account its credentials are in ("" where the platform
	// has none, or none were sent): the channel takes it if it has none yet
	// and refuses another (*OtherAccountError).
	Account string
	// Check, when given, decides on its word.
	Check WordCheck
	// After, when given, runs before the transaction commits, so a failure
	// there (writing its secret) changes nothing. Should the commit itself
	// fail after it, what After did is the caller's to undo: the handler
	// deletes an added bot's secret and puts a changed bot's old one back.
	After func(db.Bot) error
}

// AddBot adds a bot to a channel, with an id of its own, as g allows; its
// own user must be no other bot's on the platform (ErrBotTaken).
func (s *Store) AddBot(ctx context.Context, arg db.CreateAddedBotParams, g BotGuard) (db.Bot, error) {
	var out db.Bot
	err := s.InTx(ctx, func(q *db.Queries) error {
		ch, err := holdForBot(ctx, q, arg.ChannelID, arg.TeamID, uuid.Nil, g)
		if err != nil {
			return err
		}
		if err := botRefFree(ctx, q, ch.Provider, arg.BotRef, uuid.Nil); err != nil {
			return err
		}
		if out, err = q.CreateAddedBot(ctx, arg); err != nil {
			return fmt.Errorf("add a bot to channel %s: %w", ch.ID, err)
		}
		return runAfter(g.After, out)
	})
	return out, err
}

// ChangeBot changes a bot of a channel as g allows, as AddBot adds one. A
// bot of another channel or team is pgx.ErrNoRows.
func (s *Store) ChangeBot(ctx context.Context, channel uuid.UUID, arg db.UpdateBotParams, g BotGuard) (db.Bot, error) {
	var out db.Bot
	err := s.InTx(ctx, func(q *db.Queries) error {
		ch, err := holdForBot(ctx, q, channel, arg.TeamID, arg.ID, g)
		if err != nil {
			return err
		}
		if _, err := q.GetChannelBot(ctx, db.GetChannelBotParams{ID: arg.ID, ChannelID: channel, TeamID: arg.TeamID}); err != nil {
			return fmt.Errorf("bot %s of channel %s: %w", arg.ID, channel, err)
		}
		if err := botRefFree(ctx, q, ch.Provider, arg.BotRef, arg.ID); err != nil {
			return err
		}
		if out, err = q.UpdateBot(ctx, arg); err != nil {
			return fmt.Errorf("change bot %s: %w", arg.ID, err)
		}
		return runAfter(g.After, out)
	})
	return out, err
}

func runAfter(after func(db.Bot) error, b db.Bot) error {
	if after == nil {
		return nil
	}
	return after(b)
}

// botRefFree holds a bot's own user on its platform for the rest of the
// transaction, and refuses it (ErrBotTaken) when a bot other than except is
// that user already. Nil is no user, known later.
func botRefFree(ctx context.Context, q *db.Queries, provider string, ref *string, except uuid.UUID) error {
	if ref == nil {
		return nil
	}
	if err := q.LockBotRef(ctx, db.LockBotRefParams{Provider: provider, BotRef: *ref}); err != nil {
		return fmt.Errorf("hold bot user %s: %w", *ref, err)
	}
	taken, err := q.BotRefTaken(ctx, db.BotRefTakenParams{Provider: provider, BotRef: *ref, Except: except})
	if err != nil {
		return fmt.Errorf("is bot user %s taken: %w", *ref, err)
	}
	if taken {
		return ErrBotTaken
	}
	return nil
}

// holdForBot takes, in the order a word change on a shared number takes
// them, the channel's number and then the channel, and checks what a bot
// added or changed (except, uuid.Nil for a new one) must agree with: the
// channel's account (the rule identify.go keeps too, for bots connected
// before), and with g's check its words. It returns the channel it holds.
func holdForBot(ctx context.Context, q *db.Queries, channel, team, except uuid.UUID, g BotGuard) (db.Channel, error) {
	ch, err := holdNumberAndChannel(ctx, q, channel)
	if err != nil {
		return ch, err
	}
	if ch.TeamID != team {
		return ch, pgx.ErrNoRows
	}
	if !db.HasBots(ch.Provider) {
		return ch, ErrProviderHasNoBots
	}
	if g.Account != "" {
		switch {
		case ch.AccountRef == nil:
			if err := q.SetChannelAccount(ctx, db.SetChannelAccountParams{ID: ch.ID, AccountRef: g.Account}); err != nil {
				return ch, fmt.Errorf("give channel %s its account: %w", ch.ID, err)
			}
		case *ch.AccountRef != g.Account:
			return ch, &OtherAccountError{Channel: *ch.AccountRef, Bot: g.Account}
		}
	}
	return ch, checkWords(ctx, q, ch.ID, except, g.Check)
}

// holdNumberAndChannel takes the channel's number, then the channel, and
// reads it. The channel is held against other changes and its delete, never
// against its deliveries (LockChannelForBots).
func holdNumberAndChannel(ctx context.Context, q *db.Queries, channel uuid.UUID) (db.Channel, error) {
	if err := q.LockWhatsAppNumber(ctx, channel); err != nil {
		return db.Channel{}, fmt.Errorf("hold the number of channel %s: %w", channel, err)
	}
	if err := q.LockChannelForBots(ctx, channel); err != nil {
		return db.Channel{}, fmt.Errorf("hold channel %s: %w", channel, err)
	}
	ch, err := q.GetChannel(ctx, channel)
	if err != nil {
		return ch, fmt.Errorf("channel %s: %w", channel, err)
	}
	return ch, nil
}

// checkWords runs check, when given, on the words of the channel's other
// bots (all but except) and of the other channels' bots on its number.
func checkWords(ctx context.Context, q *db.Queries, channel, except uuid.UUID, check WordCheck) error {
	if check == nil {
		return nil
	}
	siblings, err := q.ListSiblingBots(ctx, db.ListSiblingBotsParams{ChannelID: channel, Except: except})
	if err != nil {
		return fmt.Errorf("the other bots of channel %s: %w", channel, err)
	}
	sharers, err := q.ListWhatsAppSharers(ctx, channel)
	if err != nil {
		return fmt.Errorf("the channels sharing channel %s's number: %w", channel, err)
	}
	return check(siblings, sharers)
}

// NameBot keeps a bot's own user, read from its platform, unless another
// bot on the platform is that user already, or it has one: whether it was
// kept.
func (s *Store) NameBot(ctx context.Context, id uuid.UUID, provider, ref string) (bool, error) {
	kept := false
	err := s.InTx(ctx, func(q *db.Queries) error {
		if err := q.LockBotRef(ctx, db.LockBotRefParams{Provider: provider, BotRef: ref}); err != nil {
			return fmt.Errorf("hold bot user %s: %w", ref, err)
		}
		n, err := q.SetBotRef(ctx, db.SetBotRefParams{ID: id, BotRef: ref})
		if err != nil {
			return fmt.Errorf("keep bot %s's user: %w", id, err)
		}
		kept = n == 1
		return nil
	})
	return kept, err
}

// RestoreTeam undeletes a team, refused (ErrBotTaken) while any of its bots
// is a platform user another team's bot was connected as meanwhile: a
// deleted team's bots hold no user, and two live ones would share one
// webhook. Each user is held as connecting one holds it, in one order. It
// stands in for db.Queries' RestoreTeam, which it runs once they are held.
//
// The users are read before they are held. One given to a deleted team's
// bot in between cannot be: a deleted team's webhooks are refused, so none
// of its bots is named.
func (s *Store) RestoreTeam(ctx context.Context, id uuid.UUID) (db.Team, error) {
	var out db.Team
	err := s.InTx(ctx, func(q *db.Queries) error {
		refs, err := q.ListTeamBotRefs(ctx, id)
		if err != nil {
			return fmt.Errorf("the bots of team %s: %w", id, err)
		}
		for _, r := range refs {
			if err := botRefFree(ctx, q, r.Provider, &r.BotRef, r.ID); err != nil {
				return err
			}
		}
		if out, err = q.RestoreTeam(ctx, id); err != nil {
			return fmt.Errorf("restore team %s: %w", id, err)
		}
		return nil
	})
	return out, err
}

// HoldChannelForBots runs fn in a transaction holding the channel as a
// bot's add or change does (LockChannelForBots): no other bot change of it
// is between fn's reads and its writes.
func (s *Store) HoldChannelForBots(ctx context.Context, channel uuid.UUID, fn func(context.Context) error) error {
	return s.InTx(ctx, func(q *db.Queries) error {
		if err := q.LockChannelForBots(ctx, channel); err != nil {
			return fmt.Errorf("hold channel %s: %w", channel, err)
		}
		return fn(ctx)
	})
}
