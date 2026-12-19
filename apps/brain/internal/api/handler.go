package api

import (
	"log/slog"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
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

// MaxNameChars is the longest name a team, channel or bot may have, counted in
// characters as the spec's maxLength counts them, not in bytes.
const MaxNameChars = 200

// NameRule is what a name that is not one is refused with.
const NameRule = "name must be between 1 and 200 characters, with no control characters"

// Name is raw trimmed, and whether it is a name: 1 to MaxNameChars characters
// of valid UTF-8 with no control character. Postgres refuses a NUL in text
// outright, so letting one through would answer 500 rather than 400.
func Name(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxNameChars {
		return "", false
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", false
	}
	return name, true
}
