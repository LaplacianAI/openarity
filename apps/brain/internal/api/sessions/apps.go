package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// AppCalls makes the calls an app's page asks for: the runtime's AppCaller,
// its refusals named in this package's words.
type AppCalls interface {
	Call(ctx context.Context, call AppCall) (json.RawMessage, error)
}

// An AppCall is a call an app's page asks for, for the conversation's
// person, By.
type AppCall struct {
	TeamID, SessionID, RunID uuid.UUID
	Seq                      int32
	Ref                      string
	By                       uuid.UUID
	Tool                     string
	Arguments                json.RawMessage
	// Consent is "", ConsentOnce or ConsentConversation.
	Consent string
}

// A person's yes to an app's call, as the request names it: to this call
// alone, or to the tool for the rest of the conversation.
const (
	ConsentOnce         = "once"
	ConsentConversation = "conversation"
)

var (
	// ErrAppGone is a ref that names no app in the conversation, or one
	// whose server is gone.
	ErrAppGone = errors.New("no such app")
	// ErrConsentRequired is a call its person has not said yes to.
	ErrConsentRequired = errors.New("consent_required")
	// ErrAppUnanswered is a call its server did not answer.
	ErrAppUnanswered = errors.New("the server did not answer the call")
)

// AppRefused is a call the server is never asked, and why, in words for the
// person.
type AppRefused struct{ Reason string }

func (e *AppRefused) Error() string { return e.Reason }

// AppBusy is a call past the pace a conversation's apps are held to: why,
// in words for the person, and how long until the next would be within it.
type AppBusy struct {
	Wait   time.Duration
	Reason string
}

func (e *AppBusy) Error() string { return e.Reason }

// retryAfter is Wait in whole seconds, rounded up, one at least.
func (e *AppBusy) retryAfter() string {
	return strconv.Itoa(max(1, int(math.Ceil(e.Wait.Seconds()))))
}

// AppCallWindow is the longest an app's call waits on its server, its
// connection (30 s) then its tool (5 minutes), as the runtime holds them:
// cmd/brain pins the two alike.
const AppCallWindow = 30*time.Second + 5*time.Minute

// AppRef is the ref an app event is named by on the stream, and asked for
// by: where it was written, <run id>:<seq>, as a surface is.
func AppRef(run uuid.UUID, seq int32) string {
	return fmt.Sprintf("%s:%d", run, seq)
}

// parseAppRef reads a ref AppRef wrote.
func parseAppRef(ref string) (uuid.UUID, int32, bool) {
	run, seq, ok := strings.Cut(ref, ":")
	if !ok {
		return uuid.Nil, 0, false
	}
	id, err := uuid.Parse(run)
	if err != nil || id.String() != run {
		return uuid.Nil, 0, false
	}
	n, err := strconv.ParseInt(seq, 10, 32)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != seq {
		return uuid.Nil, 0, false
	}
	return id, int32(n), true
}

// appRef is the ref the request names, or false with the 400 written.
func appRef(w http.ResponseWriter, r *http.Request) (uuid.UUID, int32, bool) {
	run, seq, ok := parseAppRef(r.PathValue("ref"))
	if !ok {
		http.Error(w, "ref must be <run id>:<seq>, as the app event names it", http.StatusBadRequest)
	}
	return run, seq, ok
}

// appPage is the page an app event names, as the run's call read it, and
// what it asked to reach then: for anyone who reads the conversation, while
// the server's apps are on. It is the same page however often it is asked
// for, as the event names it by its hash, so a client that has it is told
// so (304). Either way it is kept longer (runtime.AppPagesKeep).
func (h *handler) appPage(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)
	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	session, ok := h.visible(w, r, teamID)
	if !ok {
		return
	}
	e, ok := h.shownApp(w, r, teamID, session)
	if !ok {
		return
	}
	key := db.GetAppPageParams{TeamID: teamID, Sha256: e.Page}
	etag := `"` + e.Page + `"`
	touched := false
	// Every If-None-Match line, as a client may send the list in several.
	if etagMatches(strings.Join(r.Header.Values("If-None-Match"), ","), etag) {
		// Had, if it is still kept. One the cleanup deleted, or not known
		// to be kept, is read whole below: not found, its app shows its
		// call's words.
		kept, err := h.touchAppPage(r.Context(), key)
		if err == nil && kept {
			cachedPage(w, etag)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		touched = true
	}
	html, err := h.store.GetAppPage(r.Context(), key)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read the app's page", err)
		return
	}
	if !touched {
		_, _ = h.touchAppPage(r.Context(), key)
	}
	cachedPage(w, etag)
	api.WriteJSON(w, h.logger, http.StatusOK, appPageBody{HTML: html, CSP: e.CSP, Page: e.Page})
}

// shownApp is the app event the request's ref names in session, while its
// server is the team's and its apps are on, or false with the refusal
// written: a ref not one is 400, and the rest not found. A server deleted,
// or its apps turned off, shows no page, as every app already shown refuses
// its calls (the runtime's AppCaller says why there; a page has nobody to
// tell).
func (h *handler) shownApp(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, session db.Session) (stream.App, bool) {
	u := api.Caller(r)
	run, seq, ok := appRef(w, r)
	if !ok {
		return stream.App{}, false
	}
	notFound := func() (stream.App, bool) {
		http.Error(w, "not found", http.StatusNotFound)
		return stream.App{}, false
	}
	row, err := h.store.GetAppEvent(r.Context(), db.GetAppEventParams{RunID: run, Seq: seq, SessionID: session.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read the app's event", err)
		return stream.App{}, false
	}
	var e struct {
		stream.App
		ServerID uuid.UUID `json:"server_id"`
	}
	if err := json.Unmarshal(row.Payload, &e); err != nil {
		api.Fail(w, h.logger, u, "failed to decode the app's event", err)
		return stream.App{}, false
	}
	server, err := h.store.GetMCPServer(r.Context(), e.ServerID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (server.TeamID != teamID || !server.Apps)) {
		return notFound()
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read the app's server", err)
		return stream.App{}, false
	}
	return e.App, true
}

// cachedPage is how a page may be kept: by its hash, which it never
// changes under, and asked again each time, as who may read it can.
func cachedPage(w http.ResponseWriter, etag string) {
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", etag)
}

// etagMatches is whether an If-None-Match names etag: weak or strong (a GET
// compares weakly), among a list, or any (*).
func etagMatches(ifNoneMatch, etag string) bool {
	for tag := range strings.SplitSeq(ifNoneMatch, ",") {
		tag = strings.TrimSpace(tag)
		if tag == "*" || strings.TrimPrefix(tag, "W/") == etag {
			return true
		}
	}
	return false
}

// touchAppPage starts a page's keep (runtime.AppPagesKeep) over, and says
// whether it is kept. Done though the client has gone, as it was read, and
// given pageTouchTime, as nobody waits on it. A failure is logged: a missed
// day is made up by the next read.
func (h *handler) touchAppPage(ctx context.Context, key db.GetAppPageParams) (bool, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pageTouchTime)
	defer cancel()
	kept, err := h.store.TouchAppPage(ctx, db.TouchAppPageParams(key))
	if err != nil {
		h.logger.WarnContext(ctx, "An app's page was read but not kept longer", "sha256", key.Sha256, "error", err)
	}
	return kept, err
}

// pageTouchTime is how long a page's touch may take.
const pageTouchTime = 5 * time.Second

// appCall is a call an app's page asks for, made for the conversation's
// person alone: anyone else who reads the conversation sees the app and
// may not act through it. The first call of a tool in a conversation
// answers 409 consent_required, until the person says yes.
func (h *handler) appCall(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)
	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	if h.apps == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	session, ok := h.visible(w, r, teamID)
	if !ok {
		return
	}
	if !h.ownDashboardConversation(w, r, teamID, session, "act through an app in it") {
		return
	}
	run, seq, ok := appRef(w, r)
	if !ok {
		return
	}
	var req appCallRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	if msg := req.invalid(); msg != "" {
		http.Error(w, msg, http.StatusBadRequest)
		return
	}
	// The call may outlast the server's write timeout: were its answer cut
	// after it was made and recorded, a retry would make it twice. Held for
	// the call, then a fresh budget to write whatever it came to.
	api.ExtendWriteDeadline(w, r, h.logger, AppCallWindow+api.WriteBudget)
	raw, err := h.apps.Call(r.Context(), AppCall{
		TeamID: teamID, SessionID: session.ID, RunID: run, Seq: seq, Ref: AppRef(run, seq),
		By: u.ID, Tool: req.Name, Arguments: req.Arguments, Consent: req.Consent,
	})
	api.ExtendWriteDeadline(w, r, h.logger, api.WriteBudget)
	var refused *AppRefused
	var busy *AppBusy
	switch {
	case errors.Is(err, ErrAppGone):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.Is(err, ErrConsentRequired):
		http.Error(w, "consent_required", http.StatusConflict)
	case errors.As(err, &refused):
		http.Error(w, refused.Reason, http.StatusForbidden)
	case errors.As(err, &busy):
		w.Header().Set("Retry-After", busy.retryAfter())
		http.Error(w, busy.Error(), http.StatusTooManyRequests)
	case errors.Is(err, ErrAppUnanswered):
		h.logger.WarnContext(r.Context(), "An app's call was not answered",
			"session_id", session.ID, "tool", req.Name, "error", err)
		http.Error(w, "the server did not answer the call", http.StatusBadGateway)
	case err != nil:
		api.Fail(w, h.logger, u, "failed to make the app's call", err)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}
}

// ownDashboardConversation is whether the caller is the person a
// conversation of theirs on the dashboard is with, and may do there what
// they ask to; the refusal is written otherwise. Nobody acts in another's,
// and a channel's conversation is acted in on that channel.
func (h *handler) ownDashboardConversation(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, session db.Session, what string) bool {
	u := api.Caller(r)
	ch, err := h.store.DashboardChannel(r.Context(), teamID)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read the dashboard channel", err)
		return false
	}
	if session.ChannelID == nil || *session.ChannelID != ch.ID || session.ProviderRef == nil {
		http.Error(w, "this conversation is not one on the dashboard; "+what+" where it is held", http.StatusConflict)
		return false
	}
	if session.ScheduleID != nil || session.WatcherID != nil {
		http.Error(w, "this conversation is a schedule's: it is where its runs answer, and nobody writes in it", http.StatusConflict)
		return false
	}
	if session.UserID == nil || *session.UserID != u.ID {
		http.Error(w, "only the person this conversation is with may "+what, http.StatusForbidden)
		return false
	}
	return true
}
