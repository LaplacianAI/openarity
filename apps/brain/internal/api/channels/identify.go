package channels

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// IdentifyStore is what Identify reads and writes.
type IdentifyStore interface {
	ListBotsToIdentify(ctx context.Context, providers []string) ([]db.ListBotsToIdentifyRow, error)
	SetBotRef(ctx context.Context, arg db.SetBotRefParams) error
	SetChannelAccount(ctx context.Context, arg db.SetChannelAccountParams) error
}

// Identify asks the platform, once, who each bot is that was connected
// before the brain kept it: its own user, and the account its channel is in.
// A bot whose platform answers for another account than its channel already
// holds is logged and left as it is; a person decides what it belongs to.
// It returns how many bots it named.
func Identify(
	ctx context.Context, logger *slog.Logger, s IdentifyStore, sec Secrets, p Providers, names []string,
	setup *http.Client,
) (int, error) {
	var asks []string
	for _, n := range names {
		if st, ok := p.Setup(n); ok {
			if _, ok := st.(gateway.Identifier); ok {
				asks = append(asks, n)
			}
		}
	}
	if len(asks) == 0 {
		return 0, nil
	}
	rows, err := s.ListBotsToIdentify(ctx, asks)
	if err != nil {
		return 0, fmt.Errorf("listing the bots to name: %w", err)
	}
	h := &handler{logger: logger, setup: setup}
	named := 0
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return named, err
		}
		if identifyOne(ctx, h, s, sec, p, row) {
			named++
		}
	}
	return named, nil
}

func identifyOne(ctx context.Context, h *handler, s IdentifyStore, sec Secrets, p Providers, row db.ListBotsToIdentifyRow) bool {
	log := h.logger.With("channel_id", row.ChannelID, "bot_id", row.ID, "provider", row.Provider)
	st, _ := p.Setup(row.Provider)
	id, _ := st.(gateway.Identifier)
	path := gateway.BotSecretPath(row.TeamID, row.ID)
	supplied := gateway.Credentials{}
	for _, k := range st.Supplied() {
		v, err := sec.Get(ctx, path, k)
		if err != nil {
			log.WarnContext(ctx, "bot not named: its credentials could not be read", "error", err)
			return false
		}
		supplied[k] = v
	}
	out, err := st.SetupRequest(supplied)
	if err != nil {
		log.WarnContext(ctx, "bot not named", "error", err)
		return false
	}
	status, body, err := h.ask(ctx, out)
	var completed gateway.Credentials
	if err == nil {
		completed, _, err = st.Complete(status, body)
	}
	if err != nil {
		log.WarnContext(ctx, "bot not named: the platform did not say who it is", "error", err)
		return false
	}
	who := id.Identity(completed)
	if who.Account != "" {
		switch {
		case row.AccountRef == nil:
			if err := s.SetChannelAccount(ctx, db.SetChannelAccountParams{ID: row.ChannelID, AccountRef: who.Account}); err != nil {
				log.WarnContext(ctx, "the channel's account was not kept", "error", err)
			}
		case *row.AccountRef != who.Account:
			log.WarnContext(ctx, "a bot is in another account than its channel; left for a person to move",
				"channel_account", *row.AccountRef, "bot_account", who.Account)
		}
	}
	if who.Bot == "" {
		return false
	}
	if err := s.SetBotRef(ctx, db.SetBotRefParams{ID: row.ID, BotRef: who.Bot}); err != nil && !errors.Is(err, context.Canceled) {
		log.WarnContext(ctx, "the bot's own user was not kept", "error", err)
		return false
	}
	return true
}
