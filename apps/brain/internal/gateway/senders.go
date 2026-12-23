package gateway

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	PendingCap     = 50
	displayNameMax = 64
)

type Senders interface {
	FindChannelSender(ctx context.Context, arg db.FindChannelSenderParams) (uuid.UUID, error)
	RecordPendingSender(ctx context.Context, arg db.RecordPendingSenderParams) (int64, error)
	NoteWaitingSender(ctx context.Context, arg db.NoteWaitingSenderParams) (int64, error)
	// IsChannelBot is whether ref is one of the channel's own bots, whose
	// posts come back through the others' hooks.
	IsChannelBot(ctx context.Context, arg db.IsChannelBotParams) (bool, error)
	// SeeChatPerson records that someone wrote in a chat, so they are in it.
	SeeChatPerson(ctx context.Context, arg db.SeeChatPersonParams) error
	// NamesInChat is who accounts are, for a message whose platform names
	// none of them.
	NamesInChat(ctx context.Context, arg db.NamesInChatParams) ([]db.NamesInChatRow, error)
	// HandoverAgentNames is the team's agents, to tell a person of an agent's
	// name apart.
	HandoverAgentNames(ctx context.Context, teamID uuid.UUID) ([]db.HandoverAgentNamesRow, error)
	// SpendAsk is how many asks the message is the first after: one
	// for each time an agent asked its author in the thread and had no answer
	// (Receiver.wasAsked).
	SpendAsk(ctx context.Context, arg db.SpendAskParams) (int64, error)
}

func ResolveSender(
	ctx context.Context, s Senders, channelID uuid.UUID, a Answering, in Inbound,
) (uuid.UUID, bool, error) {
	userID, err := s.FindChannelSender(ctx, db.FindChannelSenderParams{
		ChannelID: channelID,
		SenderRef: in.Author.Ref,
	})
	if err == nil {
		return userID, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, err
	}

	// Only a stranger who asked the bot is waiting for anything. In a group
	// a bot may be sent every message, and queueing everyone who spoke would
	// fill the queue with people who never asked; a bot is never queued.
	if !addressed(a, in.Session.Kind, in) {
		return uuid.Nil, false, nil
	}

	_, err = s.RecordPendingSender(ctx, db.RecordPendingSenderParams{
		ChannelID:  channelID,
		SenderRef:  in.Author.Ref,
		SenderName: CleanName(in.Author.DisplayName),
		Cap:        PendingCap,
	})
	if err != nil {
		return uuid.Nil, false, err
	}

	return uuid.Nil, false, nil
}

// CleanName turns a name a channel gives, a sender's or a mention's, into one
// that is safe to keep and show.
//
// Bytes that do not decode become spaces. The rest becomes a db.Name: one
// line, with nothing that hides text, but with the joiners and selectors it
// is written with (a Persian "نیم‌رخ" keeps its non-joiner). It is cut by db.CutName to
// displayNameMax characters, so it never ends in a space, or in a joiner
// left with nothing to join. Blank is asked last, as the cut can leave only
// what shows as nothing: such a name is empty, so a caller's word for nobody
// is used. So is a name whose email address the cut would leave part of,
// which nothing after could tell for one.
//
// Other characters that show as nothing, such as a zero-width space, stay
// inside a name. They add no way to pose as someone: a sender is told apart
// by their ref, not their name, and anyone can already take any name by
// writing it plainly.
func CleanName(raw string) string {
	whole := db.Name(strings.Map(func(r rune) rune {
		if r == utf8.RuneError {
			return ' '
		}
		return r
	}, raw))
	cleaned := db.CutName(whole, displayNameMax)
	if db.Blank(cleaned) || db.HoldsEmail(whole) && !db.HoldsEmail(cleaned) {
		return ""
	}
	return cleaned
}

// BotSecretPath is where a bot's credentials are kept: at its own id, a bot
// being one identity with credentials of its own. The one place the rule is
// written; the two below say which bot.
func BotSecretPath(team, bot uuid.UUID) string {
	return secrets.Path(team, secrets.KindChannel, bot)
}

// ChannelSecretPath is where the credentials of what acts for a channel as a
// whole are kept: its own bot's, which has the channel's id, on a provider
// with bots, and the channel's own secrets on one without (custom).
func ChannelSecretPath(team, channel uuid.UUID) string {
	return BotSecretPath(team, channel)
}

// SecretPath is where the credentials a message on channel comes in or goes
// out with are kept: its bot's, else, for no bot, the channel's.
func SecretPath(team, channel uuid.UUID, bot *uuid.UUID) string {
	if bot != nil {
		return BotSecretPath(team, *bot)
	}
	return ChannelSecretPath(team, channel)
}

// Target is where messages came in: their channel, and the bot they were
// sent to, nil on a channel with no bots (custom, the dashboard).
type Target struct {
	Channel db.Channel
	Bot     *db.Bot
}

// BotID is the id of the bot the hook named; nil on a channel with no bots.
func (t Target) BotID() *uuid.UUID {
	if t.Bot == nil {
		return nil
	}
	id := t.Bot.ID
	return &id
}

// Inbox is the target as the inbox answers it: the channel, where and by
// which word its bot answers, and the agent that answers, its bot's or, for
// a channel with no bots (custom), its default agent.
func (t Target) Inbox() Channel {
	a := AnsweringOf(t.Bot)
	c := Channel{ID: t.Channel.ID, TeamID: t.Channel.TeamID, AnswersIn: a.Where, TriggerWord: a.Trigger}
	if t.Bot == nil {
		c.AgentID = t.Channel.DefaultAgentID
		return c
	}
	c.BotID, c.AgentID = t.BotID(), t.Bot.AgentID
	return c
}

// AnsweringOf is what a bot says about which messages ask it. A channel
// with no bot answers everything it is sent.
func AnsweringOf(b *db.Bot) Answering {
	if b == nil {
		return Answering{Where: AnswersEverywhere}
	}
	a := Answering{Where: AnswersIn(b.AnswersIn)}
	if b.TriggerWord != nil {
		a.Trigger = *b.TriggerWord
	}
	return a
}

// TellWaiting writes the notice telling a sender nobody has let in that they
// are waiting, the first time in this wait that they ask the bot. It is
// called after ResolveSender queued them: a sender dropped at the cap has no
// pending row, and so no notice. Reports the notice written, if one was.
func TellWaiting(ctx context.Context, s Senders, t Target, in Inbound) (int64, bool, error) {
	ch := t.Channel
	if !ch.NotifyStrangers || !addressed(AnsweringOf(t.Bot), in.Session.Kind, in) {
		return 0, false, nil
	}
	id, err := s.NoteWaitingSender(ctx, db.NoteWaitingSenderParams{
		BotID:       t.BotID(),
		TeamID:      ch.TeamID,
		ChannelID:   ch.ID,
		SenderRef:   in.Author.Ref,
		SessionRef:  in.Session.Ref,
		SessionKind: string(in.Session.Kind),
		MessageRef:  in.ExternalID,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, false, nil
	case err != nil:
		return 0, false, err
	}
	return id, true, nil
}
