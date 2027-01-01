package device

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers"
)

// Triggers are the schedules and the watchers on a device, which says when it is
// time, and what it found.
type Triggers interface {
	DeviceSchedules(ctx context.Context, device uuid.UUID) ([]triggers.DeviceSchedule, error)
	ItIsTime(ctx context.Context, c triggers.DeviceCall) (triggers.Begun, error)
	SwitchOnDevice(ctx context.Context, team, user, device, schedule uuid.UUID, on bool) error

	DeviceWatchers(ctx context.Context, device uuid.UUID) ([]triggers.DeviceWatcher, error)
	ItFound(ctx context.Context, f triggers.DeviceFind) (triggers.Begun, error)
	SwitchWatcherOnDevice(ctx context.Context, team, user, device, watcher uuid.UUID, on bool) error
}

// scheduled is one that is done on the device: to begin at its next time, or paused.
type scheduled struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Agent string    `json:"agent"`
	// Next is null while it is paused.
	Next   *time.Time `json:"next_at"`
	Paused bool       `json:"paused"`
}

type pausedRequest struct {
	Paused *bool `json:"paused"`
}

type dueRequest struct {
	// For is the time it says it is for: next_at as it was listed.
	For time.Time `json:"for"`
	// Computer is the leave of its person for the run to work it, with the
	// window in front there.
	Computer *computer `json:"computer"`
	// Skip is that its person does not want it this time. It comes without
	// Computer.
	Skip bool `json:"skip"`
}

// begun is the run that a time led to, or none and why.
type begun struct {
	RunID   *uuid.UUID `json:"run_id,omitempty"`
	Outcome string     `json:"outcome"`
}

// schedules lists what is done on this device. They are few, by the
// team's limit for a person, so they come as one page.
func (h *handler) schedules(w http.ResponseWriter, r *http.Request, s speaker) {
	rows, err := h.times.DeviceSchedules(r.Context(), s.Device.ID)
	if err != nil {
		h.fail(w, r, "failed to list a device's schedules", err)
		return
	}
	out := make([]scheduled, len(rows))
	for i, row := range rows {
		out[i] = scheduled{ID: row.ID, Name: row.Name, Agent: row.AgentName, Next: row.NextFireAt, Paused: row.Status == triggers.Paused}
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
	case (c == nil) != req.Skip:
		http.Error(w, "computer is needed to begin it, or skip, and not both", http.StatusBadRequest)
		return
	case c == nil:
	case badScreen(&c.Screen):
		http.Error(w, screenRule, http.StatusBadRequest)
		return
	case badPicture(c.Picture, &c.Screen):
		http.Error(w, pictureRule, http.StatusBadRequest)
		return
	}
	call := triggers.DeviceCall{Team: s.Device.TeamID, Device: s.Device.ID, Schedule: id, For: req.For, Skip: req.Skip}
	if req.Computer != nil {
		call.Screen, call.Picture = req.Computer.Screen, orNone(req.Computer.Picture)
	}
	got, err := h.times.ItIsTime(r.Context(), call)
	if err != nil {
		h.notBegun(w, r, "schedule", err)
		return
	}
	h.writeBegun(w, got)
}

func (h *handler) writeBegun(w http.ResponseWriter, got triggers.Begun) {
	out := begun{Outcome: got.Outcome}
	if got.Run != uuid.Nil {
		out.RunID = &got.Run
	}
	api.WriteJSON(w, h.logger, http.StatusOK, out)
}

// pauses is their person pausing one here, or having it go on.
func (h *handler) pauses(w http.ResponseWriter, r *http.Request, s speaker) {
	h.switches(w, r, s, "schedule", h.times.SwitchOnDevice)
}

func (h *handler) switches(w http.ResponseWriter, r *http.Request, s speaker, what string,
	to func(ctx context.Context, team, user, device, id uuid.UUID, on bool) error,
) {
	id, err := uuid.Parse(r.PathValue(what))
	if err != nil {
		http.Error(w, what+" must be a uuid", http.StatusBadRequest)
		return
	}
	var req pausedRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	if req.Paused == nil {
		http.Error(w, "paused is true or false", http.StatusBadRequest)
		return
	}
	if err := to(r.Context(), s.Device.TeamID, s.Device.UserID, s.Device.ID, id, !*req.Paused); err != nil {
		h.notBegun(w, r, what, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// notBegun says why nothing began: whether to read the list again, or to say it
// once more in a while. It says why one was not switched as well.
func (h *handler) notBegun(w http.ResponseWriter, r *http.Request, noun string, err error) {
	switch triggers.KindOf(err) { //nolint:exhaustive // it refuses in no other way
	case triggers.NotFound:
		http.Error(w, err.Error(), http.StatusNotFound)
	case triggers.Conflict:
		w.Header().Set("Retry-After", "60") // a list that says the same is asked about no sooner
		http.Error(w, err.Error(), http.StatusConflict)
	case triggers.Unavailable:
		w.Header().Set("Retry-After", "60")
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	default:
		h.fail(w, r, "failed to begin a "+noun+" on its device", err)
	}
}
