package access

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/access"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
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

// UserStore reads who someone is.
type UserStore interface {
	GetUser(ctx context.Context, id uuid.UUID) (db.User, error)
}

// WhyNot is access.WhyNot for a person with no request here to ask the
// permissions of, one who began a sign-in that another request ends: a super
// admin the environment names is one as well, which the database does not know.
func (g Guard) WhyNot(ctx context.Context, s interface {
	access.KeptStore
	access.Store
	UserStore
}, team, person, server uuid.UUID,
) (string, error) {
	why, err := access.WhyNot(ctx, s, team, &person, server)
	if err != nil || why == "" {
		return "", err
	}
	u, err := s.GetUser(ctx, person)
	if err != nil {
		return "", fmt.Errorf("reading who %s is: %w", person, err)
	}
	if g.authz.IsSuperAdmin(&auth.User{ID: u.ID, Subject: u.Subject, SuperAdmin: u.IsSuperAdmin}) {
		return "", nil
	}
	return why, nil
}
