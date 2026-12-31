package device

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers"
)

// maxFindKey is the longest key that a device may say a find under.
const maxFindKey = 100

// watched is one that this device is to look for.
type watched struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Agent        string    `json:"agent"`
	Source       string    `json:"source"`
	Place        string    `json:"place"`
	Objective    string    `json:"objective"`
	EverySeconds int32     `json:"every_seconds"`
	Once         bool      `json:"once"`
	Paused       bool      `json:"paused"`
	// Why is the reason that it is paused for, and ReadyAt when a find begins
	// something again; null is at once.
	Why     *string    `json:"paused_reason"`
	ReadyAt *time.Time `json:"ready_at"`
}

type foundRequest struct {
	// Key names what was found, so that the same said again begins nothing.
	Key string `json:"key"`
	// What is what was found, in the device's words, and Computer the leave of
	// its person for the run to work it.
	What     string    `json:"what"`
	Computer *computer `json:"computer"`
}

// watchers lists what this device looks for, on one page: they are few.
func (h *handler) watchers(w http.ResponseWriter, r *http.Request, s speaker) {
	rows, err := h.times.DeviceWatchers(r.Context(), s.Device.ID)
	if err != nil {
		h.fail(w, r, "failed to list a device's watchers", err)
		return
	}
	out := make([]watched, len(rows))
	for i, row := range rows {
		out[i] = watched{
			ID: row.ID, Name: row.Name, Agent: row.AgentName, Source: row.Source, Place: row.Place, Objective: row.Objective,
			EverySeconds: row.EverySeconds, Once: row.Once, Paused: row.Status == triggers.Paused, Why: row.PausedReason, ReadyAt: triggers.ReadyAt(row),
		}
	}
	api.WriteJSON(w, h.logger, http.StatusOK, api.Page[watched]{Items: out})
}

// found is this device saying that it found what one of them looks for.
func (h *handler) found(w http.ResponseWriter, r *http.Request, s speaker) {
	id, err := uuid.Parse(r.PathValue("watcher"))
	if err != nil {
		http.Error(w, "watcher must be a uuid", http.StatusBadRequest)
		return
	}
	var req foundRequest
	if !api.DecodeJSONWithin(w, r, &req, maxAnswer) {
		return
	}
	switch c := req.Computer; {
	case req.Key == "" || len(req.Key) > maxFindKey || strings.ContainsRune(req.Key, 0):
		http.Error(w, "key names what was found, in at most 100 bytes", http.StatusBadRequest)
		return
	case strings.TrimSpace(req.What) == "" || len(req.What) > triggers.MaxFound || strings.ContainsRune(req.What, 0):
		http.Error(w, "what says what was found, in at most 4 KiB, with no NUL character", http.StatusBadRequest)
		return
	case c == nil:
		http.Error(w, "computer is needed: without leave to work this device there is nothing to begin", http.StatusBadRequest)
		return
	case badScreen(&c.Screen):
		http.Error(w, screenRule, http.StatusBadRequest)
		return
	case badPicture(c.Picture, &c.Screen):
		http.Error(w, pictureRule, http.StatusBadRequest)
		return
	}
	got, err := h.times.ItFound(r.Context(), triggers.DeviceFind{
		Team: s.Device.TeamID, Device: s.Device.ID, Watcher: id, Key: req.Key, What: req.What, Screen: req.Computer.Screen, Picture: orNone(req.Computer.Picture),
	})
	if err != nil {
		h.notBegun(w, r, err)
		return
	}
	h.writeBegun(w, got)
}

// pausesWatcher is their person pausing one here, or having it look again.
func (h *handler) pausesWatcher(w http.ResponseWriter, r *http.Request, s speaker) {
	h.switches(w, r, s, "watcher", h.times.SwitchWatcherOnDevice)
}
