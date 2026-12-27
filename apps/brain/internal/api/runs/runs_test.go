package runs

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
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

var errAny = errors.New("connection reset by peer")

// --- fakes ---

// fakeStore keeps the database's visibility rule: a direct session, and every
// run in it, is its owner's or a moderator's; any other session is the team's.
type fakeStore struct {
	mu sync.Mutex

	agents   map[string]db.Agent
	working  *db.Run // a run already working in the session a start names
	sessions map[uuid.UUID]db.Session
	runs     map[uuid.UUID]db.Run
	events   map[uuid.UUID][]db.RunEvent

	settings    *db.TeamSetting
	settingsErr error

	startErr   error
	readErr    error
	sessionErr error
	listErr    error

	delegatesErr   error
	delegatesAsked [][]uuid.UUID
	triggers       map[uuid.UUID]db.RunTriggersRow
	triggersErr    error
	triggersAsked  [][]uuid.UUID
	replies        map[uuid.UUID]db.ListRunRepliesRow
	chainPath      []string
	handedBy       map[uuid.UUID]db.HandoverOfRunRow
	stoppedBy      *uuid.UUID
	stoppedWho     *string
	stopErr        error
	stopAskedNone  bool
	stopRefused    int64
	repliesErr     error
	repliesAsked   [][]uuid.UUID
	listed         []db.ListRunsBySessionParams
	teamListed     []db.ListRunsByTeamParams
	started        []StartArgs
	cancelled      []uuid.UUID
	visible        []db.GetRunVisibleParams
	calls          int
	reading        func(context.Context) error // a read of events, held or cut short by a test

	fakeFeedback
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		agents: map[string]db.Agent{}, sessions: map[uuid.UUID]db.Session{},
		runs: map[uuid.UUID]db.Run{}, events: map[uuid.UUID][]db.RunEvent{},
		fakeFeedback: fakeFeedback{feedback: map[[2]uuid.UUID]db.RunFeedback{}, outcomes: map[uuid.UUID]db.RunOutcome{}},
	}
}

func (s *fakeStore) sees(sessionID, teamID, viewer uuid.UUID, moderator bool) bool {
	sess, ok := s.sessions[sessionID]
	if !ok || sess.TeamID != teamID {
		return false
	}
	return sess.Kind != "direct" || moderator || (sess.UserID != nil && *sess.UserID == viewer)
}

func (s *fakeStore) GetAgentByName(_ context.Context, arg db.GetAgentByNameParams) (db.Agent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	a, ok := s.agents[arg.Name]
	if !ok || a.TeamID != arg.TeamID {
		return db.Agent{}, pgx.ErrNoRows
	}
	return a, nil
}

func (s *fakeStore) GetTeamSettings(_ context.Context, team uuid.UUID) (db.TeamSetting, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.settingsErr != nil {
		return db.TeamSetting{}, s.settingsErr
	}
	if s.settings == nil || s.settings.TeamID != team {
		return db.TeamSetting{}, pgx.ErrNoRows
	}
	return *s.settings, nil
}

func (s *fakeStore) GetSessionVisible(_ context.Context, arg db.GetSessionVisibleParams) (db.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.sessionErr != nil {
		return db.Session{}, s.sessionErr
	}
	if !s.sees(arg.ID, arg.TeamID, arg.Viewer, arg.Moderator) {
		return db.Session{}, pgx.ErrNoRows
	}
	return s.sessions[arg.ID], nil
}

func (s *fakeStore) GetRunVisible(_ context.Context, arg db.GetRunVisibleParams) (db.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.visible = append(s.visible, arg)
	if s.readErr != nil {
		return db.Run{}, s.readErr
	}
	r, ok := s.runs[arg.ID]
	if !ok || r.TeamID != arg.TeamID || !s.sees(r.SessionID, arg.TeamID, arg.Viewer, arg.Moderator) {
		return db.Run{}, pgx.ErrNoRows
	}
	return r, nil
}

// StopRunChain stops the run's chain: its live runs, in chainRuns, are
// cancelled; a run in no chain, or one whose chain has none left, refuses.
func (s *fakeStore) StopRunChain(ctx context.Context, run uuid.UUID, by *uuid.UUID, who string) (db.ChainStop, error) {
	s.stoppedWho = &who
	if errors.Is(s.stopErr, db.ErrStopPartWay) || errors.Is(s.stopErr, db.ErrStopUntold) {
		stop := db.ChainStop{Chain: db.Chain{ID: uuid.New()}, Asked: []uuid.UUID{run}}
		if s.stopAskedNone {
			stop.Asked = nil
		}
		return stop, s.stopErr
	}
	if s.stopErr != nil {
		return db.ChainStop{}, s.stopErr
	}
	s.mu.Lock()
	r := s.runs[run]
	s.mu.Unlock()
	if r.ChainID == nil {
		return db.ChainStop{}, db.ErrNoChain
	}
	var live []uuid.UUID
	s.mu.Lock()
	for id, x := range s.runs {
		if x.ChainID != nil && *x.ChainID == *r.ChainID && x.ParentRunID == nil && x.FinishedAt == nil {
			live = append(live, id)
		}
	}
	s.mu.Unlock()
	if len(live) == 0 {
		return db.ChainStop{}, db.ErrChainIdle
	}
	s.stoppedBy = by
	for _, id := range live {
		if _, err := s.RequestRunCancel(ctx, id); err != nil {
			return db.ChainStop{}, err
		}
	}
	return db.ChainStop{Chain: db.Chain{ID: *r.ChainID}, Asked: live, Refused: s.stopRefused}, nil
}

func (s *fakeStore) GetChainView(_ context.Context, id uuid.UUID) (db.GetChainViewRow, error) {
	return db.GetChainViewRow{ID: id, MaxHandovers: 5, TokenBudget: 1000000, Path: s.chainPath}, nil
}

func (s *fakeStore) HandoverOfRun(_ context.Context, runID uuid.UUID) (db.HandoverOfRunRow, error) {
	if h, ok := s.handedBy[runID]; ok {
		return h, nil
	}
	return db.HandoverOfRunRow{}, pgx.ErrNoRows
}

func (s *fakeStore) RequestRunCancel(_ context.Context, id uuid.UUID) (db.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	r := s.runs[id]
	if r.FinishedAt != nil {
		return db.Run{}, pgx.ErrNoRows
	}
	s.cancelled = append(s.cancelled, id)
	now := time.Now()
	r.CancelRequestedAt = &now
	if r.Status == "queued" {
		r.Status, r.FinishedAt = "cancelled", &now
	}
	s.runs[id] = r
	return r, nil
}

func (s *fakeStore) ListRunEvents(ctx context.Context, arg db.ListRunEventsParams) ([]db.RunEvent, error) {
	if s.reading != nil {
		if err := s.reading(ctx); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []db.RunEvent
	for _, e := range s.events[arg.RunID] {
		if e.Seq > arg.After && int32(len(out)) < arg.PageSize {
			out = append(out, e)
		}
	}
	return out, nil
}

// ListRunsByTeam records what the handler asked for and returns the team's
// root runs, newest first, a page at a time. Which runs each filter keeps is
// the query's, and is tested against Postgres; here the question is what the
// handler sent.
func (s *fakeStore) ListRunsByTeam(_ context.Context, arg db.ListRunsByTeamParams) ([]db.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.teamListed = append(s.teamListed, arg)
	if s.listErr != nil {
		return nil, s.listErr
	}
	var out []db.Run
	for _, r := range s.runs {
		if r.TeamID == arg.TeamID && r.ID == r.RootRunID {
			out = append(out, r)
		}
	}
	newer := func(a, b db.Run) bool {
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ID.String() > b.ID.String()
	}
	sort.Slice(out, func(i, j int) bool { return newer(out[i], out[j]) })
	if arg.UseCursor {
		after := db.Run{CreatedAt: arg.AfterCreatedAt, ID: arg.AfterID}
		out = slices.DeleteFunc(out, func(r db.Run) bool { return !newer(after, r) })
	}
	if int32(len(out)) > arg.PageSize {
		out = out[:arg.PageSize]
	}
	return out, nil
}

// ListRunsBySession orders and pages as the query does; which session the
// caller may read is the handler's to check before asking.
func (s *fakeStore) ListRunsBySession(_ context.Context, arg db.ListRunsBySessionParams) ([]db.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.listed = append(s.listed, arg)
	if s.listErr != nil {
		return nil, s.listErr
	}
	var out []db.Run
	for _, r := range s.runs {
		if r.SessionID == arg.SessionID {
			out = append(out, r)
		}
	}
	newer := func(a, b db.Run) bool {
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ID.String() > b.ID.String()
	}
	sort.Slice(out, func(i, j int) bool { return newer(out[i], out[j]) })
	if arg.UseCursor {
		after := db.Run{CreatedAt: arg.AfterCreatedAt, ID: arg.AfterID}
		out = slices.DeleteFunc(out, func(r db.Run) bool { return !newer(after, r) })
	}
	if int32(len(out)) > arg.PageSize {
		out = out[:arg.PageSize]
	}
	return out, nil
}

// ListRunDelegates answers as the query does: the agents of each asked run's
// direct children, each once, in the order the run first handed them work.
// Which rows that reads is the query's, tested against Postgres; here the
// question is what the handler asked and what it did with the answer.
func (s *fakeStore) ListRunDelegates(_ context.Context, ids []uuid.UUID) ([]db.ListRunDelegatesRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.delegatesAsked = append(s.delegatesAsked, slices.Clone(ids))
	if s.delegatesErr != nil {
		return nil, s.delegatesErr
	}
	var children []db.Run
	for _, r := range s.runs {
		if r.Depth == 1 && slices.Contains(ids, r.RootRunID) {
			children = append(children, r)
		}
	}
	sort.Slice(children, func(i, j int) bool { return children[i].CreatedAt.Before(children[j].CreatedAt) })
	var out []db.ListRunDelegatesRow
	for _, c := range children {
		row := db.ListRunDelegatesRow{RootRunID: c.RootRunID, AgentName: c.AgentName}
		if !slices.Contains(out, row) {
			out = append(out, row)
		}
	}
	return out, nil
}

// RunTriggers answers from triggers, for the runs asked about.
func (s *fakeStore) RunTriggers(_ context.Context, ids []uuid.UUID) ([]db.RunTriggersRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.triggersAsked = append(s.triggersAsked, slices.Clone(ids))
	if s.triggersErr != nil {
		return nil, s.triggersErr
	}
	var out []db.RunTriggersRow
	for _, id := range ids {
		if t, ok := s.triggers[id]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

func (s *fakeStore) ListRunReplies(_ context.Context, ids []uuid.UUID) ([]db.ListRunRepliesRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.repliesAsked = append(s.repliesAsked, slices.Clone(ids))
	if s.repliesErr != nil {
		return nil, s.repliesErr
	}
	var out []db.ListRunRepliesRow
	for _, id := range ids {
		if r, ok := s.replies[id]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *fakeStore) StartRun(_ context.Context, arg StartArgs) (db.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.started = append(s.started, arg)
	if s.startErr != nil {
		return db.Run{}, s.startErr
	}
	// A run already working in the session takes the input as a steer.
	if s.working != nil {
		return *s.working, nil
	}
	session := uuid.New()
	if arg.SessionID != nil {
		session = *arg.SessionID
	}
	r := db.Run{
		ID: arg.ID, RootRunID: arg.ID, TeamID: arg.TeamID, SessionID: session, AgentID: &arg.AgentID, AgentName: "triage",
		UserID: &arg.UserID, Status: "queued", Input: arg.Input, CreatedAt: time.Now(),
	}
	// CreateHubRun reads the hub as it inserts: the chosen agent, or none.
	if arg.Hub {
		r.Hub, r.AgentID, r.AgentName = true, nil, "orchestrator"
		if st := s.settings; st != nil && st.TeamID == arg.TeamID && st.HubAgentID != nil {
			r.AgentID = st.HubAgentID
			for _, a := range s.agents {
				if a.ID == *st.HubAgentID {
					r.AgentName = a.Name
				}
			}
		}
	}
	s.runs[r.ID] = r
	return r, nil
}

func (s *fakeStore) touched() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

type fakeStarter struct {
	mu      sync.Mutex
	ids     []uuid.UUID
	resumed []string
	err     error
}

func (f *fakeStarter) Resume(_ context.Context, id uuid.UUID, attempt int32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resumed = append(f.resumed, fmt.Sprintf("%s:%d", id, attempt))
	return f.err
}

func (f *fakeStarter) Enqueue(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ids = append(f.ids, id)
	return f.err
}

// fakeAuthz grants the actions it is given.
type fakeAuthz struct {
	grants map[authz.Action]bool
}

func (*fakeAuthz) IsSuperAdmin(*auth.User) bool { return false }

func (f *fakeAuthz) Can(_ context.Context, _ *auth.User, a authz.Action, _ authz.Resource) (bool, error) {
	return f.grants[a], nil
}

func (*fakeAuthz) CanInAnyTeam(context.Context, *auth.User, authz.Action) (bool, error) {
	panic("a runs route used the strictly weaker CanInAnyTeam")
}

func member() *fakeAuthz { return &fakeAuthz{grants: map[authz.Action]bool{"run:write": true}} }

func moderator() *fakeAuthz {
	return &fakeAuthz{grants: map[authz.Action]bool{"run:write": true, readEveryConversation: true}}
}

// --- the harness ---

// runRoutes is what rbac.json maps for this package, behind the real guard.
func runRoutes(t *testing.T) authz.Routes {
	t.Helper()

	rs := authz.NewRoutes()
	write := "run:write"
	for _, r := range []struct {
		method, path, scope string
		permission          *string
	}{
		{"POST", "/teams/{id}/runs", "team", &write},
		{"GET", "/teams/{id}/runs", "member", nil},
		{"GET", "/teams/{id}/sessions/{sessionID}/runs", "member", nil},
		{"GET", "/teams/{id}/runs/{runID}", "member", nil},
		{"GET", "/teams/{id}/runs/{runID}/events", "member", nil},
		{"POST", "/teams/{id}/runs/{runID}/cancel", "team", &write},
		{"PUT", "/teams/{id}/runs/{runID}/feedback", "team", &write},
		{"DELETE", "/teams/{id}/runs/{runID}/feedback", "team", &write},
		{"GET", "/teams/{id}/sessions/{sessionID}/feedback", "member", nil},
	} {
		if err := rs.Add(r.method, r.path, r.scope, r.permission); err != nil {
			t.Fatalf("Add %s %s: %v", r.method, r.path, err)
		}
	}
	return rs
}

type world struct {
	log     bytes.Buffer
	store   *fakeStore
	starter *fakeStarter
	authz   *fakeAuthz
	team    uuid.UUID
	me      *auth.User
	other   *auth.User
	agent   db.Agent
	mux     *http.ServeMux
}

func newWorld(t *testing.T) *world {
	t.Helper()

	w := &world{store: newFakeStore(), starter: &fakeStarter{}, authz: member(), team: uuid.New()}
	w.me, w.other = w.person(), w.person()
	w.agent = db.Agent{ID: uuid.New(), TeamID: w.team, Name: "triage"}
	w.store.agents["triage"] = w.agent

	w.mux = http.NewServeMux()
	New(slog.New(slog.NewTextHandler(&w.log, nil)), w.store, w.authz, w.starter).Register(w.mux, api.NewGuard(runRoutes(t), w.authz, liveTeams{}, discardLogger()))
	return w
}

func (w *world) person() *auth.User {
	return &auth.User{
		ID: uuid.New(), Issuer: "dev", Subject: uuid.NewString(),
		Teams: []auth.Membership{{TeamID: w.team, Name: "platform", Role: "member"}},
	}
}

func (w *world) session(kind string, owner *auth.User) uuid.UUID {
	s := db.Session{ID: uuid.New(), TeamID: w.team, Kind: kind}
	if owner != nil {
		s.UserID = &owner.ID
	}
	w.store.sessions[s.ID] = s
	return s.ID
}

// run is a run in a session, as the store would hold it.
func (w *world) run(session uuid.UUID, status string) db.Run {
	r := db.Run{ID: uuid.New(), TeamID: w.team, SessionID: session, AgentName: "triage", Status: status, Input: "hi", CreatedAt: time.Now()}
	if status == "succeeded" || status == "failed" || status == "cancelled" {
		now := time.Now()
		r.FinishedAt = &now
	}
	w.store.runs[r.ID] = r
	return r
}

func (w *world) call(t *testing.T, u *auth.User, method, path string, body any, header ...string) *httptest.ResponseRecorder {
	t.Helper()

	var in io.Reader = http.NoBody
	switch b := body.(type) {
	case nil:
	case string:
		in = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		in = bytes.NewReader(raw)
	}

	req := httptest.NewRequestWithContext(t.Context(), method, path, in)
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	if u != nil {
		req = req.WithContext(auth.WithUser(req.Context(), u))
	}
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, req)
	return rec
}

func (w *world) runs() string { return "/teams/" + w.team.String() + "/runs" }

func (w *world) one(id uuid.UUID) string { return w.runs() + "/" + id.String() }

func (w *world) ofSession(id uuid.UUID) string {
	return "/teams/" + w.team.String() + "/sessions/" + id.String() + "/runs"
}

func decodeRun(t *testing.T, rec *httptest.ResponseRecorder) run {
	t.Helper()

	var out run
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return out
}

func start(input string, session *uuid.UUID) map[string]any {
	b := map[string]any{"agent": "triage", "input": input}
	if session != nil {
		b["session_id"] = session.String()
	}
	return b
}

// --- starting ---

func TestStartingARunReturns202AndEnqueuesIt(t *testing.T) {
	w := newWorld(t)

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("triage the bug reports", nil))

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status %d (%s), want 202", rec.Code, rec.Body)
	}
	got := decodeRun(t, rec)
	if got.Status != "queued" || got.Agent != "triage" || got.Input != "triage the bug reports" ||
		got.Output != nil || got.Error != nil || got.StartedAt != nil || got.FinishedAt != nil {
		t.Errorf("run = %+v", got)
	}
	if len(w.starter.ids) != 1 || w.starter.ids[0] != got.ID {
		t.Errorf("enqueued %v, want the run %s", w.starter.ids, got.ID)
	}
	a := w.store.started[0]
	if a.TeamID != w.team || a.AgentID != w.agent.ID || a.UserID != w.me.ID || a.Input != "triage the bug reports" {
		t.Errorf("started with %+v", a)
	}
}

// A run started through the API names no session unless it means one; the
// store gives it a direct session of the caller's own.
func TestARunWithNoSessionGetsADirectSessionOfItsOwn(t *testing.T) {
	w := newWorld(t)

	if rec := w.call(t, w.me, http.MethodPost, w.runs(), start("hi", nil)); rec.Code != http.StatusAccepted {
		t.Fatalf("status %d", rec.Code)
	}
	if a := w.store.started[0]; a.SessionID != nil || a.UserID != w.me.ID {
		t.Errorf("started with session %v for %s; want none named, owned by the caller", a.SessionID, a.UserID)
	}
}

func TestARunCanBeStartedInATeamSession(t *testing.T) {
	w := newWorld(t)
	group := w.session("group", nil)

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("hi", &group))

	if rec.Code != http.StatusAccepted || decodeRun(t, rec).SessionID != group {
		t.Errorf("status %d (%s), want 202 in the group session", rec.Code, rec.Body)
	}
}

// A schedule's conversation has one writer, its schedule; a run started
// beside a fire would make the next one skip.
func TestARunCannotBeStartedInASchedulesSession(t *testing.T) {
	w := newWorld(t)
	scheduled := w.session("direct", w.me)
	s := w.store.sessions[scheduled]
	s.ScheduleID = new(uuid.New())
	w.store.sessions[scheduled] = s

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("hi", &scheduled))

	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "run the schedule now") {
		t.Errorf("status %d (%s), want 409", rec.Code, rec.Body)
	}
	if len(w.store.started) != 0 {
		t.Errorf("a run was started: %+v", w.store.started)
	}
}

func TestARunCannotBeStartedInSomeoneElsesDirectSession(t *testing.T) {
	w := newWorld(t)
	theirs := w.session("direct", w.other)

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("hi", &theirs))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", rec.Code)
	}
	if len(w.store.started) != 0 || len(w.starter.ids) != 0 {
		t.Errorf("started %d and enqueued %d after the refusal", len(w.store.started), len(w.starter.ids))
	}
}

// A moderator may follow any conversation, and so may start a run in one.
func TestAModeratorCanStartARunInADirectSession(t *testing.T) {
	w := newWorld(t)
	w.authz.grants = moderator().grants
	theirs := w.session("direct", w.other)

	if rec := w.call(t, w.me, http.MethodPost, w.runs(), start("hi", &theirs)); rec.Code != http.StatusAccepted {
		t.Errorf("status %d (%s), want 202", rec.Code, rec.Body)
	}
}

func TestASessionOfAnotherTeamIsNotFound(t *testing.T) {
	w := newWorld(t)
	foreign := db.Session{ID: uuid.New(), TeamID: uuid.New(), Kind: "group"}
	w.store.sessions[foreign.ID] = foreign

	if rec := w.call(t, w.me, http.MethodPost, w.runs(), start("hi", &foreign.ID)); rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", rec.Code)
	}
}

// The row is committed before the enqueue, and the sweep starts any queued run
// older than 30 s, so a failed enqueue is not the caller's to retry.
func TestAFailedEnqueueStillAnswers202(t *testing.T) {
	w := newWorld(t)
	w.starter.err = errAny

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("hi", nil))

	if rec.Code != http.StatusAccepted || decodeRun(t, rec).Status != "queued" {
		t.Errorf("status %d (%s), want 202 with the queued run", rec.Code, rec.Body)
	}
}

func TestARefusedBodyNeverReachesTheStore(t *testing.T) {
	w := newWorld(t)

	for name, tc := range map[string]struct {
		body any
		says string
	}{
		"no input":          {map[string]any{"agent": "triage"}, "input is required"},
		"empty input":       {start("", nil), "input is required"},
		"input over 100KiB": {start(strings.Repeat("a", maxInputBytes+1), nil), "at most 100 KiB"},
		"a NUL in input":    {start("a\x00b", nil), "NUL"},
		"an unknown field":  {map[string]any{"agent": "triage", "input": "hi", "user_id": "x"}, "invalid request body"},
		"not JSON":          {"{", "invalid request body"},
		"a bad session id":  {map[string]any{"agent": "triage", "input": "hi", "session_id": "nope"}, "invalid request body"},
	} {
		t.Run(name, func(t *testing.T) {
			before := w.store.touched()
			rec := w.call(t, w.me, http.MethodPost, w.runs(), tc.body)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.says) {
				t.Errorf("status %d %q, want 400 saying %q", rec.Code, rec.Body, tc.says)
			}
			if n := w.store.touched() - before; n != 0 {
				t.Errorf("the store was asked %d things", n)
			}
		})
	}
}

func TestAnInputOfExactly100KiBIsAccepted(t *testing.T) {
	w := newWorld(t)

	if rec := w.call(t, w.me, http.MethodPost, w.runs(), start(strings.Repeat("a", maxInputBytes), nil)); rec.Code != http.StatusAccepted {
		t.Errorf("status %d (%s), want 202", rec.Code, rec.Body)
	}
}

func TestAnUnknownAgentIsRefusedByName(t *testing.T) {
	w := newWorld(t)
	b := start("hi", nil)
	b["agent"] = "telepath"

	rec := w.call(t, w.me, http.MethodPost, w.runs(), b)

	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no agent in this team has that name") {
		t.Errorf("status %d %q, want 404 naming the agent as missing", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "telepath") {
		t.Errorf("%q repeats the name back", rec.Body)
	}
	if len(w.store.started) != 0 {
		t.Error("a run was started for an agent that does not exist")
	}
}

// CreateRun selects the agent within the team as it inserts, so one deleted
// after the name was read leaves no row and the same answer.
func TestAnAgentDeletedWhileStartingIsNotFound(t *testing.T) {
	w := newWorld(t)
	w.store.startErr = pgx.ErrNoRows

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("hi", nil))

	if rec.Code != http.StatusNotFound || len(w.starter.ids) != 0 {
		t.Errorf("status %d, %d enqueued; want 404 and nothing enqueued", rec.Code, len(w.starter.ids))
	}
}

// CreateHubRun selects the team as it inserts, so a hub run with no row is a
// team deleted after the request was authorized; no agent was named to miss.
func TestAHubRunWithNoRowSaysTheTeamIsGone(t *testing.T) {
	w := newWorld(t)
	w.withModel()
	w.store.startErr = pgx.ErrNoRows

	rec := w.call(t, w.me, http.MethodPost, w.runs(), map[string]any{"input": "hi"})

	if rec.Code != http.StatusNotFound || strings.TrimSpace(rec.Body.String()) != "no such team" {
		t.Errorf("status %d %q, want 404 %q", rec.Code, rec.Body, "no such team")
	}
	if len(w.starter.ids) != 0 {
		t.Errorf("enqueued %v, want nothing", w.starter.ids)
	}
}

// The store refuses a start in a team deleted since the request was
// authorized. The answer is the one a team that does not exist gets, for an
// agent's run and for the hub's alike.
func TestARunInADeletedTeamIsNotFound(t *testing.T) {
	for name, body := range map[string]map[string]any{
		"an agent's run": start("hi", nil),
		"a hub run":      {"input": "hi"},
	} {
		w := newWorld(t)
		w.withModel()
		w.store.startErr = ErrTeamDeleted

		rec := w.call(t, w.me, http.MethodPost, w.runs(), body)

		if rec.Code != http.StatusNotFound || strings.TrimSpace(rec.Body.String()) != "no such team" {
			t.Errorf("%s: status %d %q, want 404 %q", name, rec.Code, rec.Body, "no such team")
		}
		if len(w.starter.ids) != 0 {
			t.Errorf("%s: enqueued %v, want nothing", name, w.starter.ids)
		}
	}
}

func TestAStartThatFailsIsA500ThatLeaksNothing(t *testing.T) {
	w := newWorld(t)
	w.store.startErr = errAny

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("hi", nil))

	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "reset by peer") {
		t.Errorf("status %d %q, want a 500 that says nothing", rec.Code, rec.Body)
	}
	if len(w.starter.ids) != 0 {
		t.Error("a run that was not written was enqueued")
	}
}

// --- reading and cancelling ---

func TestTheRunIsReadAsItIs(t *testing.T) {
	w := newWorld(t)
	out, msg := "done", "boom"
	r := w.run(w.session("group", nil), "succeeded")
	r.Output, r.Error, r.InputTokens, r.OutputTokens = &out, &msg, 120, 30
	r.CachedInputTokens = 100
	w.store.runs[r.ID] = r

	rec := w.call(t, w.me, http.MethodGet, w.one(r.ID), nil)

	got := decodeRun(t, rec)
	if rec.Code != http.StatusOK || got.ID != r.ID || *got.Output != "done" || *got.Error != "boom" ||
		got.InputTokens != 120 || got.OutputTokens != 30 || got.FinishedAt == nil ||
		got.Spent != 60 || got.TokenBudget != harness.DefaultTokenBudget {
		t.Errorf("status %d, run %+v", rec.Code, got)
	}
	keys := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &keys)
	contract := []string{
		"id", "session_id", "agent", "status", "input", "output", "error",
		"input_tokens", "output_tokens", "spent", "token_budget", "created_at", "started_at", "finished_at",
		"parent_run_id", "depth", "background", "waiting_for", "hub", "builder", "message_id", "delegates", "reply",
	}
	for _, k := range contract {
		if _, ok := keys[k]; !ok {
			t.Errorf("the run has no %q", k)
		}
	}
	for k := range keys {
		if !slices.Contains(contract, k) {
			t.Errorf("the run has %q, which is not in the contract", k)
		}
	}
	if keys["parent_run_id"] != nil || keys["depth"] != float64(0) {
		t.Errorf("a top-level run says parent %v depth %v, want null and 0", keys["parent_run_id"], keys["depth"])
	}
	if keys["background"] != false || keys["waiting_for"] != nil {
		t.Errorf("a finished top-level run says background %v, waiting for %v; want false and null", keys["background"], keys["waiting_for"])
	}
}

// A delegate in the background says so, and a root parked for it says what
// it waits for; a reason a row kept past its wait is never shown.
func TestARunSaysItIsInTheBackgroundAndWhatItWaitsFor(t *testing.T) {
	w := newWorld(t)
	session := w.session("group", nil)
	delegates := "delegates"
	root := w.run(session, "waiting")
	root.WaitingFor = &delegates
	w.store.runs[root.ID] = root
	child := w.run(session, "running")
	child.ParentRunID, child.RootRunID, child.Depth, child.Background = &root.ID, root.ID, 1, true
	w.store.runs[child.ID] = child
	stale := w.run(session, "running")
	stale.WaitingFor = &delegates
	w.store.runs[stale.ID] = stale

	if got := decodeRun(t, w.call(t, w.me, http.MethodGet, w.one(root.ID), nil)); got.Background || got.WaitingFor == nil || *got.WaitingFor != "delegates" {
		t.Errorf("the parked root says background %v, waiting for %v; want false and delegates", got.Background, got.WaitingFor)
	}
	if got := decodeRun(t, w.call(t, w.me, http.MethodGet, w.one(child.ID), nil)); !got.Background || got.WaitingFor != nil {
		t.Errorf("the delegate says background %v, waiting for %v; want true and null", got.Background, got.WaitingFor)
	}
	if got := decodeRun(t, w.call(t, w.me, http.MethodGet, w.one(stale.ID), nil)); got.WaitingFor != nil {
		t.Errorf("a running run says it waits for %v, want null", *got.WaitingFor)
	}
}

// A run started with a budget of its own reads it back.
func TestARunReadsItsOwnBudget(t *testing.T) {
	w := newWorld(t)
	r := w.run(w.session("group", nil), "succeeded")
	budget := int64(2_000_000)
	r.TokenBudget = &budget
	w.store.runs[r.ID] = r

	got := decodeRun(t, w.call(t, w.me, http.MethodGet, w.one(r.ID), nil))
	if got.TokenBudget != budget {
		t.Errorf("token_budget = %d, want the run's own", got.TokenBudget)
	}
}

// A delegate's run, opened by its id, says whose delegate it is.
func TestARunSaysWhoseDelegateItIs(t *testing.T) {
	w := newWorld(t)
	session := w.session("group", nil)
	parent := w.run(session, "running")
	child := w.run(session, "succeeded")
	child.ParentRunID, child.RootRunID, child.Depth = &parent.ID, parent.ID, 1
	w.store.runs[child.ID] = child

	rec := w.call(t, w.me, http.MethodGet, w.one(child.ID), nil)
	got := decodeRun(t, rec)
	if rec.Code != http.StatusOK || got.ParentRunID == nil || *got.ParentRunID != parent.ID || got.Depth != 1 {
		t.Errorf("status %d, parent %v depth %d; want the parent and 1", rec.Code, got.ParentRunID, got.Depth)
	}
}

func TestAnotherPersonsDirectRunIsNotFound(t *testing.T) {
	w := newWorld(t)
	r := w.run(w.session("direct", w.other), "running")

	for name, tc := range map[string]struct{ method, path string }{
		"get":    {http.MethodGet, w.one(r.ID)},
		"cancel": {http.MethodPost, w.one(r.ID) + "/cancel"},
		"events": {http.MethodGet, w.one(r.ID) + "/events"},
	} {
		rec := w.call(t, w.me, tc.method, tc.path, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", name, rec.Code)
		}
	}
	if len(w.store.cancelled) != 0 {
		t.Error("a refused cancel reached the store")
	}
}

func TestAModeratorCanReadADirectRun(t *testing.T) {
	w := newWorld(t)
	w.authz.grants = moderator().grants
	r := w.run(w.session("direct", w.other), "running")

	if rec := w.call(t, w.me, http.MethodGet, w.one(r.ID), nil); rec.Code != http.StatusOK {
		t.Errorf("status %d, want 200", rec.Code)
	}
	if p := w.store.visible[0]; !p.Moderator || p.Viewer != w.me.ID || p.TeamID != w.team {
		t.Errorf("read with %+v", p)
	}
}

func TestTheOwnerOfADirectRunCanReadIt(t *testing.T) {
	w := newWorld(t)
	r := w.run(w.session("direct", w.me), "running")

	if rec := w.call(t, w.me, http.MethodGet, w.one(r.ID), nil); rec.Code != http.StatusOK {
		t.Errorf("status %d, want 200", rec.Code)
	}
	if w.store.visible[0].Moderator {
		t.Error("a member without session:read_all was read as a moderator")
	}
}

// Nothing is holding a queued run, so cancelling it is the whole of it.
func TestCancellingAQueuedRunNeedsNoWorker(t *testing.T) {
	w := newWorld(t)
	r := w.run(w.session("group", nil), "queued")

	rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel", nil)

	if got := decodeRun(t, rec); rec.Code != http.StatusAccepted || got.Status != "cancelled" || got.FinishedAt == nil {
		t.Errorf("status %d, run %+v; want 202 and the run cancelled", rec.Code, got)
	}
}

func TestCancellingARunningRunAsksItsWorker(t *testing.T) {
	w := newWorld(t)
	r := w.run(w.session("group", nil), "running")

	rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel", nil)

	if got := decodeRun(t, rec); rec.Code != http.StatusAccepted || got.Status != "running" {
		t.Errorf("status %d, run %+v; want 202 with it still running until its heartbeat", rec.Code, got)
	}
}

func TestCancellingAFinishedRunIsAConflict(t *testing.T) {
	w := newWorld(t)
	r := w.run(w.session("group", nil), "succeeded")

	if rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel", nil); rec.Code != http.StatusConflict {
		t.Errorf("status %d, want 409", rec.Code)
	}
}

func TestANonUUIDRunIDIs400(t *testing.T) {
	w := newWorld(t)

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, w.runs() + "/nope"},
		{http.MethodPost, w.runs() + "/nope/cancel"},
		{http.MethodGet, w.runs() + "/nope/events"},
	} {
		if rec := w.call(t, w.me, tc.method, tc.path, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%s %s: status %d, want 400", tc.method, tc.path, rec.Code)
		}
	}
	if n := w.store.touched(); n != 0 {
		t.Errorf("the store was asked %d things", n)
	}
}

func TestAReadThatFailsIsA500ThatLeaksNothing(t *testing.T) {
	w := newWorld(t)
	w.store.readErr = errAny

	rec := w.call(t, w.me, http.MethodGet, w.one(uuid.New()), nil)

	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "reset") {
		t.Errorf("status %d %q", rec.Code, rec.Body)
	}
}

// --- who may call ---

func TestStartingAndCancellingNeedRunWrite(t *testing.T) {
	w := newWorld(t)
	w.authz.grants = map[authz.Action]bool{}
	r := w.run(w.session("group", nil), "running")

	for name, path := range map[string]string{"start": w.runs(), "cancel": w.one(r.ID) + "/cancel"} {
		rec := w.call(t, w.me, http.MethodPost, path, start("hi", nil))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", name, rec.Code)
		}
	}
	if len(w.store.started) != 0 || len(w.store.cancelled) != 0 {
		t.Error("a refused write reached the store")
	}
}

func TestAnOutsiderIsToldTheTeamDoesNotExist(t *testing.T) {
	w := newWorld(t)
	outsider := &auth.User{ID: uuid.New(), Issuer: "dev", Subject: "outsider"}
	r := w.run(w.session("group", nil), "running")

	if rec := w.call(t, outsider, http.MethodGet, w.one(r.ID), nil); rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", rec.Code)
	}
}

func TestEveryRouteRefusesARequestWithNoUser(t *testing.T) {
	w := newWorld(t)
	id := uuid.New()

	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, w.runs()},
		{http.MethodGet, w.one(id)},
		{http.MethodGet, w.one(id) + "/events"},
		{http.MethodPost, w.one(id) + "/cancel"},
	} {
		if rec := w.call(t, nil, tc.method, tc.path, start("hi", nil)); rec.Code != http.StatusInternalServerError {
			t.Errorf("%s %s: status %d, want 500", tc.method, tc.path, rec.Code)
		}
	}
	if n := w.store.touched(); n != 0 {
		t.Errorf("the store was asked %d things", n)
	}
}

// --- a session's runs ---

func decodeRuns(t *testing.T, rec *httptest.ResponseRecorder) api.Page[run] {
	t.Helper()

	var out api.Page[run]
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return out
}

func TestASessionsRunsAreListedNewestFirstAsTheyAreRead(t *testing.T) {
	w := newWorld(t)
	group := w.session("group", nil)
	old := w.run(group, "succeeded")
	old.CreatedAt = old.CreatedAt.Add(-time.Minute)
	w.store.runs[old.ID] = old
	recent := w.run(group, "running")
	w.run(w.session("group", nil), "queued")

	rec := w.call(t, w.me, http.MethodGet, w.ofSession(group), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d (%s), want 200", rec.Code, rec.Body)
	}
	page := decodeRuns(t, rec)
	if len(page.Items) != 2 || page.Items[0].ID != recent.ID || page.Items[1].ID != old.ID || page.NextCursor != nil {
		t.Fatalf("page = %+v, want the two runs of this session, newest first, and no next page", page)
	}
	if got := page.Items[1]; got.Status != "succeeded" || got.Agent != "triage" || got.SessionID != group || got.FinishedAt == nil {
		t.Errorf("listed %+v, want the run as GET /runs/{runID} shows it", got)
	}
	if p := w.store.listed[0]; p.SessionID != group || p.PageSize != api.DefaultLimit+1 || p.UseCursor {
		t.Errorf("listed with %+v", p)
	}
}

func TestASessionsRunsPageThroughTheCursor(t *testing.T) {
	w := newWorld(t)
	group := w.session("group", nil)
	at := time.Now()
	for range 3 {
		r := w.run(group, "succeeded")
		r.CreatedAt = at
		w.store.runs[r.ID] = r
	}

	var seen []uuid.UUID
	next := w.ofSession(group) + "?limit=2"
	for range 3 {
		rec := w.call(t, w.me, http.MethodGet, next, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d (%s)", rec.Code, rec.Body)
		}
		page := decodeRuns(t, rec)
		for _, r := range page.Items {
			seen = append(seen, r.ID)
		}
		if page.NextCursor == nil {
			break
		}
		next = w.ofSession(group) + "?limit=2&cursor=" + *page.NextCursor
	}

	if len(seen) != 3 || seen[0] == seen[1] || seen[1] == seen[2] || seen[0] == seen[2] {
		t.Errorf("paged %v, want each of the 3 runs once", seen)
	}
	if p := w.store.listed[1]; !p.UseCursor || !p.AfterCreatedAt.Equal(at) || p.AfterID != seen[1] {
		t.Errorf("second page asked with %+v, want after the last run of the first", p)
	}
}

func TestAnotherPersonsDirectSessionHasNoRunsToList(t *testing.T) {
	w := newWorld(t)
	theirs := w.session("direct", w.other)
	w.run(theirs, "running")

	rec := w.call(t, w.me, http.MethodGet, w.ofSession(theirs), nil)

	if rec.Code != http.StatusNotFound || strings.TrimSpace(rec.Body.String()) != "not found" {
		t.Errorf("status %d %q, want a plain 404", rec.Code, rec.Body)
	}
	if len(w.store.listed) != 0 {
		t.Error("the runs of a session the caller cannot read were listed")
	}
}

func TestASessionOfAnotherTeamHasNoRunsToList(t *testing.T) {
	w := newWorld(t)
	foreign := db.Session{ID: uuid.New(), TeamID: uuid.New(), Kind: "group"}
	w.store.sessions[foreign.ID] = foreign

	if rec := w.call(t, w.me, http.MethodGet, w.ofSession(foreign.ID), nil); rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", rec.Code)
	}
	if len(w.store.listed) != 0 {
		t.Error("another team's session was listed")
	}
}

func TestAModeratorCanListADirectSessionsRuns(t *testing.T) {
	w := newWorld(t)
	w.authz.grants = moderator().grants
	theirs := w.session("direct", w.other)
	r := w.run(theirs, "running")

	rec := w.call(t, w.me, http.MethodGet, w.ofSession(theirs), nil)

	if page := decodeRuns(t, rec); rec.Code != http.StatusOK || len(page.Items) != 1 || page.Items[0].ID != r.ID {
		t.Errorf("status %d, page %+v; want the run", rec.Code, page)
	}
}

func TestTheOwnerOfADirectSessionCanListItsRuns(t *testing.T) {
	w := newWorld(t)
	mine := w.session("direct", w.me)
	w.run(mine, "running")

	if rec := w.call(t, w.me, http.MethodGet, w.ofSession(mine), nil); rec.Code != http.StatusOK {
		t.Errorf("status %d, want 200", rec.Code)
	}
}

func TestARefusedListNeverListsRuns(t *testing.T) {
	w := newWorld(t)
	group := w.session("group", nil)

	for name, tc := range map[string]struct {
		path string
		says string
		// Refused before the session is read, so the store is never asked.
		first bool
	}{
		"a bad session id": {"/teams/" + w.team.String() + "/sessions/nope/runs", "sessionID must be a uuid", true},
		"a bad limit":      {w.ofSession(group) + "?limit=0", "limit must be a positive integer", false},
		"a bad cursor":     {w.ofSession(group) + "?cursor=%21%21", "cursor", false},
	} {
		t.Run(name, func(t *testing.T) {
			before := w.store.touched()
			rec := w.call(t, w.me, http.MethodGet, tc.path, nil)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.says) {
				t.Errorf("status %d %q, want 400 saying %q", rec.Code, rec.Body, tc.says)
			}
			if len(w.store.listed) != 0 {
				t.Error("runs were listed after the refusal")
			}
			if n := w.store.touched() - before; tc.first && n != 0 {
				t.Errorf("the store was asked %d things after a bad session id", n)
			}
		})
	}
}

func TestAFailedListIsA500ThatLeaksNothing(t *testing.T) {
	for name, set := range map[string]func(*fakeStore){
		"reading the session": func(s *fakeStore) { s.sessionErr = errAny },
		"listing the runs":    func(s *fakeStore) { s.listErr = errAny },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			group := w.session("group", nil)
			set(w.store)

			rec := w.call(t, w.me, http.MethodGet, w.ofSession(group), nil)

			if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "reset by peer") {
				t.Errorf("status %d %q, want a 500 that says nothing", rec.Code, rec.Body)
			}
			// The status is committed by the first write, so only the body
			// and the store show work done after the failure.
			if strings.Contains(rec.Body.String(), "items") {
				t.Errorf("a page was written after the 500: %q", rec.Body)
			}
			if w.store.sessionErr != nil && len(w.store.listed) != 0 {
				t.Error("runs were listed after the session could not be read")
			}
		})
	}
}

// --- the hub ---

const noModel = "the team has no model set, so its orchestrator cannot run; set one in the team's settings"

// withModel saves the team's settings with a model, as a team that can run
// its orchestrator has.
func (w *world) withModel() {
	name, maxTokens := "gpt-5", int32(4096)
	w.store.settings = &db.TeamSetting{TeamID: w.team, ModelName: &name, ModelMaxTokens: &maxTokens}
}

// isHub reads "hub" off the wire, apart from the package's own types.
func isHub(t *testing.T, rec *httptest.ResponseRecorder) bool {
	t.Helper()

	var out struct {
		Hub *bool `json:"hub"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	if out.Hub == nil {
		t.Fatalf("%s has no \"hub\"", rec.Body)
	}
	return *out.Hub
}

func TestARunNamingNoAgentIsTheHubs(t *testing.T) {
	for name, body := range map[string]map[string]any{
		"left out": {"input": "what is due this week?"},
		"empty":    {"agent": "", "input": "what is due this week?"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.withModel()

			rec := w.call(t, w.me, http.MethodPost, w.runs(), body)

			if rec.Code != http.StatusAccepted {
				t.Fatalf("status %d (%s), want 202", rec.Code, rec.Body)
			}
			if got := decodeRun(t, rec); got.Agent != "orchestrator" || got.Status != "queued" {
				t.Errorf("run = %+v, want the orchestrator, queued", got)
			}
			if !isHub(t, rec) {
				t.Error("hub = false for a run that named no agent")
			}
			a := w.store.started[0]
			if !a.Hub || a.AgentID != uuid.Nil || a.TeamID != w.team || a.UserID != w.me.ID || a.Input != "what is due this week?" {
				t.Errorf("started with %+v, want the team's hub for the caller", a)
			}
			if len(w.starter.ids) != 1 {
				t.Errorf("enqueued %v, want the hub run", w.starter.ids)
			}
		})
	}
}

// The built-in orchestrator runs on the team's model; with none set it is
// refused before anything is written, and says where to fix it.
func TestTheOrchestratorNeedsTheTeamsModel(t *testing.T) {
	for name, settings := range map[string]*db.TeamSetting{
		"never saved":           nil,
		"saved with no model":   {SearchProvider: "none"},
		"its hub agent deleted": {SearchProvider: "none", HubAgentID: nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			if settings != nil {
				settings.TeamID = w.team
				w.store.settings = settings
			}

			rec := w.call(t, w.me, http.MethodPost, w.runs(), map[string]any{"input": "hi"})

			if rec.Code != http.StatusConflict || strings.TrimSpace(rec.Body.String()) != noModel {
				t.Errorf("status %d %q, want 409 %q", rec.Code, rec.Body, noModel)
			}
			if len(w.store.started) != 0 || len(w.starter.ids) != 0 {
				t.Errorf("%d started, %d enqueued; want nothing", len(w.store.started), len(w.starter.ids))
			}
		})
	}
}

// A chosen hub is an agent with a model of its own.
func TestAChosenHubRunsWithoutTheTeamsModel(t *testing.T) {
	w := newWorld(t)
	w.store.settings = &db.TeamSetting{TeamID: w.team, SearchProvider: "none", HubAgentID: &w.agent.ID}

	rec := w.call(t, w.me, http.MethodPost, w.runs(), map[string]any{"input": "hi"})

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status %d (%s), want 202", rec.Code, rec.Body)
	}
	if got := decodeRun(t, rec); got.Agent != "triage" || !isHub(t, rec) {
		t.Errorf("run = %+v, want triage as the hub", got)
	}
}

func TestARunNamingAnAgentIsUnchanged(t *testing.T) {
	w := newWorld(t)

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("hi", nil))

	if rec.Code != http.StatusAccepted || isHub(t, rec) {
		t.Errorf("status %d hub %v, want 202 and not the hub's", rec.Code, isHub(t, rec))
	}
	if a := w.store.started[0]; a.Hub || a.AgentID != w.agent.ID {
		t.Errorf("started with %+v, want triage, not the hub", a)
	}
}

func TestAFailedSettingsReadStartsNothing(t *testing.T) {
	w := newWorld(t)
	w.store.settingsErr = errAny

	rec := w.call(t, w.me, http.MethodPost, w.runs(), map[string]any{"input": "hi"})

	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "reset by peer") {
		t.Errorf("status %d %q, want a 500 that says nothing", rec.Code, rec.Body)
	}
	if len(w.store.started) != 0 {
		t.Error("a run was started without the settings")
	}
}

// A body that breaks a rule is refused before the settings are read, as it
// is before an agent is.
func TestARefusedHubBodyNeverReachesTheStore(t *testing.T) {
	w := newWorld(t)
	w.withModel()

	rec := w.call(t, w.me, http.MethodPost, w.runs(), map[string]any{"input": ""})

	if rec.Code != http.StatusBadRequest || w.store.touched() != 0 {
		t.Errorf("status %d, store asked %d things; want 400 and nothing asked", rec.Code, w.store.touched())
	}
}

// --- the builder ---

// The builder is an agent on the dashboard channel, where every message has
// its channel: a run started here would have none, so it is refused and the
// caller is told where the builder answers.
func TestABuilderRunIsRefusedHereAndPointedToTheDashboard(t *testing.T) {
	for name, body := range map[string]map[string]any{
		"alone":         {"input": "an agent for support", "builder": true},
		"with an agent": {"input": "hi", "builder": true, "agent": "triage"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.withModel()
			rec := w.call(t, w.me, http.MethodPost, w.runs(), body)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "/sessions") {
				t.Errorf("status %d %q, want 400 naming where the builder answers", rec.Code, rec.Body)
			}
			if w.store.touched() != 0 {
				t.Errorf("the store was asked %d things; want nothing", w.store.touched())
			}
		})
	}
}

// liveTeams answers that no team is deleted. The guard's read-only rule for a
// deleted team is tested once, in internal/api; here it must not get in the way.
type liveTeams struct{}

func (liveTeams) TeamDeleted(context.Context, uuid.UUID) (bool, error) { return false, nil }

// --- the team's run history ---

// root is a top-level run, created at a given time, as the store holds it.
func (w *world) root(session uuid.UUID, status string, at time.Time) db.Run {
	r := w.run(session, status)
	r.RootRunID, r.CreatedAt = r.ID, at
	w.store.runs[r.ID] = r
	return r
}

func TestTheTeamsRunsAreListedNewestFirst(t *testing.T) {
	w := newWorld(t)
	now := time.Now()
	old := w.root(w.session("group", nil), "succeeded", now.Add(-time.Hour))
	recent := w.root(w.session("thread", nil), "running", now)

	rec := w.call(t, w.me, http.MethodGet, w.runs(), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d (%s), want 200", rec.Code, rec.Body)
	}
	page := decodeRuns(t, rec)
	if len(page.Items) != 2 || page.Items[0].ID != recent.ID || page.Items[1].ID != old.ID || page.NextCursor != nil {
		t.Fatalf("page = %+v, want both runs, newest first, and no next page", page)
	}
	if got := page.Items[1]; got.Status != "succeeded" || got.Agent != "triage" || got.FinishedAt == nil {
		t.Errorf("listed %+v, want the run as GET /runs/{runID} shows it", got)
	}

	// No filter given is no filter sent, and the caller is who sees.
	p := w.store.teamListed[0]
	if p.TeamID != w.team || p.Viewer != w.me.ID || p.Moderator || len(p.Statuses) != 0 ||
		p.Since != nil || p.FilterHub || p.UseCursor || p.PageSize != api.DefaultLimit+1 {
		t.Errorf("listed with %+v", p)
	}
}

// Whether a direct conversation's runs are in the history is session:read_all,
// asked of the authorizer and passed to the query.
func TestAModeratorsRunHistoryIncludesEveryConversation(t *testing.T) {
	w := newWorld(t)
	w.authz.grants = moderator().grants

	if rec := w.call(t, w.me, http.MethodGet, w.runs(), nil); rec.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", rec.Code, rec.Body)
	}
	if p := w.store.teamListed[0]; !p.Moderator || p.Viewer != w.me.ID {
		t.Errorf("listed with %+v, want a moderator", p)
	}
}

func TestTheRunHistoryPassesEachFilterAsAsked(t *testing.T) {
	at := time.Date(2026, 11, 4, 9, 30, 0, 0, time.UTC)

	for name, tc := range map[string]struct {
		query string
		check func(db.ListRunsByTeamParams) bool
	}{
		"one status": {"?status=failed", func(p db.ListRunsByTeamParams) bool {
			return slices.Equal(p.Statuses, []string{"failed"})
		}},
		"repeated statuses": {"?status=failed&status=running", func(p db.ListRunsByTeamParams) bool {
			return slices.Equal(p.Statuses, []string{"failed", "running"})
		}},
		"since in UTC": {"?since=2026-11-04T09:30:00Z", func(p db.ListRunsByTeamParams) bool {
			return p.Since != nil && p.Since.Equal(at)
		}},
		"since with an offset": {"?since=2026-11-04T15:00:00%2B05:30", func(p db.ListRunsByTeamParams) bool {
			return p.Since != nil && p.Since.Equal(at)
		}},
		"the hub's":     {"?hub=true", func(p db.ListRunsByTeamParams) bool { return p.FilterHub && p.Hub }},
		"not the hub's": {"?hub=false", func(p db.ListRunsByTeamParams) bool { return p.FilterHub && !p.Hub }},
		"the builder's": {"?builder=true", func(p db.ListRunsByTeamParams) bool { return p.FilterBuilder && p.Builder }},
		"not the builder's": {"?builder=false", func(p db.ListRunsByTeamParams) bool {
			return p.FilterBuilder && !p.Builder && !p.FilterHub
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			if rec := w.call(t, w.me, http.MethodGet, w.runs()+tc.query, nil); rec.Code != http.StatusOK {
				t.Fatalf("status %d (%s)", rec.Code, rec.Body)
			}
			if p := w.store.teamListed[0]; !tc.check(p) {
				t.Errorf("%s listed with %+v", tc.query, p)
			}
		})
	}
}

// A filter that cannot be read is the caller's mistake, said plainly, and
// nothing is listed: an ignored filter would answer a different question.
func TestABadRunHistoryFilterIsRefused(t *testing.T) {
	for name, tc := range map[string]struct{ query, says string }{
		"an unknown status":    {"?status=done", "status must be one of queued, running, waiting, succeeded, failed, cancelled"},
		"a status in capitals": {"?status=FAILED", "status must be one of"},
		"one bad among good":   {"?status=failed&status=nope", "status must be one of"},
		"a date with no time":  {"?since=2026-11-04", "since must be an RFC 3339 time"},
		"a word for a time":    {"?since=yesterday", "since must be an RFC 3339 time"},
		"a word for hub":       {"?hub=maybe", "hub must be true or false"},
		"a word for builder":   {"?builder=maybe", "builder must be true or false"},
		"a bad limit":          {"?limit=0", "limit must be a positive integer"},
		"a bad cursor":         {"?cursor=%21%21", "cursor"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			rec := w.call(t, w.me, http.MethodGet, w.runs()+tc.query, nil)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.says) {
				t.Errorf("status %d %q, want 400 saying %q", rec.Code, rec.Body, tc.says)
			}
			if len(w.store.teamListed) != 0 {
				t.Error("runs were listed after the refusal")
			}
		})
	}
}

func TestTheRunHistoryPagesThroughTheCursor(t *testing.T) {
	w := newWorld(t)
	at := time.Now()
	for range 3 {
		w.root(w.session("group", nil), "succeeded", at)
	}

	var seen []uuid.UUID
	next := w.runs() + "?limit=2&status=succeeded"
	for range 3 {
		rec := w.call(t, w.me, http.MethodGet, next, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d (%s)", rec.Code, rec.Body)
		}
		page := decodeRuns(t, rec)
		for _, r := range page.Items {
			seen = append(seen, r.ID)
		}
		if page.NextCursor == nil {
			break
		}
		next = w.runs() + "?limit=2&status=succeeded&cursor=" + *page.NextCursor
	}

	if len(seen) != 3 || seen[0] == seen[1] || seen[1] == seen[2] || seen[0] == seen[2] {
		t.Errorf("paged %v, want each of the 3 runs once", seen)
	}
	if p := w.store.teamListed[1]; !p.UseCursor || !p.AfterCreatedAt.Equal(at) || p.AfterID != seen[1] ||
		!slices.Equal(p.Statuses, []string{"succeeded"}) {
		t.Errorf("second page asked with %+v, want after the last run of the first, filter kept", p)
	}
}

// Somebody outside the team is not told it exists, and nothing is read.
func TestAnotherTeamsRunHistoryIsNotFound(t *testing.T) {
	w := newWorld(t)
	stranger := &auth.User{ID: uuid.New(), Issuer: "dev", Subject: "stranger"}

	if rec := w.call(t, stranger, http.MethodGet, w.runs(), nil); rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", rec.Code)
	}
	if len(w.store.teamListed) != 0 {
		t.Error("a stranger's request listed the team's runs")
	}
}

func TestAFailedRunHistoryIsA500ThatLeaksNothing(t *testing.T) {
	w := newWorld(t)
	w.store.listErr = errAny

	rec := w.call(t, w.me, http.MethodGet, w.runs(), nil)

	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "reset by peer") ||
		strings.Contains(rec.Body.String(), "items") {
		t.Errorf("status %d %q, want a 500 that says nothing", rec.Code, rec.Body)
	}
}

// --- whom a run handed work to ---

// delegate adds a direct child of root, run by agent, a second after the last.
func (w *world) delegate(root db.Run, agent string, at time.Time) db.Run {
	c := w.run(root.SessionID, "succeeded")
	c.ParentRunID, c.RootRunID, c.Depth, c.AgentName, c.CreatedAt = &root.ID, root.ID, 1, agent, at
	w.store.runs[c.ID] = c
	return c
}

// The list says whom each run handed work to, and never null: a client
// iterates the field without first asking whether it is there.
func TestTheTeamsRunsSayWhomTheyHandedWorkTo(t *testing.T) {
	w := newWorld(t)
	now := time.Now()
	busy := w.root(w.session("group", nil), "succeeded", now)
	quiet := w.root(w.session("group", nil), "succeeded", now.Add(-time.Hour))
	w.delegate(busy, "clerk", now.Add(time.Second))
	w.delegate(busy, "billing", now.Add(2*time.Second))
	w.delegate(busy, "clerk", now.Add(3*time.Second))

	rec := w.call(t, w.me, http.MethodGet, w.runs(), nil)

	page := decodeRuns(t, rec)
	if rec.Code != http.StatusOK || len(page.Items) != 2 {
		t.Fatalf("status %d, page %+v", rec.Code, page)
	}
	if got := page.Items[0].Delegates; page.Items[0].ID != busy.ID || !slices.Equal(got, []string{"clerk", "billing"}) {
		t.Errorf("busy handed work to %v, want [clerk billing]", got)
	}
	if got := page.Items[1].Delegates; page.Items[1].ID != quiet.ID || got == nil || len(got) != 0 {
		t.Errorf("quiet handed work to %#v, want an empty list", got)
	}
	if !strings.Contains(rec.Body.String(), `"delegates":[]`) {
		t.Errorf("a run that handed none is not an empty list in %s", rec.Body)
	}
}

// One read for the page, of the runs on it: never one per run, and never a
// run the page does not show.
func TestARunPageReadsItsDelegatesOnce(t *testing.T) {
	w := newWorld(t)
	now := time.Now()
	shown := w.root(w.session("group", nil), "succeeded", now)
	off := w.root(w.session("group", nil), "succeeded", now.Add(-time.Hour))

	rec := w.call(t, w.me, http.MethodGet, w.runs()+"?limit=1", nil)

	if rec.Code != http.StatusOK || len(w.store.delegatesAsked) != 1 {
		t.Fatalf("status %d, delegates read %d times, want once", rec.Code, len(w.store.delegatesAsked))
	}
	asked := w.store.delegatesAsked[0]
	if !slices.Contains(asked, shown.ID) || slices.Contains(asked, off.ID) {
		t.Errorf("asked about %v, want %s and not the next page's %s", asked, shown.ID, off.ID)
	}
}

func TestASessionsRunsSayWhomTheyHandedWorkTo(t *testing.T) {
	w := newWorld(t)
	session := w.session("group", nil)
	root := w.root(session, "succeeded", time.Now())
	w.delegate(root, "clerk", time.Now())

	rec := w.call(t, w.me, http.MethodGet, "/teams/"+w.team.String()+"/sessions/"+session.String()+"/runs", nil)

	page := decodeRuns(t, rec)
	var got []string
	for _, r := range page.Items {
		if r.ID == root.ID {
			got = r.Delegates
		}
	}
	if rec.Code != http.StatusOK || !slices.Equal(got, []string{"clerk"}) {
		t.Errorf("status %d, root handed work to %v, want [clerk]", rec.Code, got)
	}
}

func TestOneRunSaysWhomItHandedWorkTo(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.session("group", nil), "running", time.Now())
	w.delegate(root, "billing", time.Now())

	rec := w.call(t, w.me, http.MethodGet, w.one(root.ID), nil)

	if got := decodeRun(t, rec).Delegates; rec.Code != http.StatusOK || !slices.Equal(got, []string{"billing"}) {
		t.Errorf("status %d, delegates %v, want [billing]", rec.Code, got)
	}
}

// A delegate's own run lists none: its delegates are in its parent's trace,
// and the query keys on roots, so asking for one would read nothing anyway.
func TestADelegatesOwnRunListsNoDelegates(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.session("group", nil), "running", time.Now())
	child := w.delegate(root, "billing", time.Now())

	rec := w.call(t, w.me, http.MethodGet, w.one(child.ID), nil)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"delegates":[]`) {
		t.Errorf("status %d, body %s, want an empty list", rec.Code, rec.Body)
	}
	for _, ids := range w.store.delegatesAsked {
		if slices.Contains(ids, child.ID) {
			t.Errorf("asked for a delegate's own delegates")
		}
	}
}

// A run just started has handed nothing to anyone: no read is spent finding out.
func TestAStartedRunHasNoDelegatesAndAsksNone(t *testing.T) {
	w := newWorld(t)

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("triage the bug reports", nil))

	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"delegates":[]`) {
		t.Errorf("status %d, body %s, want 202 and an empty list", rec.Code, rec.Body)
	}
	if len(w.store.delegatesAsked) != 0 {
		t.Errorf("a new run read delegates %d times", len(w.store.delegatesAsked))
	}
}

func TestAFailedDelegatesReadIsA500ThatLeaksNothing(t *testing.T) {
	for name, path := range map[string]func(w *world, r db.Run) string{
		"list": func(w *world, _ db.Run) string { return w.runs() },
		"one":  func(w *world, r db.Run) string { return w.one(r.ID) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			r := w.root(w.session("group", nil), "succeeded", time.Now())
			w.store.delegatesErr = errAny

			rec := w.call(t, w.me, http.MethodGet, path(w, r), nil)

			if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "reset by peer") ||
				strings.Contains(rec.Body.String(), r.ID.String()) {
				t.Errorf("status %d %q, want a 500 that says nothing", rec.Code, rec.Body)
			}
		})
	}
}

// --- what became of a run's reply ---

// answering is a root run in its own session that answers a channel, with its
// reply in the outbox as given.
func (w *world) answering(t *testing.T, rp db.ListRunRepliesRow, at time.Time) db.Run {
	t.Helper()
	r := w.root(w.session("group", nil), "succeeded", at)
	r.ReplyToChannel = true
	w.store.runs[r.ID] = r
	rp.RunID = r.ID
	if w.store.replies == nil {
		w.store.replies = map[uuid.UUID]db.ListRunRepliesRow{}
	}
	w.store.replies[r.ID] = rp
	return r
}

func replyOf(t *testing.T, page api.Page[run], id uuid.UUID) *reply {
	t.Helper()
	for _, r := range page.Items {
		if r.ID == id {
			return r.Reply
		}
	}
	t.Fatalf("run %s is not on the page", id)
	return nil
}

// A conversation shows whether each answer reached the sender: sent and when,
// or when it is tried next and why the last try failed, or that it was given up.
func TestAChannelRunSaysWhatBecameOfItsReply(t *testing.T) {
	w := newWorld(t)
	now := time.Now().UTC().Truncate(time.Second)
	failed := "the reply URL answered 503"
	sent := w.answering(t, db.ListRunRepliesRow{Kind: "answer", Status: "sent", Attempts: 1, SentAt: &now, NextAttemptAt: now}, now)
	waiting := w.answering(t, db.ListRunRepliesRow{
		Kind: "answer", Status: "pending", Attempts: 2, LastError: &failed, NextAttemptAt: now.Add(5 * time.Minute),
	}, now.Add(-time.Minute))
	gaveUp := w.answering(t, db.ListRunRepliesRow{
		Kind: "apology", Status: "failed", Attempts: 6, LastError: &failed, NextAttemptAt: now,
	}, now.Add(-2*time.Minute))

	page := decodeRuns(t, w.call(t, w.me, http.MethodGet, w.runs(), nil))

	if got := replyOf(t, page, sent.ID); got == nil || got.Status != "sent" || got.SentAt == nil ||
		!got.SentAt.Equal(now) || got.NextAttemptAt != nil {
		t.Errorf("sent reply = %+v, want sent at %v and no next attempt", got, now)
	}
	if got := replyOf(t, page, waiting.ID); got == nil || got.Status != "pending" || got.Attempts != 2 ||
		got.LastError == nil || *got.LastError != failed || got.NextAttemptAt == nil || !got.NextAttemptAt.Equal(now.Add(5*time.Minute)) {
		t.Errorf("waiting reply = %+v, want pending with the next attempt and the last error", got)
	}
	if got := replyOf(t, page, gaveUp.ID); got == nil || got.Status != "failed" || got.Kind != "apology" ||
		got.NextAttemptAt != nil || got.LastError == nil {
		t.Errorf("given-up reply = %+v, want failed with its error and no next attempt", got)
	}
}

// A run started from the dashboard answers there. It has no reply, says so as
// null, and costs the page no read of the outbox.
func TestARunThatAnswersNoChannelHasNoReplyAndAsksNothing(t *testing.T) {
	w := newWorld(t)
	r := w.root(w.session("group", nil), "succeeded", time.Now())

	rec := w.call(t, w.me, http.MethodGet, w.runs(), nil)

	if !strings.Contains(rec.Body.String(), `"reply":null`) {
		t.Errorf("body %s, want reply null", rec.Body)
	}
	if replyOf(t, decodeRuns(t, rec), r.ID) != nil {
		t.Error("a dashboard run has a reply")
	}
	if len(w.store.repliesAsked) != 0 {
		t.Errorf("read the outbox %d times for a page with no channel run", len(w.store.repliesAsked))
	}
}

// One read for the page, for its channel runs only, after the cursor row is cut.
func TestARunPageReadsItsRepliesOnce(t *testing.T) {
	w := newWorld(t)
	now := time.Now()
	shown := w.answering(t, db.ListRunRepliesRow{Kind: "answer", Status: "pending"}, now)
	dashboard := w.root(w.session("group", nil), "succeeded", now.Add(-time.Minute))
	off := w.answering(t, db.ListRunRepliesRow{Kind: "answer", Status: "pending"}, now.Add(-time.Hour))

	rec := w.call(t, w.me, http.MethodGet, w.runs()+"?limit=2", nil)

	if rec.Code != http.StatusOK || len(w.store.repliesAsked) != 1 {
		t.Fatalf("status %d, replies read %d times, want once", rec.Code, len(w.store.repliesAsked))
	}
	asked := w.store.repliesAsked[0]
	if !slices.Equal(asked, []uuid.UUID{shown.ID}) || slices.Contains(asked, dashboard.ID) || slices.Contains(asked, off.ID) {
		t.Errorf("asked about %v, want only %s", asked, shown.ID)
	}
}

func TestOneRunSaysWhatBecameOfItsReply(t *testing.T) {
	w := newWorld(t)
	r := w.answering(t, db.ListRunRepliesRow{Kind: "answer", Status: "pending", NextAttemptAt: time.Now()}, time.Now())

	got := decodeRun(t, w.call(t, w.me, http.MethodGet, w.one(r.ID), nil))

	if got.Reply == nil || got.Reply.Status != "pending" {
		t.Errorf("reply = %+v, want the pending one", got.Reply)
	}
}

// A page whose replies cannot be read is a failure, not a page that claims
// its answers were never sent.
func TestARunPageWhoseRepliesCannotBeReadFails(t *testing.T) {
	w := newWorld(t)
	w.answering(t, db.ListRunRepliesRow{Kind: "answer", Status: "sent"}, time.Now())
	w.store.repliesErr = errors.New("connection reset")

	if rec := w.call(t, w.me, http.MethodGet, w.runs(), nil); rec.Code != http.StatusInternalServerError {
		t.Errorf("status %d, want 500", rec.Code)
	}
}

// A message to a busy session goes to the run working there: 200 with that
// run, not 202 with a new one, and nothing more is queued.
func TestStartingARunInABusySessionAnswersWithTheRunItSteered(t *testing.T) {
	w := newWorld(t)
	group := w.session("group", nil)
	working := db.Run{
		ID: uuid.New(), RootRunID: uuid.New(), TeamID: w.team, SessionID: group, AgentName: "triage",
		Status: "running", Input: "audit the exports", CreatedAt: time.Now(),
	}
	working.RootRunID = working.ID
	w.store.working = &working

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("and the imports", &group))

	if rec.Code != http.StatusOK || decodeRun(t, rec).ID != working.ID {
		t.Fatalf("status %d (%s), want 200 with the run already working", rec.Code, rec.Body)
	}
	if len(w.starter.ids) != 0 {
		t.Errorf("enqueued %v; a steer starts nothing", w.starter.ids)
	}
}

// A steer that gave up what the run waited for its writer to approve comes
// back with the run queued again, at its next attempt; the handler hands that
// attempt to the workers. A running run that was only steered is not.
func TestASteerThatQueuedTheRunAgainHandsItBack(t *testing.T) {
	w := newWorld(t)
	group := w.session("group", nil)
	waited := db.Run{
		ID: uuid.New(), TeamID: w.team, SessionID: group, AgentName: "triage",
		Status: "queued", Attempt: 2, Input: "email the invoice", CreatedAt: time.Now(),
	}
	waited.RootRunID = waited.ID
	w.store.working = &waited

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("send it to Bob instead", &group))

	if rec.Code != http.StatusOK || decodeRun(t, rec).ID != waited.ID {
		t.Fatalf("status %d (%s), want 200 with the steered run", rec.Code, rec.Body)
	}
	if want := []string{waited.ID.String() + ":2"}; !slices.Equal(w.starter.resumed, want) || len(w.starter.ids) != 0 {
		t.Errorf("resumed %v, enqueued %v; want %v and nothing new", w.starter.resumed, w.starter.ids, want)
	}
}

func TestARunCannotBeStartedInAChannelsSession(t *testing.T) {
	w := newWorld(t)
	group := w.session("group", nil)
	w.store.startErr = ErrChannelSession

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("hello", &group))

	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "channel") {
		t.Fatalf("status %d (%s), want 409 naming the channel", rec.Code, rec.Body)
	}
}

// A start that loses the race for its agent's transcript is told so, as a
// conflict to send again, not as a server error.
func TestAStartThatLosesItsAgentsTranscriptIsAConflict(t *testing.T) {
	w := newWorld(t)
	session := w.session("group", nil)
	w.store.startErr = ErrAgentBusy

	rec := w.call(t, w.me, http.MethodPost, w.runs(), start("hello", &session))

	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "send the input again") {
		t.Fatalf("status %d (%s), want 409 asking to send it again", rec.Code, rec.Body)
	}
	if len(w.starter.ids) != 0 || len(w.starter.resumed) != 0 {
		t.Errorf("enqueued %v, resumed %v; want nothing handed to the workers", w.starter.ids, w.starter.resumed)
	}
}

// A run says which message it answers, so a client lists that message's files
// beside it; a run started any other way says none.
func TestARunNamesTheMessageItAnswers(t *testing.T) {
	w := newWorld(t)
	session := w.session("group", nil)
	r := w.run(session, "succeeded")
	msg := uuid.New()
	r.MessageID = &msg
	w.store.runs[r.ID] = r
	other := w.run(session, "succeeded")

	for id, want := range map[uuid.UUID]*uuid.UUID{r.ID: &msg, other.ID: nil} {
		rec := w.call(t, w.me, http.MethodGet, w.runs()+"/"+id.String(), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d (%s)", rec.Code, rec.Body)
		}
		got := decodeRun(t, rec).MessageID
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Errorf("run %s names message %v, want %v", id, got, want)
		}
	}
}

// chained puts runs in one chain, the first its start.
func (w *world) chained(runs ...db.Run) uuid.UUID {
	chain := uuid.New()
	for i, r := range runs {
		hop := int32(i)
		r.ChainID, r.ChainHop = &chain, &hop
		w.store.runs[r.ID] = r
	}
	return chain
}

// ?chain= is a boolean as Go reads one: true in any spelling stops the
// chain, false cancels the run alone, anything else is a 400 that changes
// nothing.
func TestCancelReadsChainAsABoolean(t *testing.T) {
	for _, c := range []struct {
		value string
		code  int
		chain bool
	}{
		{"true", http.StatusAccepted, true},
		{"1", http.StatusAccepted, true},
		{"TRUE", http.StatusAccepted, true},
		{"false", http.StatusAccepted, false},
		{"maybe", http.StatusBadRequest, false},
	} {
		t.Run(c.value, func(t *testing.T) {
			w := newWorld(t)
			r := w.run(w.session("group", nil), "queued")
			chain := w.chained(r)
			rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel?chain="+c.value, nil)
			if rec.Code != c.code {
				t.Fatalf("status %d (%s), want %d", rec.Code, rec.Body, c.code)
			}
			stopped := w.store.stoppedBy != nil
			if stopped != c.chain {
				t.Errorf("chain stopped = %v, want %v", stopped, c.chain)
			}
			if c.code == http.StatusBadRequest && len(w.store.cancelled) != 0 {
				t.Errorf("a malformed chain cancelled %v", w.store.cancelled)
			}
			if c.chain && !strings.Contains(rec.Body.String(), `"chain":"`+chain.String()+`"`) {
				t.Errorf("body %s, want the chain stopped", rec.Body)
			}
		})
	}
}

// A chain stop is the caller's, by their id: the API passes no email for
// the chat to be told, leaving the store to name them as they go by.
func TestAChainStopNamesTheCallerByIDNotEmail(t *testing.T) {
	w := newWorld(t)
	email := "priya@acme.example"
	w.me.Email = &email
	r := w.run(w.session("group", nil), "queued")
	w.chained(r)
	if rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel?chain=true", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if w.store.stoppedBy == nil || *w.store.stoppedBy != w.me.ID {
		t.Errorf("stopped by %v, want the caller", w.store.stoppedBy)
	}
	if w.store.stoppedWho == nil || *w.store.stoppedWho != "" {
		t.Errorf("the chat would be told %v, want nothing from the API (never the email)", w.store.stoppedWho)
	}
}

// A run in no chain cannot have one stopped; a chain with nothing at work
// says so. Neither cancels anything.
func TestAChainStopSaysWhyItCannot(t *testing.T) {
	w := newWorld(t)
	alone := w.run(w.session("group", nil), "queued")
	if rec := w.call(t, w.me, http.MethodPost, w.one(alone.ID)+"/cancel?chain=true", nil); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "in no chain") {
		t.Errorf("a run in no chain = %d %s, want 400", rec.Code, rec.Body)
	}
	done := w.run(w.session("group", nil), "succeeded")
	w.chained(done)
	if rec := w.call(t, w.me, http.MethodPost, w.one(done.ID)+"/cancel?chain=true", nil); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "nothing left to stop") {
		t.Errorf("an idle chain = %d %s, want 409", rec.Code, rec.Body)
	}
	if len(w.store.cancelled) != 0 {
		t.Errorf("cancelled %v", w.store.cancelled)
	}
}

// A run handed over says its chain and who handed it the work; one in no
// chain says neither.
func TestARunSaysItsChainAndWhoHandedItOver(t *testing.T) {
	w := newWorld(t)
	session := w.session("group", nil)
	first, handed := w.root(session, "succeeded", time.Now()), w.root(session, "running", time.Now())
	w.chained(first, handed)
	w.store.chainPath = []string{"scout", "triage"}
	w.store.handedBy = map[uuid.UUID]db.HandoverOfRunRow{handed.ID: {FromRunID: &first.ID, FromAgent: "scout"}}
	alone := w.root(session, "running", time.Now())

	got := decodeRun(t, w.call(t, w.me, http.MethodGet, w.one(handed.ID), nil))
	if got.Chain == nil || got.Chain.Hop != 1 || !slices.Equal(got.Chain.Path, []string{"scout", "triage"}) {
		t.Errorf("chain = %+v, want hop 1 of scout → triage", got.Chain)
	}
	if got.HandedOverBy == nil || got.HandedOverBy.Agent != "scout" {
		t.Errorf("handed over by %+v, want scout", got.HandedOverBy)
	}
	if rec := w.call(t, w.me, http.MethodGet, w.one(alone.ID), nil); strings.Contains(rec.Body.String(), `"chain"`) ||
		strings.Contains(rec.Body.String(), "handed_over_by") {
		t.Errorf("a run in no chain says %s", rec.Body)
	}
}

// A run or its chain deleted between the read and the stop is not there: a
// 404, never "nothing running".
func TestAChainStopOfARunGoneIsNotFound(t *testing.T) {
	w := newWorld(t)
	r := w.run(w.session("group", nil), "queued")
	w.chained(r)
	w.store.stopErr = pgx.ErrNoRows
	if rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel?chain=true", nil); rec.Code != http.StatusNotFound {
		t.Errorf("status %d (%s), want 404", rec.Code, rec.Body)
	}
}

// A chain's stop says what it called off as well as what it asked to stop.
func TestAChainStopSaysWhatItCalledOff(t *testing.T) {
	w := newWorld(t)
	r := w.run(w.session("group", nil), "queued")
	w.chained(r)
	w.store.stopRefused = 2
	rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel?chain=true", nil)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"called_off":2`) {
		t.Errorf("status %d, body %s; want 202 with called_off 2", rec.Code, rec.Body)
	}
}

// A stop that could not ask one of its runs still answers what it did,
// part_way set, never a bare 500.
func TestAChainStopLeftPartWaySaysSo(t *testing.T) {
	w := newWorld(t)
	r := w.run(w.session("group", nil), "queued")
	w.chained(r)
	w.store.stopErr = fmt.Errorf("ask run: %w", db.ErrStopPartWay)
	rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel?chain=true", nil)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"part_way":true`) ||
		!strings.Contains(rec.Body.String(), r.ID.String()) {
		t.Errorf("status %d, body %s; want 202 naming what was asked, part_way true", rec.Code, rec.Body)
	}
}

// A stop whose chat line failed is still a stop: 202, untold set.
func TestAChainStopNotToldSaysSo(t *testing.T) {
	w := newWorld(t)
	r := w.run(w.session("group", nil), "queued")
	w.chained(r)
	w.store.stopErr = fmt.Errorf("tell the chat: %w", db.ErrStopUntold)
	rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel?chain=true", nil)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"untold":true`) || !strings.Contains(rec.Body.String(), `"part_way":false`) {
		t.Errorf("status %d, body %s; want 202, untold, not part-way", rec.Code, rec.Body)
	}
}

// Any other failure is a 500 that says nothing of the error.
func TestAChainStopThatFailedIsAServerError(t *testing.T) {
	w := newWorld(t)
	r := w.run(w.session("group", nil), "queued")
	w.chained(r)
	w.store.stopErr = errors.New("connection to 10.0.0.7 refused")
	rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel?chain=true", nil)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "10.0.0.7") {
		t.Errorf("status %d, body %s; want a 500 that leaks nothing", rec.Code, rec.Body)
	}
}

// A stop part-way and untold says both; one whose untold error carries a
// missing row is still a stop, not a 404.
func TestAChainStopSaysEachWayItFellShort(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want []string
	}{
		"both":        {errors.Join(fmt.Errorf("a: %w", db.ErrStopPartWay), fmt.Errorf("b: %w", db.ErrStopUntold)), []string{`"part_way":true`, `"untold":true`}},
		"untold, row": {fmt.Errorf("line: %w: %w", db.ErrStopUntold, pgx.ErrNoRows), []string{`"untold":true`}},
	} {
		w := newWorld(t)
		r := w.run(w.session("group", nil), "queued")
		w.chained(r)
		w.store.stopErr = c.err
		rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel?chain=true", nil)
		if rec.Code != http.StatusAccepted {
			t.Errorf("%s: status %d, want 202", name, rec.Code)
		}
		for _, want := range c.want {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s: body %s, want %s", name, rec.Body, want)
			}
		}
	}
}

// A part-way stop that asked no run says so with an empty list, never null.
func TestAChainStopThatAskedNoRunListsNone(t *testing.T) {
	w := newWorld(t)
	r := w.run(w.session("group", nil), "queued")
	w.chained(r)
	w.store.stopErr, w.store.stopAskedNone = fmt.Errorf("x: %w", db.ErrStopPartWay), true
	rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel?chain=true", nil)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"ended":[]`) || !strings.Contains(rec.Body.String(), `"part_way":true`) {
		t.Errorf("status %d, body %s; want 202, ended [], part_way", rec.Code, rec.Body)
	}
}

// Stopping a chain needs run:write, and one refused reaches no store.
func TestAChainStopNeedsRunWrite(t *testing.T) {
	w := newWorld(t)
	w.authz.grants = map[authz.Action]bool{}
	r := w.run(w.session("group", nil), "queued")
	w.chained(r)
	rec := w.call(t, w.me, http.MethodPost, w.one(r.ID)+"/cancel?chain=true", nil)
	if rec.Code != http.StatusForbidden || w.store.stoppedWho != nil {
		t.Errorf("status %d, stopped %v; want 403 and the store untouched", rec.Code, w.store.stoppedWho)
	}
}

// A run a schedule started names it, in a list and on its own read; a run a
// person started names nothing, and only top-level runs are asked about.
func TestARunNamesTheScheduleThatStartedIt(t *testing.T) {
	w := newWorld(t)
	group := w.session("group", nil)
	fired := w.run(group, "succeeded")
	person := w.run(group, "succeeded")
	person.CreatedAt = fired.CreatedAt.Add(-time.Minute)
	w.store.runs[person.ID] = person
	schedule := uuid.New()
	w.store.triggers = map[uuid.UUID]db.RunTriggersRow{
		fired.ID: {RunID: fired.ID, Kind: "schedule", ID: schedule, Name: "Morning report"},
	}

	rec := w.call(t, w.me, http.MethodGet, w.ofSession(group), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d (%s)", rec.Code, rec.Body)
	}
	page := decodeRuns(t, rec)
	if len(page.Items) != 2 || page.Items[0].Trigger == nil || *page.Items[0].Trigger != (runTrigger{Kind: "schedule", ID: schedule, Name: "Morning report"}) ||
		page.Items[1].Trigger != nil {
		t.Errorf("listed %+v, want the fired run naming its schedule and the person's naming nothing", page.Items)
	}

	rec = w.call(t, w.me, http.MethodGet, w.one(fired.ID), nil)
	if got := decodeRun(t, rec); rec.Code != http.StatusOK || got.Trigger == nil || got.Trigger.Name != "Morning report" {
		t.Errorf("read %d %+v, want it naming its schedule", rec.Code, got.Trigger)
	}
	rec = w.call(t, w.me, http.MethodGet, w.one(person.ID), nil)
	if strings.Contains(rec.Body.String(), `"trigger"`) {
		t.Errorf("a person's run says %s, want no trigger", rec.Body)
	}
}

// What started the runs failing to read fails the list and a single read,
// leaking nothing.
func TestAFailedTriggerReadFailsTheList(t *testing.T) {
	w := newWorld(t)
	group := w.session("group", nil)
	run := w.run(group, "succeeded")
	w.store.triggersErr = errors.New("connection reset by 10.0.0.7")

	for _, path := range []string{w.ofSession(group), w.one(run.ID)} {
		rec := w.call(t, w.me, http.MethodGet, path, nil)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "10.0.0.7") {
			t.Errorf("%s: status %d %q, want a 500 that says nothing of the cause", path, rec.Code, rec.Body)
		}
	}
}
