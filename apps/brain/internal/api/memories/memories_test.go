package memories

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory/requests"
	"github.com/LaplacianAI/openarity/apps/brain/internal/proposals"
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
	{"GET", "/teams/{id}/me/memories/waiting"},
	{"POST", "/teams/{id}/me/memories/waiting/{requestID}/keep"},
	{"POST", "/teams/{id}/me/memories/waiting/{requestID}/decline"},
	{"GET", "/teams/{id}/me/memories/learning"},
	{"PUT", "/teams/{id}/me/memories/learning"},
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
	New(logger, w.store, az, memory.New(w.store), requests.NewAnswers(w.store), proposals.NewDecider(w.store, nil, nil)).Register(mux, api.NewGuard(rs, az, liveTeams{}, logger))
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

func TestListingAnOwnerTheTeamDoesNotHaveIsRefused(t *testing.T) {
	w := newWorld(t)
	var elsewhere, theirs uuid.UUID
	w.scan(t, &elsewhere, `INSERT INTO teams (name) VALUES ('dev') RETURNING id`)
	w.scan(t, &theirs, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'stranger', 'test/model', 1024, 'react', 5) RETURNING id`, elsewhere)
	w.holds[readConversations] = true

	for _, agent := range []uuid.UUID{theirs, uuid.New()} {
		want(t, w.serve(t, w.person, "GET", "/memories?agent="+agent.String(), nil), http.StatusNotFound, "agent not found")
	}
	want(t, w.serve(t, w.person, "GET", "/memories?session="+uuid.NewString(), nil), http.StatusNotFound, "conversation not found")
	want(t, w.serve(t, w.person, "GET", "/memories?agent="+w.agent.String(), nil), http.StatusOK, "")
	want(t, w.serve(t, w.person, "GET", "/memories?session="+w.group.String(), nil), http.StatusOK, "")
}

func TestListingAConversationThatIsNotTheTeamsGroupIsRefused(t *testing.T) {
	w := newWorld(t)
	var direct, elsewhere, ch, theirs uuid.UUID
	w.scan(t, &direct, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind)
		SELECT team_id, channel_id, 'D1', 'direct' FROM sessions WHERE id = $1 RETURNING id`, w.group)
	w.scan(t, &elsewhere, `INSERT INTO teams (name) VALUES ('dev') RETURNING id`)
	w.scan(t, &ch, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Other') RETURNING id`, elsewhere)
	w.scan(t, &theirs, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, 'C2', 'group') RETURNING id`, elsewhere, ch)

	// Without leave to read conversations, neither is told apart.
	for _, session := range []uuid.UUID{direct, theirs} {
		want(t, w.serve(t, w.person, "GET", "/memories?session="+session.String(), nil), http.StatusForbidden, "")
	}
	w.holds[readConversations] = true
	want(t, w.serve(t, w.person, "GET", "/memories?session="+direct.String(), nil), http.StatusBadRequest, "not a direct one")
	want(t, w.serve(t, w.person, "GET", "/memories?session="+theirs.String(), nil), http.StatusNotFound, "conversation not found")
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

// joins puts someone in a chat of a channel, and answers who they are there.
func (w *world) joins(t *testing.T, channel uuid.UUID, chat, ref, name string) uuid.UUID {
	t.Helper()
	var there, id uuid.UUID
	w.scan(t, &there, `INSERT INTO chats (team_id, channel_id, provider_ref) VALUES ($1, $2, $3)
		ON CONFLICT (channel_id, provider_ref) DO UPDATE SET wanted = false RETURNING id`, w.team, channel, chat)
	w.scan(t, &id, `INSERT INTO chat_people (chat_id, sender_ref, name) VALUES ($1, $2, $3) RETURNING id`, there, ref, name)
	return id
}

// What is known of someone is listed with who they are, where, and who said
// it: everyone's, or one account's in each of its chats. It is written and
// undone as any memory is, and takes reading every conversation.
func TestWhatIsKnownOfPeopleIsListedAndUndone(t *testing.T) {
	w := newWorld(t)
	w.holds["session:read_all"] = true
	var channel, run uuid.UUID
	w.scan(t, &channel, `SELECT id FROM channels WHERE team_id = $1 AND provider = 'slack'`, w.team)
	raj, there, tom := w.joins(t, channel, "C1", "U1", "Raj"), w.joins(t, channel, "C2", "U1", "Raj"), w.joins(t, channel, "C1", "U2", "Tom")
	if _, err := w.raw.Exec(t.Context(), `UPDATE users SET name = 'Priya' WHERE id = $1`, w.person); err != nil {
		t.Fatal(err)
	}
	// Raj is let in on WhatsApp too, where the group's name is not read yet.
	var phone uuid.UUID
	w.scan(t, &phone, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'whatsapp', 'Phone') RETURNING id`, w.team)
	family := w.joins(t, phone, "9198-1@g.us", "9198@s.whatsapp.net", "Raju")
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, 'U1', $3), ($2, '9198@s.whatsapp.net', $3)`,
		channel, phone, w.other); err != nil {
		t.Fatal(err)
	}
	if _, err := w.raw.Exec(t.Context(), `UPDATE chats SET name = '#finance' WHERE provider_ref = 'C1'`); err != nil {
		t.Fatal(err)
	}
	w.scan(t, &run, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, input)
		SELECT i, $1, $2, i, $3, 'scout', 'x' FROM gen_random_uuid() i RETURNING id`, w.team, w.group, w.agent)
	var learned uuid.UUID
	w.scan(t, &learned, `INSERT INTO memories (team_id, scope, person_id, text, source, from_run_id, created_by, created_at)
		VALUES ($1, 'about', $2, 'approves payouts', 'run', $3, $4, now() - interval '1 hour') RETURNING id`, w.team, raj, run, w.person)
	written := w.add(t, map[string]any{"scope": "about", "person_id": there, "text": "back on 4 January"})
	w.add(t, map[string]any{"scope": "about", "person_id": tom, "text": "keeps the books"})
	if written.PersonID == nil || *written.PersonID != there || written.Scope != "about" || written.About != nil {
		t.Errorf("added %+v", written)
	}

	texts := func(query string) (out []string) {
		t.Helper()
		rec := w.serve(t, w.person, "GET", "/memories"+query, nil)
		want(t, rec, http.StatusOK, "")
		for _, m := range decode[api.Page[view]](t, rec).Items {
			out = append(out, m.Text)
		}
		return out
	}
	for query, of := range map[string]string{
		"?scope=about":                         "[keeps the books back on 4 January approves payouts]",
		"?about=" + raj.String():               "[back on 4 January approves payouts]",
		"?scope=about&about=" + there.String(): "[back on 4 January approves payouts]",
		"?about=" + tom.String():               "[keeps the books]",
		"?about=" + uuid.NewString():           "[]",
		"?scope=about&q=PAYOUTS":               "[approves payouts]",
		"?scope=about&status=dropped":          "[]",
		"":                                     "[]",
	} {
		if got := fmt.Sprint(texts(query)); got != of {
			t.Errorf("%q lists %s, want %s", query, got, of)
		}
	}

	page := decode[api.Page[view]](t, w.serve(t, w.person, "GET", "/memories?scope=about&limit=2", nil))
	if len(page.Items) != 2 || page.NextCursor == nil {
		t.Fatalf("a page of 2 = %+v", page)
	}
	next := decode[api.Page[view]](t, w.serve(t, w.person, "GET", "/memories?scope=about&limit=2&cursor="+*page.NextCursor, nil))
	if len(next.Items) != 1 || next.Items[0].ID != learned {
		t.Fatalf("the next page = %+v, want the oldest", next)
	}
	a := next.Items[0].About
	if a == nil || a.Person != "Raj" || a.Bot || a.Chat == nil || *a.Chat != "#finance" || a.Channel != "Acme" || a.Provider != "slack" || a.ChannelID != channel ||
		a.SaidBy != "Priya" || a.LearnedBy == nil || *a.LearnedBy != "scout" || a.LearnedIn == nil || *a.LearnedIn != w.group {
		t.Errorf("about = %+v", a)
	}

	w.add(t, map[string]any{"scope": "about", "person_id": family, "text": "cooks on Sundays"})
	if got := fmt.Sprint(texts("?about=" + raj.String())); got != "[cooks on Sundays back on 4 January approves payouts]" {
		t.Errorf("Raj's lines are %s, want those of his other account too", got)
	}
	rec := w.serve(t, w.person, "GET", "/memories?about="+family.String()+"&q=cooks", nil)
	if m := decode[api.Page[view]](t, rec); len(m.Items) != 1 || m.Items[0].About.Chat != nil || strings.Contains(rec.Body.String(), "@") {
		t.Errorf("a chat with no name read is %s, want none, and no number", rec.Body)
	}

	edited := decode[view](t, w.serve(t, w.person, "PATCH", "/memories/"+learned.String(), map[string]any{"text": "approves nothing"}))
	want(t, w.serve(t, w.person, "DELETE", "/memories/"+edited.ID.String(), nil), http.StatusNoContent, "")
	want(t, w.serve(t, w.person, "POST", "/memories/"+edited.ID.String()+"/restore", nil), http.StatusOK, "approves nothing")
}

// Anyone may see and delete what is known of themselves, on every account
// let in as them, with no right but being in the team: their lines alone, and
// gone for good, with what each replaced.
func TestWhatIsKnownOfYouIsYoursToSeeAndDelete(t *testing.T) {
	w := newWorld(t)
	var channel, theirs, wrote uuid.UUID
	w.scan(t, &channel, `SELECT id FROM channels WHERE team_id = $1 AND provider = 'slack'`, w.team)
	me, tom := w.joins(t, channel, "C1", "U1", "Raj"), w.joins(t, channel, "C1", "U2", "Tom")
	w.scan(t, &wrote, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, 'U1', $2), ($1, 'U2', $3) RETURNING user_id`, channel, w.other, w.person)
	var run uuid.UUID
	w.scan(t, &run, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, input)
		SELECT i, $1, $2, i, $3, 'scout', 'x' FROM gen_random_uuid() i RETURNING id`, w.team, w.group, w.agent)
	line := func(person uuid.UUID, text, status string, replaces *uuid.UUID) (id uuid.UUID) {
		w.scan(t, &id, `INSERT INTO memories (team_id, scope, person_id, text, source, status, replaces, created_by, from_run_id, created_at)
			VALUES ($1, 'about', $2, $3, 'run', $4, $5, $6, $7, now() - make_interval(secs => 100 - length($3))) RETURNING id`, w.team, person, text, status, replaces, w.person, run)
		return id
	}
	old := line(me, "approved payouts", memory.Replaced, nil)
	now := line(me, "approves payouts, all", memory.Active, &old)
	kept := line(me, "from Lisbon", memory.Active, nil)
	dropped := line(me, "x", memory.Dropped, nil)
	theirs = line(tom, "keeps the books", memory.Active, nil)

	mine := func(query string) string {
		t.Helper()
		rec := w.serve(t, w.other, "GET", "/me/memories"+query, nil)
		want(t, rec, http.StatusOK, "")
		var out []string
		for _, m := range decode[api.Page[view]](t, rec).Items {
			if out = append(out, m.Text); m.Scope == "about" && (m.About == nil || m.About.LearnedBy == nil || m.About.LearnedIn != nil) {
				t.Errorf("%q says %+v, want where it is known, and no conversation to open", m.Text, m.About)
			}
		}
		return strings.Join(out, " | ")
	}
	const both = "approves payouts, all | from Lisbon"
	for query, of := range map[string]string{
		"?scope=about": both, "?scope=about&q=LISBON": "from Lisbon", "?scope=about&status=dropped": both, "": "", "?scope=user": "",
	} {
		if got := mine(query); got != of {
			t.Errorf("%q lists %q, want %q", query, got, of)
		}
	}
	want(t, w.serve(t, w.other, "GET", "/me/memories?scope=team", nil), http.StatusBadRequest, "scope is")
	if got := decode[api.Page[view]](t, w.serve(t, w.person, "GET", "/me/memories?scope=about", nil)); len(got.Items) != 1 || got.Items[0].ID != theirs {
		t.Errorf("Tom sees %+v, want the line known of them alone", got.Items)
	}

	for _, id := range []uuid.UUID{theirs, dropped, old, uuid.New()} {
		want(t, w.serve(t, w.other, "DELETE", "/me/memories/"+id.String(), nil), http.StatusNotFound, "memory not found")
	}
	want(t, w.serve(t, w.other, "PATCH", "/me/memories/"+now.String(), map[string]any{"text": "approves everything"}), http.StatusNotFound, "memory not found")
	want(t, w.serve(t, w.other, "DELETE", "/me/memories/"+now.String(), nil), http.StatusNoContent, "")
	var left int
	if err := w.raw.QueryRow(t.Context(), `SELECT count(*) FROM memories WHERE id = ANY($1)`, []uuid.UUID{old, now, kept, dropped, theirs}).Scan(&left); err != nil || left != 3 {
		t.Errorf("%d lines are left, %v; want the one deleted gone with the one it replaced", left, err)
	}
	if got := mine("?scope=about"); got != "from Lisbon" {
		t.Errorf("after deleting one they see %q", got)
	}
}

// Deleting what is known of you leaves no version of it to be restored: none
// from before it, none beside it, and none of the asks that became one. Other
// lines, and what else was asked, stay.
func TestDeletingWhatIsKnownOfYouLeavesNoVersionOfIt(t *testing.T) {
	w := newWorld(t)
	w.holds["session:read_all"] = true
	var channel uuid.UUID
	w.scan(t, &channel, `SELECT id FROM channels WHERE team_id = $1 AND provider = 'slack'`, w.team)
	me := w.joins(t, channel, "C1", "U1", "Raj")
	w.scan(t, &channel, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, 'U1', $2) RETURNING channel_id`, channel, w.other)
	add := func(text string) uuid.UUID {
		return w.add(t, map[string]any{"scope": "about", "person_id": me, "text": text}).ID
	}
	edit := func(id uuid.UUID, text string) uuid.UUID {
		t.Helper()
		return decode[view](t, w.serve(t, w.person, "PATCH", "/memories/"+id.String(), map[string]any{"text": text})).ID
	}
	restore := func(id uuid.UUID) {
		t.Helper()
		want(t, w.serve(t, w.person, "POST", "/memories/"+id.String()+"/restore", nil), http.StatusOK, "")
	}
	left := func() (out string) {
		t.Helper()
		w.scan(t, &out, `SELECT coalesce((SELECT string_agg(text, ', ' ORDER BY text) FROM memories WHERE scope = 'about'), '') || ' | ' ||
			coalesce((SELECT string_agg(text, ', ' ORDER BY text) FROM memory_requests), '')`)
		return out
	}

	first := add("approves payouts")
	second := edit(first, "approves payouts over 5,000")
	restore(first)
	third := edit(first, "approves nothing")
	add("from Lisbon")
	var run uuid.UUID
	w.scan(t, &run, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, input)
		SELECT i, $1, $2, i, $3, 'scout', 'x' FROM gen_random_uuid() i RETURNING id`, w.team, w.group, w.agent)
	asked := func(text, status string, memoryID, duplicate *uuid.UUID) {
		var id uuid.UUID
		w.scan(t, &id, `INSERT INTO memory_requests (team_id, run_id, session_id, agent_id, person_id, scope, text, always, correction, outsider, status, finished_at, memory_id, duplicate_of)
			VALUES ($1, $2, $3, $4, $5, 'about', $6, false, false, false, $7, CASE WHEN $7 <> 'queued' THEN now() END, $8, $9) RETURNING id`, w.team, run, w.group, w.agent, me, text, status, memoryID, duplicate)
	}
	asked("asked: payouts", "kept", &second, nil)
	asked("asked: payouts again", "duplicate", nil, &first)
	asked("asked: something else", "queued", nil, nil)

	want(t, w.serve(t, w.other, "DELETE", "/me/memories/"+third.String(), nil), http.StatusNoContent, "")
	if got := left(); got != "from Lisbon | asked: something else" {
		t.Errorf("left: %s", got)
	}

	// One restored, with the newer version still behind it.
	first = add("keeps the books")
	edit(first, "keeps no books")
	restore(first)
	want(t, w.serve(t, w.other, "DELETE", "/me/memories/"+first.String(), nil), http.StatusNoContent, "")
	if got := left(); got != "from Lisbon | asked: something else" {
		t.Errorf("after deleting one restored, left: %s", got)
	}
}

func TestWhatIsKnownOfPeopleIsRefused(t *testing.T) {
	w := newWorld(t)
	var channel uuid.UUID
	w.scan(t, &channel, `SELECT id FROM channels WHERE team_id = $1 AND provider = 'slack'`, w.team)
	raj := w.joins(t, channel, "C1", "U1", "Raj")
	var id uuid.UUID
	w.scan(t, &id, `INSERT INTO memories (team_id, scope, person_id, text, source) VALUES ($1, 'about', $2, 'approves payouts', 'run') RETURNING id`, w.team, raj)

	// Not for one who may not read every conversation, by any route.
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/memories?scope=about", nil},
		{"GET", "/memories?about=" + raj.String(), nil},
		{"GET", "/memories/" + id.String(), nil},
		{"GET", "/memories/" + id.String() + "/history", nil},
		{"POST", "/memories", map[string]any{"scope": "about", "person_id": raj, "text": "x"}},
		{"PATCH", "/memories/" + id.String(), map[string]any{"text": "x"}},
		{"DELETE", "/memories/" + id.String(), nil},
	} {
		rec := w.serve(t, w.person, c.method, c.path, c.body)
		if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "payouts") {
			t.Errorf("%s %s = %d %q, want forbidden", c.method, c.path, rec.Code, rec.Body.String())
		}
	}

	w.holds["session:read_all"] = true
	for query, says := range map[string]string{
		"?about=raj": "about must be a uuid", "?about=" + raj.String() + "&scope=team": "takes no agent",
		"?scope=about&agent=" + w.agent.String(): "takes no agent", "?scope=about&session=" + w.group.String(): "takes no agent",
	} {
		want(t, w.serve(t, w.person, "GET", "/memories"+query, nil), http.StatusBadRequest, says)
	}
	for says, body := range map[string]map[string]any{
		"names person_id":      {"scope": "about", "text": "x"},
		"no other memory does": {"scope": "team", "person_id": raj, "text": "x"},
		"no agent_id or":       {"scope": "about", "person_id": raj, "agent_id": w.agent, "text": "x"},
		"never always":         {"scope": "about", "person_id": raj, "always": true, "text": "x"},
	} {
		want(t, w.serve(t, w.person, "POST", "/memories", body), http.StatusBadRequest, says)
	}
	want(t, w.serve(t, w.person, "POST", "/memories", map[string]any{"scope": "about", "person_id": uuid.New(), "text": "x"}), http.StatusNotFound, "no one in the team's chats")
}

// What someone says of themselves stays theirs when their account is let go,
// and is not another's for being let in as them later.
func TestWhatSomeoneSaysOfThemselvesStaysTheirs(t *testing.T) {
	w := newWorld(t)
	w.holds["session:read_all"] = true
	var channel uuid.UUID
	w.scan(t, &channel, `SELECT id FROM channels WHERE team_id = $1 AND provider = 'slack'`, w.team)
	raj := w.joins(t, channel, "C1", "U1", "Raj")
	letIn := func(user uuid.UUID) {
		t.Helper()
		if _, err := w.raw.Exec(t.Context(), `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, 'U1', $2)
			ON CONFLICT (channel_id, sender_ref) DO UPDATE SET user_id = excluded.user_id`, channel, user); err != nil {
			t.Fatal(err)
		}
	}
	letIn(w.other)
	for user, text := range map[uuid.UUID]string{w.other: "works mornings", w.person: "approves payouts"} {
		want(t, w.serve(t, user, "POST", "/memories", map[string]any{"scope": "about", "person_id": raj, "text": text}), http.StatusCreated, "")
	}
	own := func() map[string]bool {
		t.Helper()
		rows, err := w.store.KnownOfPeople(t.Context(), []uuid.UUID{raj})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, r := range rows {
			out[r.Text] = r.Own
		}
		return out
	}
	for name, then := range map[string]func(){
		"at first":          func() {},
		"let in as another": func() { letIn(w.person) },
		"no longer let in": func() {
			w.scan(t, new(string), `DELETE FROM channel_senders WHERE sender_ref = 'U1' RETURNING sender_ref`)
		},
	} {
		if name != "no longer let in" {
			letIn(w.other)
		}
		if then(); len(own()) != 2 || !own()["works mornings"] || own()["approves payouts"] {
			t.Errorf("%s, their own = %v, want only what they said themselves", name, own())
		}
	}
}
