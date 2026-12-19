package api

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
)

func Fail(w http.ResponseWriter, logger *slog.Logger, u *auth.User, msg string, err error) {
	logger.Error(msg, "subject", u.Subject, "error", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

func RequireTeam(w http.ResponseWriter, r *http.Request, logger *slog.Logger) (uuid.UUID, bool) {
	id, ok := TeamFrom(r.Context())
	if !ok {
		logger.Error("route has no team — check its scope in rbac.json", "path", r.URL.Path)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return uuid.Nil, false
	}
	return id, true
}

// NameRule is what a name that is not one is refused with: names.Rule.
const NameRule = names.Rule

// Name is raw trimmed, and whether it is a name: not empty, and within the
// rule every name keeps (names.Fits). Postgres refuses a NUL in text
// outright, so letting one through would answer 500 rather than 400.
func Name(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	if name == "" || !names.Fits(name) {
		return "", false
	}
	return name, true
}
