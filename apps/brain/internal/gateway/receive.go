package gateway

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Files keeps the files a message named, saying each one not kept.
type Files func(ctx context.Context, claimed []Attachment) (stored []Stored, missed []string)

// Receiver takes what a provider received once it has been read: each sender
// resolved (a stranger queued, and told so when the channel says to), the
// files kept, and the messages delivered. A webhook's handler and a socket's
// holder both hand theirs here, so a message is taken the same way however it
// arrived.
type Receiver struct {
	logger *slog.Logger
	store  Senders
	reg    Registry
	sink   Sink
	kick   Kicker
}

func NewReceiver(logger *slog.Logger, s Senders, reg Registry, sink Sink, kick Kicker) *Receiver {
	return &Receiver{logger: logger, store: s, reg: reg, sink: sink, kick: kick}
}

// Receive returns ErrTeamDeleted when the channel's team has gone, and any
// other error when a retry could help: nothing it wrote is lost by asking
// again, since every write here is idempotent. A sender moved to another
// user between being resolved and delivered (ErrSenderGone) is resolved and
// delivered again once here, since some platforms never retry (a Slack tap
// is not sent twice); each message's files are fetched once.
func (r *Receiver) Receive(ctx context.Context, p Provider, t Target, msgs []Inbound, files Files) error {
	fetched := map[string]fetchedFiles{}
	var err error
	for range 2 {
		if err = r.deliver(ctx, p, t, msgs, files, fetched); !errors.Is(err, ErrSenderGone) {
			return err
		}
	}
	return err
}

// fetchedFiles is what a message's files came to, kept so a second try fetches
// nothing again.
type fetchedFiles struct {
	files  []Stored
	missed []string
}

// deliver is one try of Receive: the senders resolved, each message's files
// fetched unless an earlier try did, and the messages handed to the inbox.
func (r *Receiver) deliver(ctx context.Context, p Provider, t Target, msgs []Inbound, files Files, fetched map[string]fetchedFiles) error {
	deliveries, err := r.resolve(ctx, p, t, msgs)
	if err != nil || len(deliveries) == 0 {
		return err
	}
	for i := range deliveries {
		id := deliveries[i].ExternalID
		f, ok := fetched[id]
		if !ok {
			f.files, f.missed = files(ctx, deliveries[i].Attachments)
			fetched[id] = f
		}
		deliveries[i].Files, deliveries[i].Missed = f.files, f.missed
	}
	return r.sink.Deliver(ctx, t.Inbox(), deliveries)
}

func (r *Receiver) resolve(ctx context.Context, p Provider, t Target, msgs []Inbound) ([]Delivery, error) {
	ch := t.Channel
	_, notifies := r.reg.Notifier(p.Name())
	deliveries := make([]Delivery, 0, len(msgs))
	for _, in := range msgs {
		if err := in.Validate(); err != nil {
			r.logger.Warn("gateway: adapter produced an invalid message",
				"channel_id", ch.ID, "provider_message", in.ExternalID, "error", err)
			continue
		}

		// One of this channel's own bots: a post the brain made, come back
		// through another bot's hook. Its words are already in the
		// conversation, as the post; stored again, they would be read twice,
		// and a hand-over is the brain's to route, never a platform echo's.
		var err error
		if in.Author.IsBot {
			ours, err := r.store.IsChannelBot(ctx, db.IsChannelBotParams{ChannelID: ch.ID, Ref: in.Author.Ref})
			if err != nil {
				return nil, err
			}
			if ours {
				continue
			}
		}

		r.seeWriter(ctx, p, ch, in)
		if in.Asked, err = r.wasAsked(ctx, p, t, in); err != nil {
			return nil, err
		}

		userID, linked, err := ResolveSender(ctx, r.store, ch.ID, AnsweringOf(t.Bot), in)
		if err != nil {
			return nil, err
		}
		if !linked {
			if notifies {
				r.tellWaiting(ctx, t, in)
			}
			continue
		}
		deliveries = append(deliveries, Delivery{Inbound: in, UserID: userID})
	}
	return deliveries, nil
}

// seeWriter keeps that a message's author is in its chat, whoever they are:
// a stranger or another company's bot too. Best effort: not knowing them
// costs a name in a list, never the message.
func (r *Receiver) seeWriter(ctx context.Context, p Provider, ch db.Channel, in Inbound) {
	chat := r.reg.ChatOf(p.Name(), in.Session.Kind, in.Session.Ref)
	if chat == "" || in.Historical {
		return
	}
	if err := r.store.SeeChatPerson(ctx, db.SeeChatPersonParams{
		TeamID: ch.TeamID, ChannelID: ch.ID, Chat: chat, SenderRef: in.Author.Ref,
		Name: CleanName(in.Author.DisplayName), IsBot: in.Author.IsBot, MaxPeople: chatPeopleCap,
	}); err != nil {
		r.logger.WarnContext(ctx, "gateway: who wrote in a chat could not be kept", "channel_id", ch.ID, "error", err)
	}
}

// wasAsked is whether a message in a thread is the answer of someone the
// bot's agent asked there: the first they write after it, within a day,
// unless it mentions another of the channel's bots. That message spends the
// ask either way, and a retry of it is told the same.
func (r *Receiver) wasAsked(ctx context.Context, p Provider, t Target, in Inbound) (bool, error) {
	if t.Bot == nil || in.Session.Kind != SessionThread || !r.reg.AnswersUnnamed(p.Name()) ||
		in.Author.IsBot || in.Answer != nil || in.Choice != nil {
		return false, nil
	}
	mentions := make([]string, 0, len(in.Mentions))
	for _, m := range in.Mentions {
		mentions = append(mentions, m.SenderRef)
	}
	another, err := r.store.SpendAsk(ctx, db.SpendAskParams{
		ChannelID: t.Channel.ID, Conversation: in.Session.Ref, BotID: t.Bot.ID, SenderRef: in.Author.Ref,
		Message: in.ExternalID, SentAt: in.SentAt, Mentions: mentions,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && !another, err
}

// tellWaiting is best effort: a notice that could not be written is logged,
// and the stranger stays queued, which is what they came for.
func (r *Receiver) tellWaiting(ctx context.Context, t Target, in Inbound) {
	ch := t.Channel
	id, ok, err := TellWaiting(ctx, r.store, t, in)
	switch {
	case err != nil:
		r.logger.Error("gateway: notice for a waiting sender", "channel_id", ch.ID, "error", err)
		return
	case !ok:
		return
	}
	if r.kick == nil {
		return
	}
	if err := r.kick.KickNotice(ctx, id); err != nil {
		r.logger.Warn("gateway: kick a notice; the sweep sends it", "notice", id, "error", err)
	}
}
