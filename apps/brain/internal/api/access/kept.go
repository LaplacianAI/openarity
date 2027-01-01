package access

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Settings is what changing who can use what takes, and changing a server
// kept to admins.
const Settings = authz.Action("team:settings")

// KeptStore reads the servers a team keeps to its admins.
type KeptStore interface {
	ListAdminsServers(ctx context.Context, teamID uuid.UUID) ([]db.ListAdminsServersRow, error)
}

// Kept is a team's servers that are, or have a tool that is, its admins'
// alone, and the secrets that reach them. Whoever holds tool:write may edit
// servers, and could otherwise point one of these at a place of their own,
// or reach it with its secret from a server of theirs.
type Kept struct {
	servers map[uuid.UUID]string
	secrets map[string]string // a secret's path, by the server it reaches
}

// KeptOf reads them.
func KeptOf(ctx context.Context, s KeptStore, team uuid.UUID) (Kept, error) {
	rows, err := s.ListAdminsServers(ctx, team)
	if err != nil {
		return Kept{}, fmt.Errorf("reading the servers kept to admins: %w", err)
	}
	k := Kept{servers: map[uuid.UUID]string{}, secrets: map[string]string{}}
	for _, r := range rows {
		k.servers[r.ID] = r.Name
		refs, err := Refs(r.AuthSecretRef, r.OauthClientSecretRef, r.Env)
		if err != nil {
			return Kept{}, fmt.Errorf("reading what reaches %s: %w", r.Name, err)
		}
		for _, ref := range refs {
			k.secrets[pathOf(ref)] = r.Name
		}
	}
	return k, nil
}

// Refs is every secret a server names: its token, its OAuth client's, and
// each of its command's environment.
func Refs(token, client *string, env []byte) ([]string, error) {
	var out []string
	for _, ref := range []*string{token, client} {
		if ref != nil {
			out = append(out, *ref)
		}
	}
	if len(env) == 0 {
		return out, nil
	}
	named := map[string]string{}
	if err := json.Unmarshal(env, &named); err != nil {
		return nil, err
	}
	for _, ref := range named {
		out = append(out, ref)
	}
	return out, nil
}

// pathOf is a reference's secret, without the key in it: a secret is written
// whole, and another key of it may be the same account's.
func pathOf(ref string) string {
	path, _, _ := strings.Cut(ref, "#")
	return path
}

// Why is why someone without Settings may not change a server, uuid.Nil for
// a new one, or have one name these secrets; "" when they may.
func (k Kept) Why(server uuid.UUID, refs ...string) string {
	if name, ok := k.servers[server]; ok {
		return fmt.Sprintf("%s is kept to admins, or one of its tools is, so changing it takes %s", name, Settings)
	}
	for _, ref := range refs {
		if name, ok := k.secrets[pathOf(ref)]; ok {
			return fmt.Sprintf("that secret reaches %s, which is kept to admins, so using it takes %s", name, Settings)
		}
	}
	return ""
}

// A Guard refuses a change of what a team keeps to its admins to anyone else,
// for every route that can make one.
type Guard struct {
	logger *slog.Logger
	store  KeptStore
	authz  api.Authorizer
}

func NewGuard(logger *slog.Logger, s KeptStore, a api.Authorizer) Guard {
	return Guard{logger: logger, store: s, authz: a}
}

// Refused answers the caller and is true when they may not make the change.
func (g Guard) Refused(w http.ResponseWriter, r *http.Request, team, server uuid.UUID, refs ...string) bool {
	u := api.Caller(r)
	kept, err := KeptOf(r.Context(), g.store, team)
	if err != nil {
		api.Fail(w, g.logger, u, "failed to check whose the server is to change", err)
		return true
	}
	why := kept.Why(server, refs...)
	if why == "" || api.Can(r, g.logger, g.authz, u, team, Settings) {
		return false
	}
	http.Error(w, why, http.StatusForbidden)
	return true
}
