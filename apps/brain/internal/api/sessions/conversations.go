package sessions

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/objects"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// Deliverer is the inbox the webhooks deliver to: what a person types on the
// dashboard is a message on its channel, stored and answered the same way.
type Deliverer interface {
	DeliverOne(ctx context.Context, ch gateway.Channel, m gateway.Delivery) (gateway.Delivered, error)
}

// Files stores what a person sends with a message, as the webhooks' files are
// stored: its type read from its bytes, its key reserved before it is written.
type Files interface {
	Store(ctx context.Context, teamID uuid.UUID, filename string, body []byte) (gateway.Stored, error)
}

const (
	// maxSaid is the most a message may say, in bytes: what a run may be asked.
	maxSaid = 100 << 10
	// maxFiles is the most files one message may carry, and maxUpload the
	// most a message with files may be in all.
	maxFiles  = 8
	maxUpload = maxFiles*objects.MaxAttachment + 1<<20
	// maxSurfaceRef is the longest surface ref: a run's id, a colon and its
	// event's number.
	maxSurfaceRef = 64
)

// keyPattern is the key a client sends a message under, so a retry of the
// same send is stored once.
var keyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// startConversation is a person beginning a conversation on the dashboard: a
// new direct session of theirs, and its first message.
func (h *handler) startConversation(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)
	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	req, ok := h.readSay(w, r, teamID)
	if !ok {
		return
	}
	if req.Choice != nil {
		http.Error(w, "a choice answers a surface in a conversation already begun", http.StatusBadRequest)
		return
	}
	ch, ok := h.dashboardChannel(w, r, teamID)
	if !ok {
		return
	}
	// A retry of a start already stored is that start, answered with what
	// was stored, even when the agent it named has been deleted since.
	if h.startedBefore(w, r, ch.ID, req.Key) {
		return
	}
	if !h.answerable(w, r, teamID, req) {
		return
	}
	// Named by the caller and their key, so a retry of the same start finds
	// the conversation it began rather than beginning another.
	h.say(w, r, ch, u.ID.String()+":"+req.Key, req, http.StatusCreated)
}

// dashboardChannel is the team's dashboard channel, which every
// conversation started or written in here is on.
func (h *handler) dashboardChannel(w http.ResponseWriter, r *http.Request, teamID uuid.UUID) (db.Channel, bool) {
	ch, err := h.store.DashboardChannel(r.Context(), teamID)
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to read the dashboard channel", err)
		return db.Channel{}, false
	}
	return ch, true
}

// startedBefore is whether the caller's start with this key was stored
// before, answering it 200 with what was stored when it was; a failure to
// read is answered as one, so a retry is never refused for a fault of ours.
func (h *handler) startedBefore(w http.ResponseWriter, r *http.Request, channelID uuid.UUID, key string) bool {
	u := api.Caller(r)
	m, err := h.store.GetMessageByExternalID(r.Context(), db.GetMessageByExternalIDParams{
		ChannelID: channelID, ExternalID: u.ID.String() + ":" + key,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return false
	case err != nil:
		api.Fail(w, h.logger, u, "failed to read the start sent before", err)
		return true
	}
	api.WriteJSON(w, h.logger, http.StatusOK, said{SessionID: m.SessionID, MessageID: m.ID})
	return true
}

// answerable is whether a start names who answers it: the builder, or an
// agent of the team, never both. Another team's agent, or one deleted, is
// refused as one the team does not have, so another team's are not told.
func (h *handler) answerable(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, req sayRequest) bool {
	switch {
	case req.Builder && req.AgentID != nil:
		http.Error(w, "builder and agent_id are exclusive: name one who answers", http.StatusBadRequest)
		return false
	case req.Builder:
		return true
	case req.AgentID == nil:
		http.Error(w, "agent_id is required: name the agent that answers this conversation, or set builder", http.StatusBadRequest)
		return false
	}
	return api.RequireTeamAgent(w, r, h.logger, h.store, teamID, *req.AgentID)
}

// sendMessage is a person writing in a conversation of theirs on the
// dashboard. Nobody writes in another's, and a channel's conversation is
// written in on that channel.
func (h *handler) sendMessage(w http.ResponseWriter, r *http.Request) {
	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	session, ok := h.visible(w, r, teamID)
	if !ok {
		return
	}
	ch, ok := h.ownDashboardConversation(w, r, teamID, session, "write in it")
	if !ok {
		return
	}
	req, ok := h.readSay(w, r, teamID)
	if !ok {
		return
	}
	if req.Builder || req.AgentID != nil {
		http.Error(w, "who answers is chosen when a conversation starts; this one is answered by whom it began with", http.StatusBadRequest)
		return
	}
	h.say(w, r, ch, *session.ProviderRef, req, http.StatusAccepted)
}

// say delivers what the caller said to the conversation ref names on the
// team's dashboard channel, and answers what became of it. A key sent before
// is the same message again: it is answered with what was stored, 200.
func (h *handler) say(w http.ResponseWriter, r *http.Request, ch db.Channel, ref string, req sayRequest, created int) {
	u := api.Caller(r)
	teamID := ch.TeamID
	// A key is the caller's: scoped to them, one person's key never collides
	// with another's message.
	external := u.ID.String() + ":" + req.Key
	d, err := h.inbox.DeliverOne(r.Context(), gateway.Channel{ID: ch.ID, TeamID: teamID}, gateway.Delivery{
		Inbound: gateway.Inbound{
			ExternalID: external,
			Author:     gateway.Author{Ref: u.ID.String(), DisplayName: displayName(u)},
			Session:    gateway.Session{Ref: ref, Kind: gateway.SessionDirect, Builder: req.Builder, Agent: req.AgentID},
			Text:       req.Text,
			Choice:     choiceOf(req.Choice),
		},
		UserID: u.ID,
		Files:  req.files,
	})
	if errors.Is(err, gateway.ErrTeamDeleted) {
		notFound(w)
		return
	}
	// The caller's own user, deleted while they were sending: who they signed
	// in as is no one now.
	if errors.Is(err, gateway.ErrSenderGone) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	// The agent deleted, or moved, between the check and the conversation's
	// insert: refused as one the team does not have, as the check would.
	if api.AgentKeyRefused(w, err) {
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to deliver the message", err)
		return
	}
	if d.Message == uuid.Nil {
		h.alreadySaid(w, r, u, ch.ID, external, d)
		return
	}
	api.WriteJSON(w, h.logger, created, saidView(d))
}

// alreadySaid answers a send the inbox stored nothing for: a retry of one
// stored before, 200 with what was stored, or a choice refused before it was
// stored, 202 with why. The key is read first, so a retry of a stored send
// whose sender may no longer start runs is still the send it repeats.
func (h *handler) alreadySaid(w http.ResponseWriter, r *http.Request, u *auth.User, channelID uuid.UUID, external string, d gateway.Delivered) {
	m, err := h.store.GetMessageByExternalID(r.Context(), db.GetMessageByExternalIDParams{
		ChannelID: channelID, ExternalID: external,
	})
	if errors.Is(err, pgx.ErrNoRows) && d.Unanswered != "" {
		api.WriteJSON(w, h.logger, http.StatusAccepted, saidView(d))
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		// Stored and gone between the two reads: the conversation was deleted.
		notFound(w)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read the message sent before", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, said{SessionID: m.SessionID, MessageID: m.ID})
}

// readSay reads what was said, as JSON or, with files, as multipart: some
// text or at least one file, no NUL, no more than a run may be asked, and a
// key.
func (h *handler) readSay(w http.ResponseWriter, r *http.Request, teamID uuid.UUID) (sayRequest, bool) {
	var req sayRequest
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind == "multipart/form-data" {
		var ok bool
		if req, ok = h.readUpload(w, r, teamID); !ok {
			return sayRequest{}, false
		}
	} else if !api.DecodeJSON(w, r, &req) {
		return sayRequest{}, false
	}

	problem := ""
	if req.Choice != nil {
		problem = choiceProblem(req)
	}
	switch {
	case problem != "":
		http.Error(w, problem, http.StatusBadRequest)
	case req.Choice == nil && strings.TrimSpace(req.Text) == "" && len(req.files) == 0:
		http.Error(w, "text must say something, or a file be sent", http.StatusBadRequest)
	case len(req.Text) > maxSaid:
		http.Error(w, "text must be at most 100 KiB", http.StatusBadRequest)
	case strings.ContainsRune(req.Text, 0):
		http.Error(w, "text must not contain a NUL character", http.StatusBadRequest)
	case !keyPattern.MatchString(req.Key):
		http.Error(w, "key must be 1 to 64 letters, digits, - or _", http.StatusBadRequest)
	default:
		return req, true
	}
	return sayRequest{}, false
}

// choiceProblem is what is wrong with a choice, or "": it names a surface
// and between one and as many options as a surface offers, each by its
// position, and comes alone, since the brain words what was chosen.
func choiceProblem(req sayRequest) string {
	c := req.Choice
	switch {
	case req.Text != "" || len(req.files) > 0:
		return "a choice comes alone: no text or files beside it"
	case c.Surface == "" || len(c.Surface) > maxSurfaceRef:
		return "choice.surface must name a surface, as its ui event's surface does"
	case len(c.Options) == 0 || len(c.Options) > surface.MaxOptions:
		return fmt.Sprintf("choice.options must name 1 to %d options", surface.MaxOptions)
	}
	seen := make(map[int]bool, len(c.Options))
	for _, o := range c.Options {
		if o < 0 || o >= surface.MaxOptions {
			return "choice.options are positions, counted from 0"
		}
		if seen[o] {
			return "choice.options must name each option once"
		}
		seen[o] = true
	}
	return ""
}

// choiceOf is a request's choice as the gateway takes a tap.
func choiceOf(c *sayChoice) *gateway.Choice {
	if c == nil {
		return nil
	}
	return &gateway.Choice{Surface: c.Surface, Options: c.Options}
}

// readUpload reads a message sent with files one part at a time, so no more
// than one file is held at once. Each file is stored as it is read; one
// refused after others were stored leaves those to the reaper, since their
// keys were reserved before they were written and no row will name them.
func (h *handler) readUpload(w http.ResponseWriter, r *http.Request, teamID uuid.UUID) (sayRequest, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	parts, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "the body is not multipart/form-data", http.StatusBadRequest)
		return sayRequest{}, false
	}

	var req sayRequest
	for {
		part, err := parts.NextPart()
		if errors.Is(err, io.EOF) {
			return req, true
		}
		if err != nil {
			uploadFailed(w, err)
			return sayRequest{}, false
		}

		switch part.FormName() {
		case "text":
			if req.Text, err = field(part, maxSaid); err != nil {
				uploadFailed(w, err)
				return sayRequest{}, false
			}
		case "key":
			if req.Key, err = field(part, 64); err != nil {
				uploadFailed(w, err)
				return sayRequest{}, false
			}
		case "builder":
			v, err := field(part, 5)
			if err != nil {
				uploadFailed(w, err)
				return sayRequest{}, false
			}
			if req.Builder, err = strconv.ParseBool(v); err != nil {
				http.Error(w, "builder must be true or false", http.StatusBadRequest)
				return sayRequest{}, false
			}
		case "agent_id":
			v, err := field(part, 36)
			if err != nil {
				uploadFailed(w, err)
				return sayRequest{}, false
			}
			id, err := uuid.Parse(v)
			if err != nil {
				http.Error(w, "agent_id must be a UUID", http.StatusBadRequest)
				return sayRequest{}, false
			}
			req.AgentID = &id
		case "files":
			if len(req.files) == maxFiles {
				http.Error(w, fmt.Sprintf("a message may carry at most %d files", maxFiles), http.StatusBadRequest)
				return sayRequest{}, false
			}
			stored, ok := h.storeFile(w, r, teamID, part)
			if !ok {
				return sayRequest{}, false
			}
			req.files = append(req.files, stored)
		default:
			http.Error(w, fmt.Sprintf("the body has a part named %q; it takes text, key, builder, agent_id and files", part.FormName()), http.StatusBadRequest)
			return sayRequest{}, false
		}
	}
}

func (h *handler) storeFile(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, part *multipart.Part) (gateway.Stored, bool) {
	body, err := io.ReadAll(io.LimitReader(part, objects.MaxAttachment+1))
	if err != nil {
		uploadFailed(w, err)
		return gateway.Stored{}, false
	}
	stored, err := h.files.Store(r.Context(), teamID, part.FileName(), body)
	var refused *gateway.Refused
	if errors.As(err, &refused) {
		http.Error(w, refused.Reason, http.StatusBadRequest)
		return gateway.Stored{}, false
	}
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to store a file", err)
		return gateway.Stored{}, false
	}
	return stored, true
}

// field reads a part that is not a file, no more than a byte past its limit:
// enough for the checks after it to refuse one that is too long.
func field(part *multipart.Part, limit int64) (string, error) {
	b, err := io.ReadAll(io.LimitReader(part, limit+1))
	return string(b), err
}

// uploadFailed answers a body that could not be read: past its cap, or not
// well formed.
func uploadFailed(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, fmt.Sprintf("a message with its files must be at most %d MB", maxUpload>>20), http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(w, "the body could not be read: "+err.Error(), http.StatusBadRequest)
}

// displayName is what u's message is from: their name, "" while they have none,
// never their email or their sign-in id.
func displayName(u *auth.User) string {
	if u.Name == nil {
		return ""
	}
	return *u.Name
}

func saidView(d gateway.Delivered) said {
	out := said{SessionID: d.Session, MessageID: d.Message, Unanswered: d.Unanswered}
	switch {
	case d.Run != uuid.Nil:
		run := d.Run
		out.RunID = &run
	case d.Steered != uuid.Nil:
		run := d.Steered
		out.RunID, out.Steered = &run, true
	}
	return out
}
