package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

func WriteJSON(w http.ResponseWriter, logger *slog.Logger, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		logger.Error("failed to write response body", "error", err)
	}
}

// WriteBudget is the time to write an answer once it has one, given on top
// of the work a long route waits for: a discovery, an apply's.
const WriteBudget = 15 * time.Second

// ExtendWriteDeadline lets a response that takes longer than the server's
// write timeout finish within d from now, as a discovery or a large download
// does. A writer that refuses is logged, and the response may be cut; one
// that has no deadline to move (ErrNotSupported) needs none.
func ExtendWriteDeadline(w http.ResponseWriter, r *http.Request, logger *slog.Logger, d time.Duration) {
	err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		logger.WarnContext(r.Context(), "the write deadline was not moved, so the response may be cut at the server's write timeout", "path", r.URL.Path, "error", err)
	}
}
