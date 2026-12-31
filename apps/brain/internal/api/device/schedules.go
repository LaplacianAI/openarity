package device

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers"
)

// Schedules are the ones done on a device, which says when it is time.
type Schedules interface {
	DeviceSchedules(ctx context.Context, device uuid.UUID) ([]triggers.DeviceSchedule, error)
	ItIsTime(ctx context.Context, c triggers.DeviceCall) (triggers.Begun, error)
}

// scheduled is one that the device is to begin, at its next time.
type scheduled struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Agent string    `json:"agent"`
	Next  time.Time `json:"next_at"`
}

type dueRequest struct {
	// For is the time it says it is for: next_at as it was listed.
	For time.Time `json:"for"`
	// Computer is the leave of its person for the run to work it, with the
	// window in front there.
	Computer *computer `json:"computer"`
}

// begun is the run that a time led to, or none and why.
type begun struct {
	RunID   *uuid.UUID `json:"run_id,omitempty"`
	Outcome string     `json:"outcome"`
}

// schedules lists what this device keeps the time of. They are few, by the
// team's limit for a person, so they come as one page.
func (h *handler) schedules(w http.ResponseWriter, r *http.Request, s speaker) {
	rows, err := h.times.DeviceSchedules(r.Context(), s.Device.ID)
	if err != nil {
		h.fail(w, r, "failed to list a device's schedules", err)
		return
	}
	out := make([]scheduled, len(rows))
	for i, row := range rows {
		out[i] = scheduled{ID: row.ID, Name: row.Name, Agent: row.AgentName, Next: row.NextFireAt}
	}
	api.WriteJSON(w, h.logger, http.StatusOK, api.Page[scheduled]{Items: out})
}

// due is this device saying that it is time for one of them.
func (h *handler) due(w http.ResponseWriter, r *http.Request, s speaker) {
	id, err := uuid.Parse(r.PathValue("schedule"))
	if err != nil {
		http.Error(w, "schedule must be a uuid", http.StatusBadRequest)
		return
	}
	var req dueRequest
	if !api.DecodeJSONWithin(w, r, &req, maxAnswer) {
		return
	}
	switch c := req.Computer; {
	case req.For.IsZero():
		http.Error(w, "for is the time it is for, as the list has it", http.StatusBadRequest)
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
	got, err := h.times.ItIsTime(r.Context(), triggers.DeviceCall{
		Team: s.Device.TeamID, Device: s.Device.ID, Schedule: id, For: req.For, Screen: req.Computer.Screen, Picture: orNone(req.Computer.Picture),
	})
	if err != nil {
		h.notBegun(w, r, err)
		return
	}
	out := begun{Outcome: got.Outcome}
	if got.Run != uuid.Nil {
		out.RunID = &got.Run
	}
	api.WriteJSON(w, h.logger, http.StatusOK, out)
}

// notBegun says why nothing began: whether to read the list again, or to say it
// once more in a while.
func (h *handler) notBegun(w http.ResponseWriter, r *http.Request, err error) {
	switch triggers.KindOf(err) { //nolint:exhaustive // it refuses in no other way
	case triggers.NotFound:
		http.Error(w, err.Error(), http.StatusNotFound)
	case triggers.Conflict:
		http.Error(w, err.Error(), http.StatusConflict)
	case triggers.Unavailable:
		w.Header().Set("Retry-After", "60")
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	default:
		h.fail(w, r, "failed to begin a schedule on its device", err)
	}
}
