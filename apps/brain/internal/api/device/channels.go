package device

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// ChannelStore is the store listing a person's app channels needs.
type ChannelStore interface {
	ListDeviceChannels(ctx context.Context, userID uuid.UUID) ([]db.ListDeviceChannelsRow, error)
	ListDeviceBots(ctx context.Context, channelIDs []uuid.UUID) ([]db.ListDeviceBotsRow, error)
}

type channelsHandler struct {
	logger *slog.Logger
	store  ChannelStore
}

// NewChannels is what the page that links a device asks first, as the person
// signed in to it: which of their teams have the app.
func NewChannels(logger *slog.Logger, s ChannelStore) *api.Router {
	h := &channelsHandler{logger: logger, store: s}

	r := api.NewRouter("/me")
	r.Get("/device-channels", h.list)
	return r
}

// list is the app channels of the caller's teams, with whom they may call on
// each. A person is in few teams, and a team has one, so it is one page.
func (h *channelsHandler) list(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)
	rows, err := h.store.ListDeviceChannels(r.Context(), u.ID)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list a person's app channels", err)
		return
	}
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	bots := map[uuid.UUID][]bot{}
	if len(ids) > 0 {
		answering, err := h.store.ListDeviceBots(r.Context(), ids)
		if err != nil {
			api.Fail(w, h.logger, u, "failed to list who answers on app channels", err)
			return
		}
		for _, b := range answering {
			bots[b.Bot.ChannelID] = append(bots[b.Bot.ChannelID], viewBot(b))
		}
	}
	out := channels{Items: make([]channel, len(rows))}
	for i, row := range rows {
		out.Items[i] = channel{
			ID: row.ID, Name: row.Name, Team: team{ID: row.TeamID, Name: row.TeamName},
			MayLink: row.MayLink, Bots: append([]bot{}, bots[row.ID]...),
		}
	}
	api.WriteJSON(w, h.logger, http.StatusOK, out)
}
