package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/objects"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

var errAny = errors.New("connection reset by peer")

// --- fakes ---

type fakeStore struct {
	chainStore

	agents   []db.Agent
	channels []db.Channel
	sessions []db.Session
	messages []db.Message

	channelErr error
	// messageErr fails GetMessageByExternalID alone.
	messageErr    error
	sessionErr    error
	listErr       error
	firstAskedErr error
	firstAsked    []uuid.UUID // the sessions GetSessionFirstAsked was asked about

	attachments   []db.Attachment
	attachmentErr error

	// extras is what the list queries join onto a session: its channel's
	// name, who it is with, the newest message, the newest run's status and
	// what was first asked. GetSessionFirstAsked reads the last from here too,
	// so a session reads alone as it does in a list.
	extras map[uuid.UUID]db.ListSessionsByTeamRow

	listArgs           []db.ListMessagesBySessionParams
	channelListArgs    []db.ListSessionsByChannelParams
	teamListArgs       []db.ListSessionsByTeamParams
	attachmentListArgs []db.ListAttachmentsBySessionParams
	getAttachmentArgs  []db.GetAttachmentInSessionParams

	// events is a session's stream, as ListSessionEvents reads it. A client
	// that has left may still be reading it, so eventArgs is under eventArgsMu.
	events      []db.ListSessionEventsRow
	eventsErr   error
	eventArgsMu sync.Mutex
	eventArgs   []db.ListSessionEventsParams

	// apps are the app events by run and seq, each with its session; pages
	// the kept pages by team and hash, touched those started over, and
	// servers the MCP servers by id.
	apps     map[appKey]db.GetAppEventRow
	pages    map[string]string
	touched  []db.TouchAppPageParams
	touchErr error
	// touchedDone is whether a touch's context had ended when it ran, and
	// touchWithin how long it was given.
	touchedDone bool
	touchWithin time.Duration
	pageErr     error
	servers     map[uuid.UUID]db.McpServer
}

type appKey struct {
	run     uuid.UUID
	seq     int32
	session uuid.UUID
}

func (f *fakeStore) GetAppEvent(_ context.Context, arg db.GetAppEventParams) (db.GetAppEventRow, error) {
	row, ok := f.apps[appKey{arg.RunID, arg.Seq, arg.SessionID}]
	if !ok {
		return db.GetAppEventRow{}, pgx.ErrNoRows
	}
	return row, nil
}

func (f *fakeStore) GetAppPage(_ context.Context, arg db.GetAppPageParams) (string, error) {
	if f.pageErr != nil {
		return "", f.pageErr
	}
	html, ok := f.pages[arg.TeamID.String()+":"+arg.Sha256]
	if !ok {
		return "", pgx.ErrNoRows
	}
	return html, nil
}

func (f *fakeStore) TouchAppPage(ctx context.Context, arg db.TouchAppPageParams) (bool, error) {
	f.touched = append(f.touched, arg)
	f.touchedDone = f.touchedDone || ctx.Err() != nil
	if deadline, ok := ctx.Deadline(); ok {
		f.touchWithin = time.Until(deadline)
	}
	_, kept := f.pages[arg.TeamID.String()+":"+arg.Sha256]
	return kept, f.touchErr
}

func (f *fakeStore) GetMCPServer(_ context.Context, id uuid.UUID) (db.McpServer, error) {
	s, ok := f.servers[id]
	if !ok {
		return db.McpServer{}, pgx.ErrNoRows
	}
	return s, nil
}

// reads is a copy of what ListSessionEvents was asked so far.
func (f *fakeStore) reads() []db.ListSessionEventsParams {
	f.eventArgsMu.Lock()
	defer f.eventArgsMu.Unlock()
	return slices.Clone(f.eventArgs)
}

func (f *fakeStore) ListAttachmentsBySession(
	_ context.Context, arg db.ListAttachmentsBySessionParams,
) ([]db.Attachment, error) {
	f.attachmentListArgs = append(f.attachmentListArgs, arg)
	if f.attachmentErr != nil {
		return nil, f.attachmentErr
	}

	var out []db.Attachment
	for _, a := range f.attachments {
		if a.SessionID != arg.SessionID {
			continue
		}
		out = append(out, a)
		if int32(len(out)) == arg.PageSize {
			break
		}
	}
	return out, nil
}

// Scoped on both, like the SQL. A fake that matched on the id alone would let
// a handler that forgot the session pass.
func (f *fakeStore) DashboardChannel(_ context.Context, teamID uuid.UUID) (db.Channel, error) {
	if f.channelErr != nil {
		return db.Channel{}, f.channelErr
	}
	for _, c := range f.channels {
		if c.TeamID == teamID && c.Provider == "dashboard" {
			return c, nil
		}
	}
	return db.Channel{}, pgx.ErrNoRows
}

func (f *fakeStore) GetMessageByExternalID(_ context.Context, arg db.GetMessageByExternalIDParams) (db.Message, error) {
	if f.messageErr != nil {
		return db.Message{}, f.messageErr
	}
	for _, m := range f.messages {
		if m.ChannelID == arg.ChannelID && m.ExternalID == arg.ExternalID {
			return m, nil
		}
	}
	return db.Message{}, pgx.ErrNoRows
}

func (f *fakeStore) ListSessionEvents(_ context.Context, arg db.ListSessionEventsParams) ([]db.ListSessionEventsRow, error) {
	f.eventArgsMu.Lock()
	f.eventArgs = append(f.eventArgs, arg)
	f.eventArgsMu.Unlock()
	if f.eventsErr != nil {
		return nil, f.eventsErr
	}
	var out []db.ListSessionEventsRow
	for _, e := range f.events {
		if e.Seq != nil && *e.Seq > arg.After && len(out) < int(arg.PageSize) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeStore) GetAttachmentInSession(
	_ context.Context, arg db.GetAttachmentInSessionParams,
) (db.Attachment, error) {
	f.getAttachmentArgs = append(f.getAttachmentArgs, arg)
	if f.attachmentErr != nil {
		return db.Attachment{}, f.attachmentErr
	}
	for _, a := range f.attachments {
		if a.ID == arg.ID && a.SessionID == arg.SessionID {
			return a, nil
		}
	}
	return db.Attachment{}, pgx.ErrNoRows
}

// fakeObjects is the bucket. It records the team it was asked for, because the
// team is what selects the decryption key and taking it from the wrong place
// is the failure this whole path is shaped to prevent.
type fakeObjects struct {
	bodies map[string][]byte
	err    error
	cutAt  int // when set, the body fails as corrupt after this many bytes

	teams []uuid.UUID
	keys  []string
}

func (f *fakeObjects) Open(_ context.Context, teamID uuid.UUID, key string) (io.ReadCloser, error) {
	f.teams = append(f.teams, teamID)
	f.keys = append(f.keys, key)
	if f.err != nil {
		return nil, f.err
	}
	body, ok := f.bodies[key]
	if !ok {
		return nil, objects.ErrNotFound
	}
	if f.cutAt > 0 {
		return io.NopCloser(io.MultiReader(bytes.NewReader(body[:f.cutAt]), errReader{objects.ErrCorrupt})), nil
	}
	return io.NopCloser(bytes.NewReader(body)), nil
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func (f *fakeStore) TeamHasAgent(_ context.Context, arg db.TeamHasAgentParams) (bool, error) {
	for _, a := range f.agents {
		if a.ID == arg.ID && a.TeamID == arg.TeamID {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) GetChannel(_ context.Context, id uuid.UUID) (db.Channel, error) {
	if f.channelErr != nil {
		return db.Channel{}, f.channelErr
	}
	for _, c := range f.channels {
		if c.ID == id {
			return c, nil
		}
	}
	return db.Channel{}, pgx.ErrNoRows
}

func (f *fakeStore) GetSession(_ context.Context, id uuid.UUID) (db.Session, error) {
	if f.sessionErr != nil {
		return db.Session{}, f.sessionErr
	}
	for _, s := range f.sessions {
		if s.ID == id {
			return s, nil
		}
	}
	return db.Session{}, pgx.ErrNoRows
}

func (f *fakeStore) GetSessionFirstAsked(_ context.Context, id uuid.UUID) (string, error) {
	f.firstAsked = append(f.firstAsked, id)
	if f.firstAskedErr != nil {
		return "", f.firstAskedErr
	}
	if asked := f.extras[id].FirstAsked; asked != nil {
		return *asked, nil
	}
	return "", pgx.ErrNoRows
}

// row is a session as the list queries return it, with whatever extras the
// test gave it.
func (f *fakeStore) row(s db.Session) db.ListSessionsByTeamRow {
	r := f.extras[s.ID]
	r.Session = s
	return r
}

func (f *fakeStore) ListSessionsByChannel(
	_ context.Context, arg db.ListSessionsByChannelParams,
) ([]db.ListSessionsByChannelRow, error) {
	f.channelListArgs = append(f.channelListArgs, arg)
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []db.ListSessionsByChannelRow
	for _, s := range f.sessions {
		if s.ChannelID != nil && arg.ChannelID != nil && *s.ChannelID == *arg.ChannelID {
			out = append(out, db.ListSessionsByChannelRow(f.row(s)))
		}
	}
	return trim(out, arg.PageSize), nil
}

func (f *fakeStore) ListSessionsByTeam(
	_ context.Context, arg db.ListSessionsByTeamParams,
) ([]db.ListSessionsByTeamRow, error) {
	f.teamListArgs = append(f.teamListArgs, arg)
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []db.ListSessionsByTeamRow
	for _, s := range f.sessions {
		if s.TeamID == arg.TeamID {
			out = append(out, f.row(s))
		}
	}
	return trim(out, arg.PageSize), nil
}

func (f *fakeStore) ListMessagesBySession(
	_ context.Context, arg db.ListMessagesBySessionParams,
) ([]db.Message, error) {
	f.listArgs = append(f.listArgs, arg)
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []db.Message
	for _, m := range f.messages {
		if m.SessionID == arg.SessionID {
			out = append(out, m)
		}
	}
	return trim(out, arg.PageSize), nil
}

func trim[T any](rows []T, size int32) []T {
	if n := int(size); n < len(rows) {
		return rows[:n]
	}
	return rows
}

// No sessions route is team- or any_team-scoped: reaching one is `member`,
// which the guard answers from the memberships already on the request.
//
// The handler asks a permission question of its own, though — session:read_all
// decides whether a direct session belonging to somebody else is visible — so
// Can answers instead of panicking, and records what it was asked so a test
// can prove the handler asked about the right thing.
type fakeAuthz struct {
	super     bool
	moderator bool
	// noRunWrite is a member who may not start runs; run:write is otherwise
	// held, as members hold it.
	noRunWrite bool
	err        error

	asked authz.Action
	scope authz.Resource
}

func (f *fakeAuthz) IsSuperAdmin(*auth.User) bool { return f.super }

func (f *fakeAuthz) Can(_ context.Context, _ *auth.User, a authz.Action, r authz.Resource) (bool, error) {
	f.asked, f.scope = a, r
	// The real Authorizer short-circuits a super admin before it looks at any
	// role, so every permission answers yes for one. A fake that did not would
	// let a test pass against production behaviour it does not have.
	if f.super {
		return true, nil
	}
	if a == "run:write" {
		return !f.noRunWrite, f.err
	}
	return f.moderator, f.err
}

func (f *fakeAuthz) CanInAnyTeam(context.Context, *auth.User, authz.Action) (bool, error) {
	panic("a sessions route used the strictly weaker CanInAnyTeam")
}

// --- the harness ---

type fixture struct {
	// logger is the handler's, discarded unless a test sets it.
	logger *slog.Logger
	// srv is the server follow streams from, so later calls are other
	// clients of the same handler. It is built at the first call with logger
	// as it is then, so a test sets logger first.
	srv       *httptest.Server
	teamID    uuid.UUID
	channelID uuid.UUID
	sessionID uuid.UUID
	userID    uuid.UUID
	// agentID is the team's agent a conversation is started with.
	agentID uuid.UUID
	store   *fakeStore
	authz   *fakeAuthz
	objects *fakeObjects
	inbox   *fakeInbox
	uploads *fakeUploads
	caller  *auth.User
	// dashboardID is the team's dashboard channel.
	dashboardID uuid.UUID
	// log is what the handler logged, for get's requests.
	log bytes.Buffer
	// ctx is get's requests' context, when not the test's; headers its
	// headers.
	ctx     context.Context
	headers http.Header
	// apps makes app calls, for do's requests; nil, and none are served.
	apps AppCalls
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	f := &fixture{
		teamID: uuid.New(), channelID: uuid.New(),
		sessionID: uuid.New(), userID: uuid.New(),
		uploads: &fakeUploads{put: map[string][]byte{}},
	}
	ref := "D01ABC"
	f.store = &fakeStore{
		channels: []db.Channel{{
			ID: f.channelID, TeamID: f.teamID, Provider: "custom", Name: "support",
		}},
		sessions: []db.Session{{
			ID: f.sessionID, TeamID: f.teamID, ChannelID: &f.channelID,
			ProviderRef: &ref, Kind: "direct", Status: "open",
			StartedAt:     time.Unix(1755412000, 0).UTC(),
			LastMessageAt: time.Unix(1755412345, 0).UTC(),
		}},
		messages: []db.Message{{
			ID: uuid.New(), ChannelID: f.channelID, SessionID: f.sessionID,
			UserID: f.userID, ExternalID: "m-1", Text: "what's our deploy status?",
			ReceivedAt: time.Unix(1755412345, 0).UTC(),
		}},
	}
	f.dashboardID = uuid.New()
	f.agentID = uuid.New()
	f.store.agents = []db.Agent{{ID: f.agentID, TeamID: f.teamID, Name: "triage"}, {ID: uuid.New(), TeamID: uuid.New(), Name: "elsewhere"}}
	f.store.channels = append(f.store.channels, db.Channel{
		ID: f.dashboardID, TeamID: f.teamID, Provider: "dashboard", Name: "Dashboard",
	})
	f.inbox = &fakeInbox{}
	f.objects = &fakeObjects{bodies: map[string][]byte{}}
	f.authz = &fakeAuthz{}
	f.caller = memberOf(f.teamID, "member")

	// The fixture's session is direct, so it has to belong to somebody or
	// every read of it is a 404 now. It belongs to the caller, which is the
	// ordinary case; the tests that care about a stranger reassign it.
	f.userID = f.caller.ID
	f.store.sessions[0].UserID = &f.caller.ID
	f.store.messages[0].UserID = f.caller.ID
	return f
}

func (f *fixture) channelSessions() string {
	return "/teams/" + f.teamID.String() + "/channels/" + f.channelID.String() + "/sessions"
}

func (f *fixture) teamSessions() string {
	return "/teams/" + f.teamID.String() + "/sessions"
}

func (f *fixture) sessionAttachments() string {
	return "/teams/" + f.teamID.String() + "/sessions/" + f.sessionID.String() + "/attachments"
}

func (f *fixture) session() string {
	return "/teams/" + f.teamID.String() + "/sessions/" + f.sessionID.String()
}

func (f *fixture) sessionMessages() string {
	return "/teams/" + f.teamID.String() + "/sessions/" + f.sessionID.String() + "/messages"
}

func (f *fixture) get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()

	mux := http.NewServeMux()
	New(slog.New(slog.NewTextHandler(&f.log, nil)), f.store, f.authz, f.objects, f.inbox, gateway.NewIngest(f.uploads, f.uploads, nil, discardLogger()), nil).
		Register(mux, api.NewGuard(routes(t), f.authz, liveTeams{}, discardLogger()))

	ctx := t.Context()
	if f.ctx != nil {
		ctx = f.ctx
	}
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	for k, v := range f.headers {
		req.Header[k] = v
	}
	if f.caller != nil {
		req = req.WithContext(auth.WithUser(req.Context(), f.caller))
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// routes is what rbac.json maps for this package, built through the real
// guard so a scope changed in the file fails here too.
func routes(t *testing.T) authz.Routes {
	t.Helper()

	rs := authz.NewRoutes()
	for _, path := range []string{
		"/teams/{id}/channels/{channelID}/sessions",
		"/teams/{id}/sessions",
		"/teams/{id}/sessions/{sessionID}",
		"/teams/{id}/sessions/{sessionID}/messages",
		"/teams/{id}/sessions/{sessionID}/attachments",
		"/teams/{id}/sessions/{sessionID}/attachments/{attachmentID}",
		"/teams/{id}/sessions/{sessionID}/events",
		"/teams/{id}/sessions/{sessionID}/chains",
		"/teams/{id}/sessions/{sessionID}/apps/{ref}/page",
	} {
		if err := rs.Add("GET", path, "member", nil); err != nil {
			t.Fatalf("Add %s: %v", path, err)
		}
	}
	// As rbac.json maps them: saying something on the dashboard starts runs.
	write := "run:write"
	for _, path := range []string{
		"/teams/{id}/sessions", "/teams/{id}/sessions/{sessionID}/messages",
		"/teams/{id}/sessions/{sessionID}/apps/{ref}/calls",
	} {
		if err := rs.Add("POST", path, "team", &write); err != nil {
			t.Fatalf("Add POST %s: %v", path, err)
		}
	}
	return rs
}

func memberOf(teamID uuid.UUID, role string) *auth.User {
	return &auth.User{
		ID: uuid.New(), Issuer: "dev", Subject: "someone",
		Teams: []auth.Membership{{TeamID: teamID, Name: "platform", Role: role}},
	}
}

func outsider() *auth.User {
	return &auth.User{ID: uuid.New(), Issuer: "dev", Subject: "outsider"}
}

func sessionPage(t *testing.T, rec *httptest.ResponseRecorder) api.Page[session] {
	t.Helper()

	var got api.Page[session]
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a page of sessions: %v (%s)", err, rec.Body)
	}
	return got
}

func messagePage(t *testing.T, rec *httptest.ResponseRecorder) api.Page[message] {
	t.Helper()

	var got api.Page[message]
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a page of messages: %v (%s)", err, rec.Body)
	}
	return got
}

// --- listing a channel's sessions ---

func TestAChannelsSessionsComeBack(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	rec := f.get(t, f.channelSessions())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}

	items := sessionPage(t, rec).Items
	if len(items) != 1 {
		t.Fatalf("%d sessions, want 1", len(items))
	}

	got := items[0]
	switch {
	case got.ID != f.sessionID:
		t.Errorf("ID = %s", got.ID)
	case got.ProviderRef != "D01ABC":
		t.Errorf("ProviderRef = %q", got.ProviderRef)
	case got.Kind != "direct":
		t.Errorf("Kind = %q", got.Kind)
	case got.LastMessageAt.IsZero():
		t.Error("LastMessageAt is zero, so nothing can be ordered by it")
	}
}

// A team's list includes a session with no channel, which is the only way one
// started from the dashboard or the API is ever reachable.
func TestATeamsSessionsIncludeOnesWithNoChannel(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.store.sessions = append(f.store.sessions, db.Session{
		ID: uuid.New(), TeamID: f.teamID, Kind: "direct", Status: "open",
		LastMessageAt: time.Unix(1755412999, 0).UTC(),
	})

	items := sessionPage(t, f.get(t, f.teamSessions())).Items
	if len(items) != 2 {
		t.Fatalf("%d sessions, want both", len(items))
	}

	var channelless int
	for _, s := range items {
		if s.ChannelID == nil {
			channelless++
		}
	}
	if channelless != 1 {
		t.Errorf("%d sessions with no channel, want 1", channelless)
	}
}

func TestAnEmptyListReturnsAnEmptyArray(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.store.sessions = nil

	for _, path := range []string{f.channelSessions(), f.teamSessions()} {
		body := f.get(t, path).Body.String()
		if strings.Contains(body, `"items":null`) {
			t.Errorf("%s returned a null items array: %s", path, body)
		}
	}
}

// --- reading a session ---

func TestASessionsMessagesComeBack(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	rec := f.get(t, f.sessionMessages())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}

	items := messagePage(t, rec).Items
	if len(items) != 1 {
		t.Fatalf("%d messages, want 1", len(items))
	}
	if items[0].Text != "what's our deploy status?" {
		t.Errorf("Text = %q", items[0].Text)
	}
	if items[0].UserID != f.userID {
		t.Errorf("UserID = %s, want the approved sender", items[0].UserID)
	}
}

// The session is in the URL, so repeating it in every row says what the caller
// already knows.
func TestAMessageDoesNotRepeatItsSession(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	body := f.get(t, f.sessionMessages()).Body.String()
	if strings.Contains(body, f.sessionID.String()) {
		t.Errorf("the session id is repeated in every row: %s", body)
	}
}

// sent_at is the sender's clock and may be absent. Null rather than year 1,
// which is a value somebody eventually plots.
func TestAMessageWithNoSentAtReportsNull(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	if body := f.get(t, f.sessionMessages()).Body.String(); !strings.Contains(body, `"sent_at":null`) {
		t.Errorf("body %q does not report a null sent_at", body)
	}
}

// And a message that has one keeps it. Testing only the null case leaves the
// field free to be dropped entirely without anything noticing.
func TestAMessageWithASentAtKeepsIt(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	at := time.Unix(1755400000, 0).UTC()
	f.store.messages[0].SentAt = &at

	items := messagePage(t, f.get(t, f.sessionMessages())).Items
	if items[0].SentAt == nil {
		t.Fatal("sent_at was dropped")
	}
	if !items[0].SentAt.Equal(at) {
		t.Errorf("sent_at = %v, want %v", *items[0].SentAt, at)
	}
}

// Message text is whatever somebody typed. Carried as data, so a body full of
// quotes and control characters still parses on the other side.
func TestHostileTextIsReturnedAsData(t *testing.T) {
	t.Parallel()

	hostile := `","injected":true,"x":"` + "\t\x1b[2K" + `<script>`

	f := newFixture(t)
	f.store.messages[0].Text = hostile

	rec := f.get(t, f.sessionMessages())
	items := messagePage(t, rec).Items
	if len(items) != 1 {
		t.Fatalf("the body did not survive hostile text: %s", rec.Body)
	}
	if items[0].Text != hostile {
		t.Errorf("Text = %q, want it round-tripped unchanged", items[0].Text)
	}
}

// --- who may read ---

func TestAnyMemberMayRead(t *testing.T) {
	t.Parallel()

	for _, role := range []string{"member", "admin", "viewer"} {
		t.Run(role, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.caller = memberOf(f.teamID, role)

			// A group session: this is about which roles may reach the route,
			// and the fixture's direct session belongs to somebody else once
			// the caller is replaced, which is a different refusal.
			f.store.sessions[0].Kind = "group"
			f.store.sessions[0].UserID = nil

			for _, path := range []string{f.channelSessions(), f.teamSessions(), f.sessionMessages()} {
				if rec := f.get(t, path); rec.Code != http.StatusOK {
					t.Errorf("a %s got %d on %s, want 200", role, rec.Code, path)
				}
			}
		})
	}
}

func TestAnOutsiderIsToldTheTeamDoesNotExist(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.caller = outsider()

	for _, path := range []string{f.channelSessions(), f.teamSessions(), f.sessionMessages()} {
		if rec := f.get(t, path); rec.Code != http.StatusNotFound {
			t.Errorf("an outsider got %d on %s, want 404", rec.Code, path)
		}
	}
}

func TestASuperAdminMayRead(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.caller = outsider()
	f.authz.super = true

	if rec := f.get(t, f.sessionMessages()); rec.Code != http.StatusOK {
		t.Errorf("a super admin got %d, want 200", rec.Code)
	}
}

// The guard authorised the caller for the team in the path, not for this
// session. Without the check, a member of any team reads any conversation by
// naming their own team in the URL.
func TestASessionInAnotherTeamIsNotFound(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.store.sessions[0].TeamID = uuid.New()

	if rec := f.get(t, f.sessionMessages()); rec.Code != http.StatusNotFound || rec.Body.String() != notFoundBody {
		t.Errorf("status = %d, body %q; want 404, not found", rec.Code, rec.Body)
	}
	if len(f.store.listArgs) != 0 {
		t.Error("the conversation was read anyway")
	}
}

// The same for the channel, which is a separate lookup and a separate mistake.
func TestAChannelInAnotherTeamIsNotFound(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.store.channels[0].TeamID = uuid.New()

	if rec := f.get(t, f.channelSessions()); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestSomethingThatDoesNotExistIsNotFound(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	paths := map[string]string{
		"a channel": "/teams/" + f.teamID.String() + "/channels/" + uuid.New().String() + "/sessions",
		"a session": "/teams/" + f.teamID.String() + "/sessions/" + uuid.New().String() + "/messages",
	}
	for name, path := range paths {
		if rec := f.get(t, path); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", name, rec.Code)
		}
	}
}

func TestAMalformedIDIsRefused(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	paths := map[string]string{
		"a channel": "/teams/" + f.teamID.String() + "/channels/not-a-uuid/sessions",
		"a session": "/teams/" + f.teamID.String() + "/sessions/not-a-uuid/messages",
	}
	for name, path := range paths {
		if rec := f.get(t, path); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, rec.Code)
		}
	}
}

// A database that cannot be reached is not a session that is gone. Answering
// 404 sends somebody looking for a wrong id during an outage.
func TestAFailedLookupIsNotAFourOhFour(t *testing.T) {
	t.Parallel()

	t.Run("the session", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		f.store.sessionErr = errAny
		if rec := f.get(t, f.sessionMessages()); rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
	})

	t.Run("the channel", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		f.store.channelErr = errAny
		if rec := f.get(t, f.channelSessions()); rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
	})
}

func TestAFailedListIsReported(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.store.listErr = errAny

	for _, path := range []string{f.channelSessions(), f.teamSessions(), f.sessionMessages()} {
		if rec := f.get(t, path); rec.Code != http.StatusInternalServerError {
			t.Errorf("%s = %d, want 500", path, rec.Code)
		}
	}
}

// --- paging ---

func TestPagesCarryACursorThatReachesTheQuery(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	for i := range 3 {
		f.store.messages = append(f.store.messages, db.Message{
			ID: uuid.New(), ChannelID: f.channelID, SessionID: f.sessionID,
			UserID: f.userID, ExternalID: "m-" + string(rune('2'+i)), Text: "more",
			ReceivedAt: time.Unix(int64(1755412000-i*60), 0).UTC(),
		})
	}

	first := messagePage(t, f.get(t, f.sessionMessages()+"?limit=2"))
	if len(first.Items) != 2 || first.NextCursor == nil {
		t.Fatalf("first page = %d items, cursor %v", len(first.Items), first.NextCursor)
	}

	if rec := f.get(t, f.sessionMessages()+"?limit=2&cursor="+*first.NextCursor); rec.Code != http.StatusOK {
		t.Fatalf("second page = %d: %s", rec.Code, rec.Body)
	}

	last := f.store.listArgs[len(f.store.listArgs)-1]
	if !last.UseCursor {
		t.Error("the cursor was decoded and then not used — paging restarts from the top")
	}
}

// Sessions page too, and their cursor is a different one — it orders on
// last_message_at rather than received_at. Testing only the message cursor
// leaves this one free to be decoded and then ignored, which reads as a caller
// looping forever on page one.
func TestSessionsPageFromTheirOwnCursor(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		path string
		used func(*fakeStore) bool
	}{
		"a channel's": {
			path: "",
			used: func(f *fakeStore) bool {
				return f.channelListArgs[len(f.channelListArgs)-1].UseCursor
			},
		},
		"a team's": {
			path: "",
			used: func(f *fakeStore) bool {
				return f.teamListArgs[len(f.teamListArgs)-1].UseCursor
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			for i := range 3 {
				ref := "c-" + string(rune('2'+i))
				f.store.sessions = append(f.store.sessions, db.Session{
					ID: uuid.New(), TeamID: f.teamID, ChannelID: &f.channelID,
					ProviderRef: &ref, Kind: "group", Status: "open",
					LastMessageAt: time.Unix(int64(1755412000-i*60), 0).UTC(),
				})
			}

			path := f.channelSessions()
			if name == "a team's" {
				path = f.teamSessions()
			}

			first := sessionPage(t, f.get(t, path+"?limit=2"))
			if len(first.Items) != 2 || first.NextCursor == nil {
				t.Fatalf("first page = %d items, cursor %v", len(first.Items), first.NextCursor)
			}

			if rec := f.get(t, path+"?limit=2&cursor="+*first.NextCursor); rec.Code != http.StatusOK {
				t.Fatalf("second page = %d: %s", rec.Code, rec.Body)
			}
			if !tc.used(f.store) {
				t.Error("the cursor was decoded and then not used")
			}
		})
	}
}

func TestAMangledCursorIsRefused(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	for _, path := range []string{f.channelSessions(), f.teamSessions(), f.sessionMessages()} {
		if rec := f.get(t, path+"?cursor=not-base64"); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", path, rec.Code)
		}
	}
}

func TestAnUnreadableLimitIsRefused(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	for _, path := range []string{f.channelSessions(), f.teamSessions(), f.sessionMessages()} {
		if rec := f.get(t, path+"?limit=lots"); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", path, rec.Code)
		}
	}
}

// Every cursor this package encodes is a plain struct, which is what the
// unreachable MapPage error branches rest on. If somebody puts a channel, a
// func or a NaN in one, this fails rather than the branch quietly going live.
func TestEveryCursorCanBeEncoded(t *testing.T) {
	t.Parallel()

	for name, cursor := range map[string]any{
		"session": sessionCursor{LastMessageAt: time.Now(), ID: uuid.New()},
		"message": messageCursor{ReceivedAt: time.Now(), ID: uuid.New()},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, err := api.EncodeCursor(cursor); err != nil {
				t.Errorf("a %s cursor no longer encodes: %v", name, err)
			}
		})
	}
}

// --- a direct session belongs to one person ---

// The rule this whole column exists for. A teammate is authorised for the
// team and still must not read somebody's private conversation.
func TestAForeignDirectSessionIsNotFound(t *testing.T) {
	f := newFixture(t)

	stranger := uuid.New()
	f.store.sessions[0].UserID = &stranger

	if rec := f.get(t, f.sessionMessages()); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 reading somebody else's direct session", rec.Code)
	}
}

// 404 rather than 403, and the same 404 a session that does not exist gets.
// A 403 would confirm the conversation is there, which is most of what it is
// private about.
func TestAForeignDirectSessionLooksLikeOneThatDoesNotExist(t *testing.T) {
	f := newFixture(t)

	missing := f.get(t, "/teams/"+f.teamID.String()+"/sessions/"+uuid.New().String()+"/messages")

	stranger := uuid.New()
	f.store.sessions[0].UserID = &stranger
	foreign := f.get(t, f.sessionMessages())

	if foreign.Code != missing.Code {
		t.Errorf("foreign = %d, absent = %d; they must not be distinguishable",
			foreign.Code, missing.Code)
	}
	if foreign.Body.String() != missing.Body.String() {
		t.Errorf("bodies differ:\n foreign: %q\n absent:  %q",
			foreign.Body.String(), missing.Body.String())
	}
}

func TestAModeratorMayReadAForeignDirectSession(t *testing.T) {
	f := newFixture(t)

	stranger := uuid.New()
	f.store.sessions[0].UserID = &stranger
	f.authz.moderator = true

	if rec := f.get(t, f.sessionMessages()); rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 for a moderator", rec.Code)
	}
}

// The permission, not the role. Which role holds session:read_all is data in
// rbac.json, and a handler asking about "admin" would put that back in code.
func TestTheHandlerAsksForThePermissionInThatTeam(t *testing.T) {
	f := newFixture(t)

	stranger := uuid.New()
	f.store.sessions[0].UserID = &stranger
	f.get(t, f.sessionMessages())

	if f.authz.asked != "session:read_all" {
		t.Errorf("asked for %q, want session:read_all", f.authz.asked)
	}
	if f.authz.scope.TeamID != f.teamID {
		t.Errorf("asked about team %s, want %s", f.authz.scope.TeamID, f.teamID)
	}
}

// A permission store that is down must not open a private conversation. The
// failure direction matters more than the failure.
func TestAPermissionErrorHidesTheSession(t *testing.T) {
	f := newFixture(t)

	stranger := uuid.New()
	f.store.sessions[0].UserID = &stranger
	f.authz.moderator = true
	f.authz.err = errors.New("permissions unavailable")

	if rec := f.get(t, f.sessionMessages()); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 when the permission check fails", rec.Code)
	}
}

// A direct session whose participant was deleted has no user_id. Null is
// nobody: read as "unset, so unrestricted" it would publish exactly the
// conversations that were private.
func TestADirectSessionWithNoParticipantIsNotFound(t *testing.T) {
	f := newFixture(t)

	f.store.sessions[0].UserID = nil

	if rec := f.get(t, f.sessionMessages()); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 when nobody owns the session", rec.Code)
	}
}

// A group session is a shared room. Without this the check could refuse
// everything and every test above would still pass.
func TestAGroupSessionIsReadableByAnyMember(t *testing.T) {
	f := newFixture(t)

	f.store.sessions[0].Kind = "group"
	f.store.sessions[0].UserID = nil

	if rec := f.get(t, f.sessionMessages()); rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 for a group session", rec.Code)
	}
}

// The lists filter in SQL rather than in Go, so what the handler owes is the
// right parameters. A viewer of uuid.Nil would hide every direct session from
// its own participant.
func TestTheListsPassTheCallerAndTheirModeration(t *testing.T) {
	for _, moderator := range []bool{false, true} {
		t.Run(fmt.Sprintf("moderator=%v", moderator), func(t *testing.T) {
			f := newFixture(t)
			f.authz.moderator = moderator

			if rec := f.get(t, f.teamSessions()); rec.Code != http.StatusOK {
				t.Fatalf("team list: status = %d", rec.Code)
			}
			if rec := f.get(t, f.channelSessions()); rec.Code != http.StatusOK {
				t.Fatalf("channel list: status = %d", rec.Code)
			}

			team := f.store.teamListArgs[0]
			if team.Viewer != f.caller.ID {
				t.Errorf("team viewer = %s, want the caller %s", team.Viewer, f.caller.ID)
			}
			if team.Moderator != moderator {
				t.Errorf("team moderator = %v, want %v", team.Moderator, moderator)
			}

			channel := f.store.channelListArgs[0]
			if channel.Viewer != f.caller.ID {
				t.Errorf("channel viewer = %s, want the caller %s", channel.Viewer, f.caller.ID)
			}
			if channel.Moderator != moderator {
				t.Errorf("channel moderator = %v, want %v", channel.Moderator, moderator)
			}
		})
	}
}

// --- reading one session ---

// One session read alone carries the same fields as that session in a list,
// so a page linked to it and a list that led to it never disagree. The list
// adds four of its own, which the single read does not send as nulls.
func TestASessionReadsAsItDoesInTheList(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.store.extras = map[uuid.UUID]db.ListSessionsByTeamRow{f.sessionID: {
		FirstAsked: str(strings.Repeat("why ", 50)),
	}}

	rec := f.get(t, f.session())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	listed, err := json.Marshal(sessionPage(t, f.get(t, f.teamSessions())).Items[0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != string(listed) {
		t.Errorf("read alone:\n %s\nin the list:\n %s", got, listed)
	}
	for _, k := range []string{"channel_name", "participant", "last_message", "latest_run_status"} {
		if strings.Contains(rec.Body.String(), `"`+k+`"`) {
			t.Errorf("the single read sends the list's %s: %s", k, rec.Body)
		}
	}
}

func TestReadingASessionKeepsTheSessionRule(t *testing.T) {
	t.Parallel()

	stranger := uuid.New()
	for name, tc := range map[string]struct {
		set  func(*fixture)
		want int
	}{
		"its participant":             {func(*fixture) {}, http.StatusOK},
		"a group session":             {func(f *fixture) { f.store.sessions[0].Kind, f.store.sessions[0].UserID = "group", nil }, http.StatusOK},
		"someone else's direct":       {func(f *fixture) { f.store.sessions[0].UserID = &stranger }, http.StatusNotFound},
		"a moderator, someone else's": {func(f *fixture) { f.store.sessions[0].UserID, f.authz.moderator = &stranger, true }, http.StatusOK},
		"another team's":              {func(f *fixture) { f.store.sessions[0].TeamID = uuid.New() }, http.StatusNotFound},
		"a failed lookup":             {func(f *fixture) { f.store.sessionErr = errAny }, http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			tc.set(f)
			rec := f.get(t, f.session())
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
			// The status is committed by the first write, so only the body
			// shows a session written after a refusal.
			if tc.want != http.StatusOK && strings.Contains(rec.Body.String(), `"id"`) {
				t.Errorf("a session was written after the refusal: %s", rec.Body)
			}
		})
	}
}

// Somebody else's direct session and one that does not exist answer alike.
func TestAHiddenSessionReadsAsAMissingOne(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	missing := f.get(t, "/teams/"+f.teamID.String()+"/sessions/"+uuid.New().String())
	stranger := uuid.New()
	f.store.sessions[0].UserID = &stranger
	hidden := f.get(t, f.session())

	if hidden.Code != missing.Code || hidden.Body.String() != missing.Body.String() {
		t.Errorf("hidden = %d %q, missing = %d %q", hidden.Code, hidden.Body, missing.Code, missing.Body)
	}
}

func TestAMalformedSessionIDIsRefusedWhenRead(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	if rec := f.get(t, "/teams/"+f.teamID.String()+"/sessions/not-a-uuid"); rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

// liveTeams answers that no team is deleted. The guard's read-only rule for a
// deleted team is tested once, in internal/api; here it must not get in the way.
type liveTeams struct{}

func (liveTeams) TeamDeleted(context.Context, uuid.UUID) (bool, error) { return false, nil }

// --- what a list says about each session ---

func listedPage(t *testing.T, rec *httptest.ResponseRecorder) api.Page[listedSession] {
	t.Helper()

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	var got api.Page[listedSession]
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a page of sessions: %v (%s)", err, rec.Body)
	}
	return got
}

func str(s string) *string { return &s }

// Both lists show a session by its channel, who it is with, what was said
// last and how its latest run went, so a row reads the same in either.
func TestBothListsShowWhatASessionIsAbout(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.store.extras = map[uuid.UUID]db.ListSessionsByTeamRow{f.sessionID: {
		ChannelName: str("support"), ParticipantEmail: str("asha@example.com"), ParticipantSubject: str("asha"),
		LastMessage: str("what's our deploy status?"), LatestRunStatus: str("failed"),
	}}

	for _, path := range []string{f.teamSessions(), f.channelSessions()} {
		items := listedPage(t, f.get(t, path)).Items
		if len(items) != 1 {
			t.Fatalf("%s: %d sessions, want 1", path, len(items))
		}
		got := items[0]
		if got.ID != f.sessionID || deref(got.ChannelName) != "support" || deref(got.Participant) != "asha@example.com" ||
			deref(got.LastMessage) != "what's our deploy status?" || deref(got.LatestRunStatus) != "failed" {
			t.Errorf("%s: listed %+v", path, got)
		}
	}
}

func deref(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// Someone whose provider sent no email is named by their subject, not left
// blank.
func TestAParticipantWithNoEmailIsNamedBySubject(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.store.extras = map[uuid.UUID]db.ListSessionsByTeamRow{f.sessionID: {ParticipantSubject: str("U024BE7LH")}}

	if got := listedPage(t, f.get(t, f.teamSessions())).Items[0]; deref(got.Participant) != "U024BE7LH" {
		t.Errorf("participant = %s, want the subject", deref(got.Participant))
	}
}

// A session with no channel, no messages and no run sends each as null, and
// sends it: a client tells "nothing" from "not supported" by the key.
func TestNothingToShowIsNullAndPresent(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	for _, path := range []string{f.teamSessions(), f.channelSessions()} {
		var raw struct {
			Items []map[string]any `json:"items"`
		}
		if err := json.Unmarshal(f.get(t, path).Body.Bytes(), &raw); err != nil || len(raw.Items) != 1 {
			t.Fatalf("%s: %v, %d items", path, err, len(raw.Items))
		}
		for _, k := range []string{"channel_name", "participant", "last_message", "latest_run_status", "first_asked"} {
			if v, ok := raw.Items[0][k]; !ok || v != nil {
				t.Errorf("%s: %s = %v (present %v), want null and present", path, k, v, ok)
			}
		}
	}
}

// A direct session has no reference, so what was first asked in it is its
// name: in both lists and read alone, cut as a message preview is.
func TestASessionSaysWhatWasFirstAskedInIt(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	asked := "Why did the nightly export fail? " + strings.Repeat("ö", 140)
	f.store.extras = map[uuid.UUID]db.ListSessionsByTeamRow{f.sessionID: {FirstAsked: &asked}}
	want := deref(preview(&asked))
	if !strings.HasSuffix(want, "…") {
		t.Fatalf("the question is not long enough to be cut: %q", want)
	}

	for _, path := range []string{f.teamSessions(), f.channelSessions()} {
		if got := listedPage(t, f.get(t, path)).Items[0].FirstAsked; deref(got) != want {
			t.Errorf("%s: first_asked = %q, want %q", path, deref(got), want)
		}
	}

	rec := f.get(t, f.session())
	var got session
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d, %v: %s", rec.Code, err, rec.Body)
	}
	if deref(got.FirstAsked) != want {
		t.Errorf("read alone: first_asked = %q, want %q", deref(got.FirstAsked), want)
	}
}

// A session nobody has started a run in sends first_asked as null, and sends
// it, read alone as in the lists.
func TestASessionWithNoRunWasAskedNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	rec := f.get(t, f.session())
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d, %v: %s", rec.Code, err, rec.Body)
	}
	if v, ok := raw["first_asked"]; !ok || v != nil {
		t.Errorf("first_asked = %v (present %v), want null and present", v, ok)
	}
}

// Failing to read the first question is the server's fault, not a missing
// session, and the answer names neither the session nor the cause.
func TestAFailedFirstAskedReadIsA500ThatLeaksNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.store.firstAskedErr = errAny
	rec := f.get(t, f.session())
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	for _, leak := range []string{f.sessionID.String(), errAny.Error()} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("the 500 says %q: %s", leak, rec.Body)
		}
	}
}

// A session the caller may not see is refused before anything about it is
// read: the first question of someone else's conversation is never asked for.
func TestAHiddenSessionIsNeverAskedWhatItWasAsked(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	stranger := uuid.New()
	f.store.sessions[0].UserID = &stranger
	f.store.extras = map[uuid.UUID]db.ListSessionsByTeamRow{f.sessionID: {FirstAsked: str("private")}}

	rec := f.get(t, f.session())
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if len(f.store.firstAsked) != 0 || strings.Contains(rec.Body.String(), "private") {
		t.Errorf("asked about %v; body %s", f.store.firstAsked, rec.Body)
	}
}

// A message is cut to 140 characters where a character starts, with an
// ellipsis saying so. Bytes would cut an emoji in half and send broken UTF-8.
func TestAPreviewIsCutAt140Characters(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("é", 100) + strings.Repeat("🚀", 100)
	for name, tc := range map[string]struct {
		in   *string
		want *string
	}{
		"no message":            {nil, nil},
		"short":                 {str("hello"), str("hello")},
		"exactly 140":           {str(strings.Repeat("a", 140)), str(strings.Repeat("a", 140))},
		"141 is cut":            {str(strings.Repeat("a", 141)), str(strings.Repeat("a", 140) + "…")},
		"many bytes, few runes": {str(strings.Repeat("🚀", 140)), str(strings.Repeat("🚀", 140))},
		"cut between emoji":     {&long, str(strings.Repeat("é", 100) + strings.Repeat("🚀", 40) + "…")},
	} {
		got := preview(tc.in)
		if deref(got) != deref(tc.want) || (got == nil) != (tc.want == nil) {
			t.Errorf("%s: got %q, want %q", name, deref(got), deref(tc.want))
		}
	}
}

func TestTheTeamListPassesItsFilters(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	channel := uuid.New()

	if rec := f.get(t, f.teamSessions()); rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if p := f.store.teamListArgs[0]; len(p.Statuses) != 0 || len(p.RunStatuses) != 0 || p.ChannelID != nil {
		t.Errorf("no filters listed with %+v, want none", p)
	}

	q := "?status=closed&run_status=failed&run_status=running&channel_id=" + channel.String()
	if rec := f.get(t, f.teamSessions()+q); rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	p := f.store.teamListArgs[1]
	if !slices.Equal(p.Statuses, []string{"closed"}) || !slices.Equal(p.RunStatuses, []string{"failed", "running"}) ||
		p.ChannelID == nil || *p.ChannelID != channel {
		t.Errorf("listed with %+v", p)
	}
}

func TestABadSessionFilterIsRefused(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct{ query, says string }{
		"an unknown status":            {"?status=archived", "status must be one of open, closed"},
		"an unknown run status":        {"?run_status=done", "run_status must be one of queued, running, waiting, succeeded, failed, cancelled"},
		"a channel that is not a uuid": {"?channel_id=support", "channel_id must be a uuid"},
	} {
		f := newFixture(t)
		rec := f.get(t, f.teamSessions()+tc.query)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.says) {
			t.Errorf("%s: status %d %q, want 400 saying %q", name, rec.Code, rec.Body, tc.says)
		}
		if len(f.store.teamListArgs) != 0 {
			t.Errorf("%s: sessions were listed after the refusal", name)
		}
	}
}

// The lists cut the message themselves; the query sends the whole of it.
func TestBothListsCutALongMessage(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.store.extras = map[uuid.UUID]db.ListSessionsByTeamRow{f.sessionID: {LastMessage: str(strings.Repeat("x", 500))}}

	for _, path := range []string{f.teamSessions(), f.channelSessions()} {
		got := deref(listedPage(t, f.get(t, path)).Items[0].LastMessage)
		if got != strings.Repeat("x", 140)+"…" {
			t.Errorf("%s: last_message is %d bytes, want 140 characters and an ellipsis", path, len(got))
		}
	}
}

func (f *fixture) logs() string { return f.log.String() }

// A schedule's or a watcher's own conversation names it, read alone and in
// both lists; any other names neither.
func TestATriggersOwnConversationNamesIt(t *testing.T) {
	t.Parallel()

	for _, which := range []string{"schedule_id", "watcher_id"} {
		f := newFixture(t)
		id := uuid.New()
		if which == "schedule_id" {
			f.store.sessions[0].ScheduleID = &id
		} else {
			f.store.sessions[0].WatcherID = &id
		}
		for _, path := range []string{f.session(), f.teamSessions(), f.channelSessions()} {
			rec := f.get(t, path)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"`+which+`":"`+id.String()+`"`) {
				t.Errorf("%s: %d %s, want %s %s", path, rec.Code, rec.Body, which, id)
			}
		}
	}

	f := newFixture(t)
	for _, path := range []string{f.session(), f.teamSessions(), f.channelSessions()} {
		body := f.get(t, path).Body.String()
		if strings.Contains(body, "schedule_id") || strings.Contains(body, "watcher_id") {
			t.Errorf("%s: an ordinary conversation names a trigger: %s", path, body)
		}
	}
}

// notFoundBody is what every 404 of the package says, hidden or missing.
const notFoundBody = "not found\n"
