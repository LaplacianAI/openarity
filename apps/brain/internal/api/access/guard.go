package access

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/access"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
)

// A Guard refuses a change of what a team keeps to its admins to anyone else,
// for every route that can make one.
type Guard struct {
	logger *slog.Logger
	store  access.KeptStore
	authz  api.Authorizer
}

func NewGuard(logger *slog.Logger, s access.KeptStore, a api.Authorizer) Guard {
	return Guard{logger: logger, store: s, authz: a}
}

// Refused answers the caller and is true when they may not make the change.
func (g Guard) Refused(w http.ResponseWriter, r *http.Request, team, server uuid.UUID, refs ...string) bool {
	u := api.Caller(r)
	kept, err := access.KeptOf(r.Context(), g.store, team)
	if err != nil {
		api.Fail(w, g.logger, u, "failed to check whose the server is to change", err)
		return true
	}
	why := kept.Why(server, refs...)
	if why == "" || api.Can(r, g.logger, g.authz, u, team, access.Settings) {
		return false
	}
	http.Error(w, why, http.StatusForbidden)
	return true
}
