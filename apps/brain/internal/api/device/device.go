// Package device is what a linked computer may do: take its key, say
// something as its person, follow their chat, answer what an agent asks them
// and stop what is at work there. Its routes are mounted beside the guarded
// API, not behind it: they take a device's key and nothing else does, so a
// key that is stolen opens one person's own chat, until it is signed out.
//
// A person links a device, and signs one out, through their team's channel:
// internal/api/channels.
package device

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/approvals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

type Store interface {
	ClaimDevice(ctx context.Context, arg db.ClaimDeviceParams) (db.ClaimDeviceRow, error)
	DeviceByKey(ctx context.Context, keyHash []byte) (db.DeviceByKeyRow, error)
	SignedOutDevice(ctx context.Context, keyHash []byte) (db.SignedOutDeviceRow, error)
	SeeDevice(ctx context.Context, id uuid.UUID) error
	SignOutDevice(ctx context.Context, arg db.MarkDeviceSignedOutParams) (db.Device, error)
	StopSignedOutDevice(ctx context.Context, device uuid.UUID) error

	ListDeviceBots(ctx context.Context, channelIDs []uuid.UUID) ([]db.ListDeviceBotsRow, error)
	DeviceChat(ctx context.Context, arg db.DeviceChatParams) (db.DeviceChatRow, error)
	GetMessageByExternalID(ctx context.Context, arg db.GetMessageByExternalIDParams) (db.Message, error)
	StillAnswering(ctx context.Context, arg db.StillAnsweringParams) (bool, error)
	ListRunsUnderWay(ctx context.Context, arg db.ListRunsUnderWayParams) ([]db.ListRunsUnderWayRow, error)
	DeviceTalksWith(ctx context.Context, sessionID uuid.UUID) (uuid.UUID, error)
	DeviceMessageAsked(ctx context.Context, messageID uuid.UUID) (uuid.UUID, error)

	DeviceApproval(ctx context.Context, arg db.DeviceApprovalParams) (db.DeviceApprovalRow, error)
	MemberMay(ctx context.Context, arg db.MemberMayParams) (bool, error)
	DeviceRun(ctx context.Context, arg db.DeviceRunParams) (uuid.UUID, error)
	RequestRunCancel(ctx context.Context, id uuid.UUID) (db.Run, error)
	StopBehind(ctx context.Context, arg db.StopBehindParams) (int32, error)

	RunUnasked(ctx context.Context, runID uuid.UUID) (bool, error)
	AnswerLook(ctx context.Context, arg db.AnswerLookParams) (uuid.UUID, error)
	LookAnswered(ctx context.Context, arg db.LookAnsweredParams) (bool, error)
}

// Deliverer is the inbox every message goes to, as the dashboard's do.
type Deliverer interface {
	DeliverOne(ctx context.Context, ch gateway.Channel, m gateway.Delivery) (gateway.Delivered, error)
}

// Chats reads a conversation as the dashboard's stream of it does
// (sessions.LogOf).
type Chats func(session uuid.UUID) stream.Log

type handler struct {
	logger  *slog.Logger
	store   Store
	inbox   Deliverer
	decider approvals.Decider
	chats   Chats
	times   Triggers
	// answering and quiet are how often a chat is read, and check how often
	// its device is looked up: answerPoll, quietPoll and checkEvery, unless a
	// test shortens them.
	answering, quiet, check time.Duration

	mu   sync.Mutex
	open map[uuid.UUID]int // the streams each device has open here
}

// maxAppVersion is the longest version an app may say it is; the table holds
// the same (devices_app_version_length).
const maxAppVersion = 40

// New is the routes a device's key opens.
func New(logger *slog.Logger, s Store, inbox Deliverer, decider approvals.Decider, chats Chats, times Triggers) *api.Router {
	return newHandler(logger, s, inbox, decider, chats, times).routes()
}

func newHandler(logger *slog.Logger, s Store, inbox Deliverer, decider approvals.Decider, chats Chats, times Triggers) *handler {
	return &handler{
		logger: logger, store: s, inbox: inbox, decider: decider, chats: chats, times: times,
		answering: answerPoll, quiet: quietPoll, check: checkEvery, open: map[uuid.UUID]int{},
	}
}

func (h *handler) routes() *api.Router {
	r := api.NewPublicRouter("/device")
	r.Post("/claim", h.claim)
	r.Get("", h.linked(h.get))
	r.Delete("", h.linked(h.signOut))
	r.Post("/say", h.linked(h.streaming(h.say)))
	r.Post("/approvals/{approvalID}", h.linked(h.streaming(h.decide)))
	r.Post("/stop", h.linked(h.stop))
	r.Post("/looks/{look}", h.linked(h.look))
	r.Get("/schedules", h.linked(h.schedules))
	r.Post("/schedules/{schedule}/due", h.linked(h.due))
	r.Put("/schedules/{schedule}/paused", h.linked(h.pauses))
	r.Get("/watchers", h.linked(h.watchers))
	r.Post("/watchers/{watcher}/found", h.linked(h.found))
	r.Put("/watchers/{watcher}/paused", h.linked(h.pausesWatcher))
	r.Get("/events", h.linked(h.streaming(h.events)))
	return r
}

// speaker is the device a request came from, as its key says: whose it is,
// in which team, on which channel. No route takes any of the three from the
// request, so there is nothing in one to change to reach someone else.
type speaker struct{ db.DeviceByKeyRow }

// person is who speaks, as they are named to themself. In their chat they go
// by PersonName, which is never an address.
func (s speaker) person() string {
	if s.Email != nil && *s.Email != "" {
		return *s.Email
	}
	return s.Subject
}

// linked runs next for a request that carries the key of a linked device. A
// signed-out one's is told when, and by whom; anything else gets one answer,
// whatever was wrong with it.
func (h *handler) linked(next func(http.ResponseWriter, *http.Request, speaker)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hash, ok := keyOf(r)
		if !ok {
			notLinked(w)
			return
		}
		row, err := h.store.DeviceByKey(r.Context(), hash)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			h.refuse(w, r, hash)
			return
		case err != nil:
			h.fail(w, r, "failed to read a device's key", err)
			return
		}
		h.see(r.Context(), row)
		next(w, r, speaker{row})
	}
}

// keyOf is the hash of the key a request carries, if it has one of a
// device's form: a person's token, which never does, asks the store nothing.
func keyOf(r *http.Request) ([]byte, bool) {
	scheme, key, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return nil, false
	}
	return auth.HashDeviceSecret(auth.DeviceKey, key)
}

func (h *handler) refuse(w http.ResponseWriter, r *http.Request, keyHash []byte) {
	row, err := h.store.SignedOutDevice(r.Context(), keyHash)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		notLinked(w)
	case err != nil:
		h.fail(w, r, "failed to read a signed-out device", err)
	default:
		challenge(w)
		api.WriteJSON(w, h.logger, http.StatusUnauthorized, signedOut{SignedOutAt: row.SignedOutAt, SignedOutBy: row.SignedOutBy})
	}
}

func notLinked(w http.ResponseWriter) {
	challenge(w)
	http.Error(w, "this device is not linked", http.StatusUnauthorized)
}

func challenge(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="openarity device"`)
}

// see marks a device as seen, at most once a minute. What it asked is
// answered whether or not that is written.
func (h *handler) see(ctx context.Context, row db.DeviceByKeyRow) {
	if !row.Stale {
		return
	}
	if err := h.store.SeeDevice(ctx, row.Device.ID); err != nil {
		h.logger.WarnContext(ctx, "a device was not marked as seen", "device_id", row.Device.ID, "error", err)
	}
}

func (h *handler) fail(w http.ResponseWriter, r *http.Request, msg string, err error) {
	h.logger.ErrorContext(r.Context(), msg, "error", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

// claim gives a device its key, for the pass its person's browser handed it
// and the secret behind its challenge. Every refusal is the same: which of
// the two was wrong, or late, is nobody's to learn here.
func (h *handler) claim(w http.ResponseWriter, r *http.Request) {
	var req claimRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	if strings.ContainsRune(req.AppVersion, 0) || utf8.RuneCountInString(req.AppVersion) > maxAppVersion {
		http.Error(w, "app_version must be at most 40 characters", http.StatusBadRequest)
		return
	}
	pass, isPass := auth.HashDeviceSecret(auth.DevicePass, req.Pass)
	behind, isSecret := auth.ChallengeOf(req.Verifier)
	if !isPass || !isSecret {
		notClaimed(w)
		return
	}
	key, hash := auth.NewDeviceSecret(auth.DeviceKey)
	d, err := h.store.ClaimDevice(r.Context(), db.ClaimDeviceParams{
		PassHash: pass, Challenge: behind, KeyHash: hash, AppVersion: req.AppVersion,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		notClaimed(w)
		return
	}
	if err != nil {
		h.fail(w, r, "failed to claim a device", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	api.WriteJSON(w, h.logger, http.StatusOK, claimed{ID: d.ID, Name: d.Name, Team: d.TeamName, Key: key})
}

func notClaimed(w http.ResponseWriter) {
	http.Error(w, "this pass links nothing now: link the device again", http.StatusUnauthorized)
}

// get is what a device is told of itself.
func (h *handler) get(w http.ResponseWriter, r *http.Request, s speaker) {
	rows, err := h.store.ListDeviceBots(r.Context(), []uuid.UUID{s.Device.ChannelID})
	if err != nil {
		h.fail(w, r, "failed to list who answers on a device", err)
		return
	}
	bots := make([]bot, len(rows))
	for i, row := range rows {
		bots[i] = viewBot(row)
	}
	api.WriteJSON(w, h.logger, http.StatusOK, self{
		ID: s.Device.ID, Name: s.Device.Name, Person: s.person(),
		Team: team{ID: s.Device.TeamID, Name: s.TeamName}, Bots: bots,
	})
}

// signOut is a device giving its key up, as its person signing it out does.
func (h *handler) signOut(w http.ResponseWriter, r *http.Request, s speaker) {
	_, err := h.store.SignOutDevice(r.Context(), db.MarkDeviceSignedOutParams{
		ID: s.Device.ID, ChannelID: s.Device.ChannelID, TeamID: s.Device.TeamID, By: s.Device.UserID,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Signed out since its key was read: as asked.
	case errors.Is(err, db.ErrStopPartWay):
		h.logger.ErrorContext(r.Context(), "a device signed out, and not all it began was stopped",
			"device_id", s.Device.ID, "error", err)
	case err != nil:
		h.fail(w, r, "failed to sign a device out", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// stop ends one run at work in the person's own chat, whichever of their
// devices began it. One elsewhere is not there to stop.
func (h *handler) stop(w http.ResponseWriter, r *http.Request, s speaker) {
	var req stopRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	run, err := h.store.DeviceRun(r.Context(), db.DeviceRunParams{
		RunID: req.RunID, ChannelID: s.Device.ChannelID, UserID: s.Device.UserID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.fail(w, r, "failed to read a run to stop", err)
		return
	}
	if req.Behind != nil {
		h.stopBehind(w, r, run, *req.Behind)
		return
	}
	switch _, err := h.store.RequestRunCancel(r.Context(), run); {
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "the run has already finished", http.StatusConflict)
	case err != nil:
		h.fail(w, r, "failed to stop a run", err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

// stopBehind stops one piece of what goes on behind a run, and leaves the run.
func (h *handler) stopBehind(w http.ResponseWriter, r *http.Request, run uuid.UUID, n int32) {
	switch _, err := h.store.StopBehind(r.Context(), db.StopBehindParams{RunID: run, N: n}); {
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "that is over already, or never went on behind this run", http.StatusConflict)
	case err != nil:
		h.fail(w, r, "failed to stop what goes on behind a run", err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}
