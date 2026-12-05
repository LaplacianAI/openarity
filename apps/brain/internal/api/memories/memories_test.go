package memories

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

// later is a day a year from now: a fixed date would pass, and the add
// would be refused.
var later = time.Now().UTC().AddDate(1, 0, 0).Format(time.DateOnly)

func TestMain(m *testing.M) { os.Exit(storetest.Main(m)) }

type world struct {
	store  *store.Store
	raw    *pgx.Conn
	team   uuid.UUID
	person uuid.UUID
	other  uuid.UUID
	agent  uuid.UUID
	group  uuid.UUID
	holds  map[authz.Action]bool
}

func newWorld(t *testing.T) *world {
	t.Helper()
	dsn := storetest.Migrated(t, func(ctx context.Context, dsn string) error {
		s, err := store.New(ctx, dsn)
		if err != nil {
			return err
		}
		defer s.Close()
		_, err = s.Migrate(ctx)
		return err
	})
	s, err := store.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(s.Close)
	raw, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.WithoutCancel(t.Context())) })

	// A member's permissions, as rbac.json grants them.
	w := &world{store: s, raw: raw, holds: map[authz.Action]bool{"memory:read": true, "memory:write": true, "agent:write": true}}
	w.scan(t, &w.team, `INSERT INTO teams (name) VALUES ('ops') RETURNING id`)
	w.scan(t, &w.person, `INSERT INTO users (issuer, subject) VALUES ('dev', 'person') RETURNING id`)
	w.scan(t, &w.other, `INSERT INTO users (issuer, subject) VALUES ('dev', 'other') RETURNING id`)
	if _, err := raw.Exec(t.Context(), `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member'), ($1, $3, 'member')`,
		w.team, w.person, w.other); err != nil {
		t.Fatal(err)
	}
	w.scan(t, &w.agent, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'deployer', 'test/model', 1024, 'react', 5) RETURNING id`, w.team)
	var ch uuid.UUID
	w.scan(t, &ch, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Acme') RETURNING id`, w.team)
	w.scan(t, &w.group, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, 'C1', 'group') RETURNING id`, w.team, ch)
	return w
}

func (w *world) scan(t *testing.T, dst any, sql string, args ...any) {
	t.Helper()
	if err := w.raw.QueryRow(t.Context(), sql, args...).Scan(dst); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

type fakeAuthz struct{ holds map[authz.Action]bool }

func (*fakeAuthz) IsSuperAdmin(*auth.User) bool { return false }
func (f *fakeAuthz) Can(_ context.Context, _ *auth.User, a authz.Action, _ authz.Resource) (bool, error) {
	return f.holds[a], nil
}

func (*fakeAuthz) CanInAnyTeam(context.Context, *auth.User, authz.Action) (bool, error) {
	return false, nil
}

type liveTeams struct{}

func (liveTeams) TeamDeleted(context.Context, uuid.UUID) (bool, error) { return false, nil }

var routes = []struct{ method, path string }{
	{"GET", "/teams/{id}/memories"},
	{"POST", "/teams/{id}/memories"},
	{"GET", "/teams/{id}/memories/{memoryID}"},
	{"GET", "/teams/{id}/memories/{memoryID}/history"},
	{"PATCH", "/teams/{id}/memories/{memoryID}"},
	{"DELETE", "/teams/{id}/memories/{memoryID}"},
	{"POST", "/teams/{id}/memories/{memoryID}/restore"},
	{"GET", "/teams/{id}/me/memories"},
	{"POST", "/teams/{id}/me/memories"},
	{"DELETE", "/teams/{id}/me/memories"},
	{"PATCH", "/teams/{id}/me/memories/{memoryID}"},
	{"DELETE", "/teams/{id}/me/memories/{memoryID}"},
}

// serve answers a request as user, the guard passing every route through as
// a member's: the permission each route needs is rbac.json's, tested there.
func (w *world) serve(t *testing.T, user uuid.UUID, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequestWithContext(t.Context(), method, "/teams/"+w.team.String()+path, rd)
	req.Header.Set("Content-Type", "application/json")
	rs := authz.NewRoutes()
	for _, r := range routes {
		if err := rs.Add(r.method, r.path, "member", nil); err != nil {
			t.Fatalf("route: %v", err)
		}
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := http.NewServeMux()
	az := &fakeAuthz{holds: w.holds}
	New(logger, w.store, az, memory.New(w.store)).Register(mux, api.NewGuard(rs, az, liveTeams{}, logger))
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{
		ID: user, Issuer: "dev", Subject: "someone",
		Teams: []auth.Membership{{TeamID: w.team, Name: "ops", Role: "member"}},
	}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return v
}

func want(t *testing.T, rec *httptest.ResponseRecorder, status int, says string) {
	t.Helper()
	if rec.Code != status || !strings.Contains(rec.Body.String(), says) {
		t.Fatalf("got %d %q, want %d saying %q", rec.Code, rec.Body.String(), status, says)
	}
}

func (w *world) add(t *testing.T, body map[string]any) view {
	t.Helper()
	rec := w.serve(t, w.person, "POST", "/memories", body)
	want(t, rec, http.StatusCreated, "")
	return decode[view](t, rec)
}

func TestTheTeamsMemoryIsAddedListedAndReadBack(t *testing.T) {
	w := newWorld(t)
	m := w.add(t, map[string]any{"scope": "team", "text": "Prod runs on GCP.", "always": true, "valid_until": later})
	if m.Scope != "team" || !m.Always || m.ValidUntil == nil || *m.ValidUntil != later || m.Source != "person" {
		t.Errorf("added %+v", m)
	}
	page := decode[api.Page[view]](t, w.serve(t, w.person, "GET", "/memories", nil))
	if len(page.Items) != 1 || page.Items[0].ID != m.ID {
		t.Errorf("listed %+v", page.Items)
	}
	got := decode[view](t, w.serve(t, w.person, "GET", "/memories/"+m.ID.String(), nil))
	if got.Text != "Prod runs on GCP." {
		t.Errorf("read %+v", got)
	}
}

func TestEachScopeTakesItsOwnPermission(t *testing.T) {
	w := newWorld(t)
	w.holds["memory:write"] = false
	want(t, w.serve(t, w.person, "POST", "/memories", map[string]any{"scope": "team", "text": "x"}), http.StatusForbidden, "")
	w.holds["agent:write"] = false
	want(t, w.serve(t, w.person, "POST", "/memories", map[string]any{"scope": "agent", "agent_id": w.agent, "text": "x"}), http.StatusForbidden, "")
	// A conversation's memory takes reading every conversation, to write or
	// to read.
	want(t, w.serve(t, w.person, "POST", "/memories", map[string]any{"scope": "conversation", "session_id": w.group, "text": "x"}), http.StatusForbidden, "")
	want(t, w.serve(t, w.person, "GET", "/memories?session="+w.group.String(), nil), http.StatusForbidden, "")

	w.holds["session:read_all"] = true
	c := w.add(t, map[string]any{"scope": "conversation", "session_id": w.group, "text": "This thread is about 3.2."})
	page := decode[api.Page[view]](t, w.serve(t, w.person, "GET", "/memories?session="+w.group.String(), nil))
	if len(page.Items) != 1 || page.Items[0].ID != c.ID {
		t.Errorf("listed %+v", page.Items)
	}
	w.holds["session:read_all"] = false
	want(t, w.serve(t, w.person, "GET", "/memories/"+c.ID.String(), nil), http.StatusForbidden, "")
}

func TestAnOwnerIsNamedOnlyAsItsScopeTakes(t *testing.T) {
	w := newWorld(t)
	for _, c := range []struct {
		body map[string]any
		says string
	}{
		{map[string]any{"scope": "user", "text": "x"}, "/me/memories"},
		{map[string]any{"scope": "team", "agent_id": w.agent, "text": "x"}, "names no agent_id"},
		{map[string]any{"scope": "agent", "text": "x"}, "names agent_id"},
		{map[string]any{"scope": "conversation", "agent_id": w.agent, "text": "x"}, "names session_id"},
		{map[string]any{"scope": "team", "text": "x", "valid_until": "next week"}, "YYYY-MM-DD"},
		{map[string]any{"scope": "team", "text": "x", "valid_until": "2020-01-01"}, "has passed"},
		{map[string]any{"scope": "team", "text": ""}, "needs some text"},
	} {
		want(t, w.serve(t, w.person, "POST", "/memories", c.body), http.StatusBadRequest, c.says)
	}
	want(t, w.serve(t, w.person, "POST", "/memories", map[string]any{"scope": "agent", "agent_id": uuid.New(), "text": "x"}),
		http.StatusNotFound, "agent not found")
	want(t, w.serve(t, w.person, "GET", "/memories?scope=user", nil), http.StatusBadRequest, "/me/memories")
}

func TestAPersonsOwnMemoryIsNeverReadByAnyoneElse(t *testing.T) {
	w := newWorld(t)
	rec := w.serve(t, w.person, "POST", "/me/memories", map[string]any{"text": "Works in IST.", "always": true})
	want(t, rec, http.StatusCreated, "")
	mine := decode[view](t, rec)

	// Not under /memories, even holding every permission.
	for _, a := range []authz.Action{"memory:read", "memory:write", "agent:write", "session:read_all", "membership:write"} {
		w.holds[a] = true
	}
	want(t, w.serve(t, w.other, "GET", "/memories/"+mine.ID.String(), nil), http.StatusNotFound, "")
	want(t, w.serve(t, w.other, "GET", "/memories/"+mine.ID.String()+"/history", nil), http.StatusNotFound, "")
	want(t, w.serve(t, w.other, "DELETE", "/memories/"+mine.ID.String(), nil), http.StatusNotFound, "")
	// Another person's /me is their own.
	want(t, w.serve(t, w.other, "PATCH", "/me/memories/"+mine.ID.String(), map[string]any{"text": "hijacked"}), http.StatusNotFound, "")
	want(t, w.serve(t, w.other, "DELETE", "/me/memories/"+mine.ID.String(), nil), http.StatusNotFound, "")
	theirs := decode[api.Page[view]](t, w.serve(t, w.other, "GET", "/me/memories", nil))
	if len(theirs.Items) != 0 {
		t.Errorf("another person's list shows %+v", theirs.Items)
	}
	// Not by the person either: the team's routes are not for their own.
	want(t, w.serve(t, w.person, "GET", "/memories/"+mine.ID.String(), nil), http.StatusNotFound, "")

	got := decode[api.Page[view]](t, w.serve(t, w.person, "GET", "/me/memories", nil))
	if len(got.Items) != 1 || got.Items[0].Text != "Works in IST." {
		t.Errorf("their own list = %+v", got.Items)
	}
}

func TestAPersonEditsDeletesAndForgetsTheirOwn(t *testing.T) {
	w := newWorld(t)
	one := decode[view](t, w.serve(t, w.person, "POST", "/me/memories", map[string]any{"text": "Works in IST."}))
	w.serve(t, w.person, "POST", "/me/memories", map[string]any{"text": "Prefers short answers."})
	w.serve(t, w.other, "POST", "/me/memories", map[string]any{"text": "Works in CET."})

	rec := w.serve(t, w.person, "PATCH", "/me/memories/"+one.ID.String(), map[string]any{"always": true})
	want(t, rec, http.StatusOK, "")
	edited := decode[view](t, rec)
	if edited.Text != "Works in IST." || !edited.Always {
		t.Errorf("edited %+v, want the text kept and always on", edited)
	}
	want(t, w.serve(t, w.person, "DELETE", "/me/memories/"+edited.ID.String(), nil), http.StatusNoContent, "")

	got := decode[forgotten](t, w.serve(t, w.person, "DELETE", "/me/memories", nil))
	if got.Deleted != 1 {
		t.Errorf("forgot %d, want 1", got.Deleted)
	}
	theirs := decode[api.Page[view]](t, w.serve(t, w.other, "GET", "/me/memories", nil))
	if len(theirs.Items) != 1 {
		t.Errorf("forgetting took another person's: %+v", theirs.Items)
	}
}

func TestAnEditDropAndRestoreKeepTheHistory(t *testing.T) {
	w := newWorld(t)
	m := w.add(t, map[string]any{"scope": "team", "text": "Alice is on billing.", "valid_until": later})

	rec := w.serve(t, w.person, "PATCH", "/memories/"+m.ID.String(), map[string]any{"text": "Alice moved to payments.", "valid_until": nil})
	want(t, rec, http.StatusOK, "")
	edited := decode[view](t, rec)
	if edited.Replaces == nil || *edited.Replaces != m.ID || edited.ValidUntil != nil {
		t.Errorf("edited %+v, want it to replace the old one with no date", edited)
	}
	want(t, w.serve(t, w.person, "DELETE", "/memories/"+edited.ID.String(), nil), http.StatusNoContent, "")
	dropped := decode[api.Page[view]](t, w.serve(t, w.person, "GET", "/memories?status=dropped", nil))
	if len(dropped.Items) != 1 || dropped.Items[0].ID != edited.ID {
		t.Errorf("dropped list = %+v", dropped.Items)
	}
	history := decode[[]view](t, w.serve(t, w.person, "GET", "/memories/"+edited.ID.String()+"/history", nil))
	if len(history) != 2 || history[0].ID != edited.ID {
		t.Errorf("history = %+v", history)
	}
	want(t, w.serve(t, w.person, "POST", "/memories/"+m.ID.String()+"/restore", nil), http.StatusOK, "billing")
	want(t, w.serve(t, w.person, "POST", "/memories/"+m.ID.String()+"/restore", nil), http.StatusConflict, "already active")
}

func TestAFullAlwaysBlockIsAConflict(t *testing.T) {
	w := newWorld(t)
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO team_settings (team_id, memory_always_bytes) VALUES ($1, 512)`, w.team); err != nil {
		t.Fatal(err)
	}
	w.add(t, map[string]any{"scope": "team", "text": strings.Repeat("a", 400), "always": true})
	want(t, w.serve(t, w.person, "POST", "/memories", map[string]any{"scope": "team", "text": strings.Repeat("b", 200), "always": true}),
		http.StatusConflict, "always block")
}
