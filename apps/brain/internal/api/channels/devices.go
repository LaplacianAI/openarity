package channels

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	// oneDeviceChannel is the key that holds a team to one app channel.
	oneDeviceChannel = "channels_team_device_key"

	// passLife is how long a pass may wait to be claimed: the browser hands
	// it to the app on the same computer, at once.
	passLife = time.Minute
	// maxDevices is the most devices one person has linked on a channel. Two
	// linked in the same moment may both pass it; it is a bound, not a quota.
	maxDevices = 20

	statusLinked    = "linked"
	statusSignedOut = "signed_out"

	writeChannels = authz.Action("channel:write")
)

var (
	platforms      = []string{"macos", "windows", "linux", "ios", "android"}
	deviceStatuses = []string{statusLinked, statusSignedOut}
)

// DeviceStore is the store the devices of the team's app channel need.
type DeviceStore interface {
	CreateDevice(ctx context.Context, arg db.CreateDeviceParams) (db.Device, error)
	CountLinkedDevices(ctx context.Context, arg db.CountLinkedDevicesParams) (int64, error)
	ListDevices(ctx context.Context, arg db.ListDevicesParams) ([]db.ListDevicesRow, error)
	SignOutDevice(ctx context.Context, arg db.MarkDeviceSignedOutParams) (db.Device, error)
}

// linkRequest is what the app sent the browser: the computer's name, its
// system, and the challenge its claim must answer.
type linkRequest struct {
	Name      string `json:"name"`
	Platform  string `json:"platform"`
	Challenge string `json:"challenge"`
}

// linking is a device waiting to be claimed. Pass is shown this once.
type linking struct {
	ID        uuid.UUID `json:"id"`
	Pass      string    `json:"pass"`
	ExpiresAt time.Time `json:"expires_at"`
}

// deviceView is one device of the channel, as the API shows it.
type deviceView struct {
	ID          uuid.UUID   `json:"id"`
	Name        string      `json:"name"`
	Platform    string      `json:"platform"`
	AppVersion  string      `json:"app_version"`
	Owner       deviceOwner `json:"owner"`
	Status      string      `json:"status"`
	LinkedAt    time.Time   `json:"linked_at"`
	LastSeenAt  time.Time   `json:"last_seen_at"`
	SignedOutAt *time.Time  `json:"signed_out_at"`
	// SignedOutBy is who signed it out, by name. Null while it is linked, and
	// for one signed out because its owner left the team.
	SignedOutBy *string `json:"signed_out_by"`
}

type deviceOwner struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
	Email  *string   `json:"email"`
}

type deviceCursor struct {
	LinkedAt time.Time `json:"l"`
	ID       uuid.UUID `json:"i"`
}

func (h *handler) routeDevices(r *api.Router) {
	devices := "/{id}/channels/{channelID}/devices"
	r.Get(devices, h.listDevices)
	r.Post(devices, h.linkDevice)
	r.Delete(devices+"/{deviceID}", h.signOutDevice)
}

// linkDevice is a person linking the computer they are at: a device waiting
// to be claimed, and the pass that claims it. The app claims it with the
// secret behind the challenge, so the pass alone, which goes through the
// browser, opens nothing.
func (h *handler) linkDevice(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)
	ch, ok := h.channelInTeam(w, r)
	if !ok {
		return
	}
	if ch.Provider != db.DeviceProvider {
		http.Error(w, "a device links to the team's app channel; this one is "+ch.Provider, http.StatusConflict)
		return
	}
	// A device speaks as its owner, in the team: a super admin who is in no
	// team has no one to speak as here.
	if _, member := u.RoleIn(ch.TeamID); !member {
		http.Error(w, "only a member of the team links a device to it", http.StatusForbidden)
		return
	}
	var req linkRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	name, ok := api.Name(req.Name)
	if !ok {
		http.Error(w, api.NameRule, http.StatusBadRequest)
		return
	}
	if !slices.Contains(platforms, req.Platform) {
		http.Error(w, "platform must be one of "+strings.Join(platforms, ", "), http.StatusBadRequest)
		return
	}
	challenge, ok := auth.ParseChallenge(req.Challenge)
	if !ok {
		http.Error(w, "challenge must be the SHA-256 of the app's secret, in base64url with no padding", http.StatusBadRequest)
		return
	}

	n, err := h.store.CountLinkedDevices(r.Context(), db.CountLinkedDevicesParams{ChannelID: ch.ID, UserID: u.ID})
	if err != nil {
		api.Fail(w, h.logger, u, "failed to count a person's devices", err)
		return
	}
	if n >= maxDevices {
		http.Error(w, "you have "+strconv.Itoa(maxDevices)+" devices linked here; sign one out first", http.StatusConflict)
		return
	}

	pass, hash := auth.NewDeviceSecret(auth.DevicePass)
	d, err := h.store.CreateDevice(r.Context(), db.CreateDeviceParams{
		TeamID: ch.TeamID, ChannelID: ch.ID, UserID: u.ID, Name: name, Platform: req.Platform,
		PassHash: hash, Challenge: challenge, PassSeconds: passLife.Seconds(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// The channel went since it was read.
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to link a device", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	api.WriteJSON(w, h.logger, http.StatusCreated, linking{ID: d.ID, Pass: pass, ExpiresAt: *d.PassExpiresAt})
}

// listDevices is the channel's devices: everyone's for who may change the
// channel, and to anyone else their own.
func (h *handler) listDevices(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)
	ch, ok := h.channelInTeam(w, r)
	if !ok {
		return
	}
	limit, ok := api.Limit(w, r)
	if !ok {
		return
	}
	q, ok := api.Query(w, r)
	if !ok {
		return
	}
	statuses, ok := api.OneOf(w, r, "status", deviceStatuses)
	if !ok {
		return
	}
	params := db.ListDevicesParams{
		ChannelID: ch.ID, TeamID: ch.TeamID, Statuses: nonNil(statuses), Q: q, PageSize: limit + 1,
	}
	if !api.Can(r, h.logger, h.authz, u, ch.TeamID, writeChannels) {
		params.Owner = &u.ID
	}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		var c deviceCursor
		if !api.DecodeCursor(w, raw, &c) {
			return
		}
		params.UseCursor, params.AfterLinkedAt, params.AfterID = true, c.LinkedAt, c.ID
	}

	rows, err := h.store.ListDevices(r.Context(), params)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list devices", err)
		return
	}
	page, err := api.MapPage(rows, limit,
		func(row db.ListDevicesRow) any {
			return deviceCursor{LinkedAt: *row.Device.LinkedAt, ID: row.Device.ID}
		}, viewDevice)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to page devices", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, page)
}

func viewDevice(row db.ListDevicesRow) deviceView {
	d := row.Device
	out := deviceView{
		ID: d.ID, Name: d.Name, Platform: d.Platform, AppVersion: d.AppVersion, Status: statusLinked,
		Owner:    deviceOwner{UserID: d.UserID, Name: row.OwnerName, Email: row.OwnerEmail},
		LinkedAt: *d.LinkedAt, LastSeenAt: *d.LastSeenAt, SignedOutAt: d.SignedOutAt,
	}
	if d.SignedOutAt != nil {
		out.Status = statusSignedOut
		if row.SignedOutBy != "" {
			out.SignedOutBy = &row.SignedOutBy
		}
	}
	return out
}

// signOutDevice makes a device's key no one's and stops what was begun on
// it. Its owner may, and who may change the channel; to anyone else it is not
// there.
func (h *handler) signOutDevice(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)
	ch, ok := h.channelInTeam(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("deviceID"))
	if err != nil {
		http.Error(w, "device id must be a uuid", http.StatusBadRequest)
		return
	}
	d, err := h.store.SignOutDevice(r.Context(), db.MarkDeviceSignedOutParams{
		ID: id, ChannelID: ch.ID, TeamID: ch.TeamID, By: u.ID,
		AnyOwner: api.Can(r, h.logger, h.authz, u, ch.TeamID, writeChannels),
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "not found", http.StatusNotFound)
		return
	case err != nil && d.ID == uuid.Nil:
		api.Fail(w, h.logger, u, "failed to sign a device out", err)
		return
	case err != nil:
		// Signed out all the same: what goes on is a run or two, which its
		// person sees in the chat.
		h.logger.ErrorContext(r.Context(), "a device was signed out, and not all it began was stopped",
			"device_id", d.ID, "error", err)
	}
	w.WriteHeader(http.StatusNoContent)
}
