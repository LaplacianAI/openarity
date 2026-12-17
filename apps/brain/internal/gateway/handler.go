package gateway

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const maxBody = 1 << 20

type Channels interface {
	GetChannel(ctx context.Context, id uuid.UUID) (db.Channel, error)
	GetBot(ctx context.Context, id uuid.UUID) (db.Bot, error)
}

type Store interface {
	Channels
	Senders
}

type Secrets interface {
	Get(ctx context.Context, path, key string) (string, error)
}

// Kicker has a notice sent now rather than at the next sweep. A kick that
// fails is only late: the sweep sends it within a minute.
type Kicker interface {
	KickNotice(ctx context.Context, noticeID int64) error
}

type handler struct {
	logger   *slog.Logger
	store    Store
	secrets  Secrets
	reg      Registry
	ingest   *Ingest
	receiver *Receiver
}

func New(
	logger *slog.Logger, s Store, sec Secrets, reg Registry, sink Sink, ingest *Ingest, kick Kicker,
) *api.Router {
	h := &handler{
		logger: logger, store: s, secrets: sec, reg: reg, ingest: ingest,
		receiver: NewReceiver(logger, s, reg, sink, kick),
	}

	r := api.NewPublicRouter("/hooks")
	for _, name := range reg.Names() {
		p, _ := reg.Get(name)
		for _, rt := range p.Routes() {
			r.Handle(rt.Method, "/"+name+"/{channel_id}"+rt.Suffix, h.hook(p, rt))
		}
	}
	return r
}

func (h *handler) hook(p Provider, rt Route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		receivedAt := time.Now()

		body, ok := readBody(w, r)
		if !ok {
			return
		}

		target, ok := h.target(w, r, p)
		if !ok {
			return
		}
		channel := target.Channel
		log := h.logger.With("channel_id", channel.ID)
		if target.Bot != nil {
			// A custom channel has no bot: its log names the channel alone.
			log = log.With("bot_id", target.Bot.ID)
		}

		creds, ok := h.credentials(w, r, p, target)
		if !ok {
			return
		}

		req := WebhookRequest{
			Suffix:     rt.Suffix,
			Method:     r.Method,
			Header:     r.Header,
			Query:      r.URL.Query(),
			Body:       body,
			ReceivedAt: receivedAt,
		}

		if err := p.Verify(req, creds); err != nil {
			log.Warn("gateway: signature rejected",
				"provider", p.Name(), "error", err)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		result, err := p.Parse(req, creds)
		if err != nil {
			log.Warn("gateway: parse failed",
				"provider", p.Name(), "error", err)
			ack(w, nil)
			return
		}

		files := func(ctx context.Context, claimed []Attachment) ([]Stored, []string) {
			return h.ingest.Fetch(ctx, p, req, creds, channel.TeamID, claimed)
		}
		err = h.receiver.Receive(r.Context(), p, target, result.Messages, files)
		if errors.Is(err, ErrTeamDeleted) {
			log.Info("gateway: delivery refused, the team is deleted")
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if err != nil {
			// A sender moved to another user meanwhile is expected: the
			// retry finds who they are now.
			if errors.Is(err, ErrSenderGone) {
				log.Info("gateway: delivery retried, the sender's user moved")
			} else {
				log.Error("gateway: deliver", "error", err)
			}
			http.Error(w, "try again", http.StatusInternalServerError)
			return
		}

		ack(w, result.Ack)
	}
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err == nil {
		return body, true
	}

	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	http.Error(w, "unreadable body", http.StatusBadRequest)
	return nil, false
}

// channel is the channel channelID names, refused unless it is of the
// provider whose path was posted to. bot is the bot the path named, for the
// log; nil when it named a channel.
func (h *handler) channel(
	w http.ResponseWriter, r *http.Request, p Provider, channelID uuid.UUID, bot *uuid.UUID,
) (db.Channel, bool) {
	channel, err := h.store.GetChannel(r.Context(), channelID)
	// A bot's path names it in the logs; a channel's has none to name.
	ids := []any{"channel_id", channelID}
	if bot != nil {
		ids = append(ids, "bot_id", *bot)
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "forbidden", http.StatusForbidden)
		return db.Channel{}, false
	case err != nil:
		h.logger.Error("gateway: read channel", append(ids, "error", err)...)
		http.Error(w, "try again", http.StatusInternalServerError)
		return db.Channel{}, false
	}

	if channel.Provider != p.Name() {
		h.logger.Warn("gateway: channel posted to another provider's path",
			append(ids, "channel_provider", channel.Provider, "path_provider", p.Name())...)
		http.Error(w, "forbidden", http.StatusForbidden)
		return db.Channel{}, false
	}

	return channel, true
}

// target is what a hook's path names: a bot, and the channel it is in, or
// a channel with no bots (custom), which answers everything it is sent. A
// channel's first bot has the channel's own id; a bot added later, one of
// its own.
func (h *handler) target(w http.ResponseWriter, r *http.Request, p Provider) (Target, bool) {
	id, err := uuid.Parse(r.PathValue("channel_id"))
	if err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return Target{}, false
	}
	bot, err := h.store.GetBot(r.Context(), id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		channel, ok := h.channel(w, r, p, id, nil)
		if !ok {
			return Target{}, false
		}
		if db.HasBots(channel.Provider) {
			// A provider with bots never has a channel without one: a fault,
			// never a channel answering everything in the bot's place. It is
			// answered as an unknown id is, before any signature is checked,
			// so a caller learns nothing of which ids exist; a retry would
			// find the same, and the log says why.
			h.logger.Error("gateway: a channel has no bot", "channel_id", channel.ID, "provider", channel.Provider)
			http.Error(w, "forbidden", http.StatusForbidden)
			return Target{}, false
		}
		return Target{Channel: channel}, true
	case err != nil:
		h.logger.Error("gateway: read bot", "bot_id", id, "error", err)
		http.Error(w, "try again", http.StatusInternalServerError)
		return Target{}, false
	}
	channel, ok := h.channel(w, r, p, bot.ChannelID, &bot.ID)
	if !ok {
		return Target{}, false
	}
	return Target{Channel: channel, Bot: &bot}, true
}

func (h *handler) credentials(
	w http.ResponseWriter, r *http.Request, p Provider, t Target,
) (Credentials, bool) {
	channel := t.Channel
	path := SecretPath(channel.TeamID, channel.ID, t.BotID())

	creds := make(Credentials, len(p.Keys()))
	for _, key := range p.Keys() {
		value, err := h.secrets.Get(r.Context(), path, key)
		if err != nil {
			log := h.logger.With("channel_id", channel.ID)
			if t.Bot != nil {
				log = log.With("bot_id", t.Bot.ID)
			}
			log.Error("gateway: credential unavailable", "key", key, "error", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return nil, false
		}
		creds[key] = value
	}

	return creds, true
}

func ack(w http.ResponseWriter, body []byte) {
	if len(body) == 0 {
		w.WriteHeader(http.StatusOK)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(body)
}
