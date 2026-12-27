package whoami

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

type whoamiResponse struct {
	ID      uuid.UUID `json:"id"`
	Kind    string    `json:"kind"`
	Issuer  string    `json:"issuer,omitempty"`
	Subject string    `json:"subject"`
	Email   *string   `json:"email,omitempty"`
	// Name is what agents and teams call them, absent for one with none, and
	// NameChosen whether they set it themselves.
	Name       *string      `json:"name,omitempty"`
	NameChosen bool         `json:"name_chosen"`
	Teams      []whoamiTeam `json:"teams"`
}

type whoamiTeam struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Role string    `json:"role"`
}

// updateRequest is what the caller changes about themselves. Name is raw so a
// null, which goes back to the sign-in's name, is told from a missing key.
type updateRequest struct {
	Name json.RawMessage `json:"name"`
}

// Store keeps the name an account is called by.
type Store interface {
	SetUserName(ctx context.Context, arg db.SetUserNameParams) (int64, error)
}

type handler struct {
	logger *slog.Logger
	store  Store
}

func New(logger *slog.Logger, store Store) *api.Router {
	h := &handler{logger: logger, store: store}

	r := api.NewRouter("/whoami")
	r.Get("", h.whoami)
	r.Patch("", h.update)
	return r
}

// caller is who the request is from, and false once it has answered that
// nobody is known.
func (h *handler) caller(w http.ResponseWriter, r *http.Request) (*auth.Principal, *auth.User, bool) {
	p, okPrincipal := auth.PrincipalFrom(r.Context())
	u, okUser := auth.UserFrom(r.Context())
	if !okPrincipal || !okUser {
		h.logger.Error("whoami ran without a principal or user — check the middleware order")
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return nil, nil, false
	}
	return p, u, true
}

func (h *handler) whoami(w http.ResponseWriter, r *http.Request) {
	if p, u, ok := h.caller(w, r); ok {
		h.write(w, p, u)
	}
}

// update sets the caller's own name, and nobody else's: there is no id to give
// it. Null goes back to the one their sign-in gives: the token's, and none
// until one that has it when this one leaves it out.
func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	p, u, ok := h.caller(w, r)
	if !ok {
		return
	}
	var req updateRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	if req.Name == nil {
		http.Error(w, "name is required: a name, or null to go back to the one your sign-in gives", http.StatusBadRequest)
		return
	}
	var given *string
	if err := json.Unmarshal(req.Name, &given); err != nil {
		http.Error(w, "name must be text or null", http.StatusBadRequest)
		return
	}

	// Not theirs to clear: the name they have is their sign-in's, which this
	// token may leave out.
	if given == nil && !u.NameChosen {
		h.write(w, p, u)
		return
	}

	var name string
	if given == nil {
		name = names.AccountName(p.Name, p.Subject)
	} else {
		var why string
		if name, why = chosenName(*given, u.Subject); why != "" {
			http.Error(w, why, http.StatusBadRequest)
			return
		}
	}

	arg := db.SetUserNameParams{ID: u.ID, Chosen: given != nil}
	if name != "" {
		arg.Name = &name
	}
	switch n, err := h.store.SetUserName(r.Context(), arg); {
	case err != nil:
		api.Fail(w, h.logger, u, "failed to set the caller's name", err)
		return
	case n == 0:
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	now := *u
	now.Name, now.NameChosen = arg.Name, arg.Chosen
	h.write(w, p, &now)
}

// chosenName is a name as it is kept, or why it cannot be one. A sign-in's
// name is cut to fit; someone writing their own is told instead.
func chosenName(raw, subject string) (name, why string) {
	whole := names.Name(raw)
	switch {
	case names.HoldsEmail(whole):
		return "", "that holds an email address, and agents never call anyone by one: write a name"
	case utf8.RuneCountInString(whole) > names.PersonMax:
		return "", fmt.Sprintf("a name is at most %d characters", names.PersonMax)
	case names.CleanName(raw) == "":
		return "", "write a name, or send null (`oa whoami name --clear`) to go back to the one your sign-in gives"
	}
	if name = names.AccountName(raw, subject); name == "" {
		return "", "that is a number or a sign-in id, and agents never call anyone by one: write a name"
	}
	return name, ""
}

func (h *handler) write(w http.ResponseWriter, p *auth.Principal, u *auth.User) {
	teams := make([]whoamiTeam, len(u.Teams))
	for i, m := range u.Teams {
		teams[i] = whoamiTeam{ID: m.TeamID, Name: m.Name, Role: m.Role}
	}

	api.WriteJSON(w, h.logger, http.StatusOK, whoamiResponse{
		ID:         u.ID,
		Kind:       string(p.Kind),
		Issuer:     u.Issuer,
		Subject:    u.Subject,
		Email:      u.Email,
		Name:       u.Name,
		NameChosen: u.NameChosen,
		Teams:      teams,
	})
}
