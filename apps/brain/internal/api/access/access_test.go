package access

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/access"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

func TestMain(m *testing.M) { os.Exit(storetest.Main(m)) }

// world is a team with a person of each role, and two servers: mail, with
// tools read and delete, and calendar, with list.
type world struct {
	store          *store.Store
	raw            *pgx.Conn
	team           uuid.UUID
	mail, calendar uuid.UUID
	people         map[string]uuid.UUID
}

func newWorld(t *testing.T) *world {
	t.Helper()
	dsn := storetest.Migrated(t, func(ctx context.Context, dsn string) error {
		s, err := store.New(ctx, dsn)
		if err != nil {
			return err
		}
		defer s.Close()
		if _, err = s.Migrate(ctx); err != nil {
			return err
		}
		return s.LoadRBAC(ctx)
	})
	s, err := store.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	raw, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close(context.WithoutCancel(t.Context())) })
	w := &world{store: s, raw: raw, people: map[string]uuid.UUID{}}
	w.scan(t, &w.team, `INSERT INTO teams (name) VALUES ('northwind') RETURNING id`)
	for _, role := range []string{"admin", "approver", "member", "guest"} {
		w.people[role] = w.person(t, role)
	}
	w.mail, w.calendar = w.server(t, "mail", "read", "delete"), w.server(t, "calendar", "list")
	return w
}

func (w *world) scan(t *testing.T, into any, sql string, args ...any) {
	t.Helper()
	if err := w.raw.QueryRow(t.Context(), sql, args...).Scan(into); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (w *world) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := w.raw.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (w *world) person(t *testing.T, role string) (id uuid.UUID) {
	t.Helper()
	w.scan(t, &id, `INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, uuid.NewString())
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)`, w.team, id, role)
	return id
}

func (w *world) server(t *testing.T, name string, tools ...string) (id uuid.UUID) {
	t.Helper()
	w.scan(t, &id, `INSERT INTO mcp_servers (team_id, name, url) VALUES ($1, $2, 'https://x.example/mcp') RETURNING id`, w.team, name)
	for _, tool := range tools {
		w.exec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, $3)`, id, w.team, tool)
	}
	return id
}

// may is what a person may use now, as a run asks at each call.
func (w *world) may(t *testing.T, who *uuid.UUID, server uuid.UUID, tool string) bool {
	t.Helper()
	ok, err := w.store.MayUseServerTool(t.Context(), db.MayUseServerToolParams{Person: who, ServerID: server, Tool: tool})
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func (w *world) room(t *testing.T, who *uuid.UUID) bool {
	t.Helper()
	ok, err := w.store.MayUseSandbox(t.Context(), db.MayUseSandboxParams{Person: who, TeamID: w.team})
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// call makes a request as someone, past the guard the real routes have.
func (w *world) call(t *testing.T, role, method, path, body string) (*httptest.ResponseRecorder, view) {
	t.Helper()
	rs := authz.NewRoutes()
	settings := string(access.Settings)
	for p, perm := range map[string]*string{
		"GET /teams/{id}/access": nil, "PUT /teams/{id}/access/sandbox": &settings,
		"PUT /teams/{id}/access/servers/{serverID}": &settings, "PUT /teams/{id}/access/servers/{serverID}/tools/{tool}": &settings,
	} {
		m, at, _ := strings.Cut(p, " ")
		scope := "team"
		if perm == nil {
			scope = "member"
		}
		if err := rs.Add(m, at, scope, perm); err != nil {
			t.Fatal(err)
		}
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := http.NewServeMux()
	New(logger, w.store).Register(mux, api.NewGuard(rs, authz.New(w.store, nil), w.store, logger))
	req := httptest.NewRequestWithContext(t.Context(), method, "/teams/"+w.team.String()+"/access"+path, strings.NewReader(body))
	req = req.WithContext(auth.WithUser(req.Context(), &auth.User{ID: w.people[role], Teams: []auth.Membership{{TeamID: w.team, Role: role}}}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var v view
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
	}
	return rec, v
}

// Each level holds those after it, for a server, for a tool set apart from
// it and for the sandbox; and nobody is a guest.
func TestWhoMayUseWhat(t *testing.T) {
	w := newWorld(t)
	stranger := uuid.New()
	super := w.person(t, "guest")
	w.exec(t, `UPDATE users SET is_super_admin = true WHERE id = $1`, super)
	for _, c := range []struct {
		level access.Level
		who   []string
	}{
		{access.Everyone, []string{"admin", "approver", "member", "guest", "stranger", "nobody", "super"}},
		{access.Members, []string{"admin", "approver", "member", "super"}},
		{access.Admins, []string{"admin", "super"}},
	} {
		w.exec(t, `UPDATE mcp_servers SET used_by = $1 WHERE id = $2`, c.level, w.mail)
		w.exec(t, `INSERT INTO team_settings (team_id, sandbox_used_by) VALUES ($1, $2) ON CONFLICT (team_id) DO UPDATE SET sandbox_used_by = $2`, w.team, c.level)
		// calendar is a guest's to use but for one tool, at the level tried.
		w.exec(t, `UPDATE mcp_servers SET used_by = 'everyone' WHERE id = $1`, w.calendar)
		w.exec(t, `INSERT INTO mcp_tool_access VALUES ($1, 'list', $2) ON CONFLICT (mcp_server_id, tool) DO UPDATE SET used_by = $2`, w.calendar, c.level)
		people := map[string]*uuid.UUID{"stranger": &stranger, "nobody": nil, "super": &super}
		for role, id := range w.people {
			people[role] = &id
		}
		for name, who := range people {
			want := slices.Contains(c.who, name)
			if got := w.may(t, who, w.mail, "read"); got != want {
				t.Errorf("%s at %s: the server is theirs %t, want %t", name, c.level, got, want)
			}
			if got := w.may(t, who, w.calendar, "list"); got != want {
				t.Errorf("%s at %s: the tool is theirs %t, want %t", name, c.level, got, want)
			}
			if got := w.room(t, who); got != want {
				t.Errorf("%s at %s: the sandbox is theirs %t, want %t", name, c.level, got, want)
			}
			held, err := access.Of(t.Context(), w.store, w.team, who)
			if err != nil || held.May(c.level) != want {
				t.Errorf("%s at %s: held %t, %v; want %t", name, c.level, held.May(c.level), err, want)
			}
		}
	}
}

// A team that set nothing has its servers and sandbox for its members.
func TestUnsetIsMembers(t *testing.T) {
	w := newWorld(t)
	_, v := w.call(t, "guest", http.MethodGet, "", "")
	if v.Sandbox != access.Members || len(v.Servers) != 2 || v.Servers[1].UsedBy != access.Members || v.Servers[1].Tools != 2 || v.Servers[1].Exceptions == nil {
		t.Errorf("a team that set nothing: %+v", v)
	}
	guest, member := w.people["guest"], w.people["member"]
	if w.may(t, &guest, w.mail, "read") || w.room(t, &guest) || !w.may(t, &member, w.mail, "read") || !w.room(t, &member) {
		t.Error("its servers and sandbox are not its members' alone")
	}
}

// An admin sets each, a tool goes back with its server, and the answer says
// what now holds.
func TestAnAdminSetsWhoCanUseWhat(t *testing.T) {
	w := newWorld(t)
	guest := w.people["guest"]
	mail, tool := "/servers/"+w.mail.String(), "/servers/"+w.mail.String()+"/tools/read"

	if _, v := w.call(t, "admin", http.MethodPut, "/sandbox", `{"used_by":"everyone"}`); v.Sandbox != access.Everyone || !w.room(t, &guest) {
		t.Errorf("the sandbox was not opened: %+v", v)
	}
	if _, v := w.call(t, "admin", http.MethodPut, mail, `{"used_by":"admins"}`); v.Servers[1].UsedBy != access.Admins {
		t.Errorf("the server was not kept: %+v", v)
	}
	if _, v := w.call(t, "admin", http.MethodPut, tool, `{"used_by":"everyone"}`); len(v.Servers[1].Exceptions) != 1 || v.Servers[1].Exceptions[0] != (exception{"read", access.Everyone, true}) {
		t.Errorf("the tool was not set apart: %+v", v.Servers)
	}
	if !w.may(t, &guest, w.mail, "read") || w.may(t, &guest, w.mail, "delete") {
		t.Error("a guest has the one tool opened, and no other")
	}
	for range 2 { // the second finds it back already
		if rec, v := w.call(t, "admin", http.MethodPut, tool, `{"used_by":null}`); rec.Code != http.StatusOK || len(v.Servers[1].Exceptions) != 0 {
			t.Errorf("the tool is not back with its server: %d %+v", rec.Code, v)
		}
	}
	if w.may(t, &guest, w.mail, "read") {
		t.Error("a tool back with its server is still a guest's")
	}
}

// What is refused changes nothing.
func TestWhatIsRefused(t *testing.T) {
	w := newWorld(t)
	var elsewhere uuid.UUID
	w.scan(t, &elsewhere, `WITH t AS (INSERT INTO teams (name) VALUES ('other') RETURNING id)
		INSERT INTO mcp_servers (team_id, name, url) SELECT id, 'theirs', 'https://x.example/mcp' FROM t RETURNING id`)
	w.exec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) SELECT id, team_id, 'read' FROM mcp_servers WHERE id = $1`, elsewhere)
	mail := "/servers/" + w.mail.String()
	for name, c := range map[string]struct {
		role, path, body string
		want             int
	}{
		"by an approver":                     {"approver", "/sandbox", `{"used_by":"everyone"}`, http.StatusForbidden},
		"by a member":                        {"member", mail, `{"used_by":"everyone"}`, http.StatusForbidden},
		"a tool, by a member":                {"member", mail + "/tools/read", `{"used_by":"everyone"}`, http.StatusForbidden},
		"a level unknown":                    {"admin", mail, `{"used_by":"owners"}`, http.StatusBadRequest},
		"no level":                           {"admin", "/sandbox", `{}`, http.StatusBadRequest},
		"a server set to none":               {"admin", mail, `{"used_by":null}`, http.StatusBadRequest},
		"another team's server":              {"admin", "/servers/" + elsewhere.String(), `{"used_by":"everyone"}`, http.StatusNotFound},
		"its tool":                           {"admin", "/servers/" + elsewhere.String() + "/tools/read", `{"used_by":"everyone"}`, http.StatusNotFound},
		"a tool never heard of":              {"admin", mail + "/tools/raed", `{"used_by":"everyone"}`, http.StatusNotFound},
		"a tool given nothing":               {"admin", mail + "/tools/read", `{}`, http.StatusBadRequest},
		"a misspelt field":                   {"admin", mail + "/tools/read", `{"usedby":"admins"}`, http.StatusBadRequest},
		"a level not a word":                 {"admin", mail + "/tools/read", `{"used_by":3}`, http.StatusBadRequest},
		"putting back a tool never heard of": {"admin", mail + "/tools/raed", `{"used_by":null}`, http.StatusNotFound},
		"putting back another team's":        {"admin", "/servers/" + elsewhere.String() + "/tools/read", `{"used_by":null}`, http.StatusNotFound},
		"putting back a server's gone":       {"admin", "/servers/" + uuid.NewString() + "/tools/read", `{"used_by":null}`, http.StatusNotFound},
		"no server's id":                     {"admin", "/servers/mail", `{"used_by":"everyone"}`, http.StatusBadRequest},
	} {
		if rec, _ := w.call(t, c.role, http.MethodPut, c.path, c.body); rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body, c.want)
		}
	}
	// What may be null says so, and what may not does not.
	for path, null := range map[string]bool{mail: false, mail + "/tools/read": true} {
		if rec, _ := w.call(t, "admin", http.MethodPut, path, `{}`); strings.Contains(rec.Body.String(), "null") != null {
			t.Errorf("%s is told %q", path, rec.Body)
		}
	}
	var changed int
	w.scan(t, &changed, `SELECT (SELECT count(*) FROM mcp_servers WHERE used_by <> 'members') + (SELECT count(*) FROM mcp_tool_access)
		+ (SELECT count(*) FROM team_settings WHERE sandbox_used_by <> 'members')`)
	if changed != 0 {
		t.Errorf("%d things were changed by what was refused", changed)
	}
}

// A tool set apart from its server stays so when a discovery does not find
// it, and when one does again: it never comes back as open as its server.
func TestAToolDroppedKeepsItsLevel(t *testing.T) {
	w := newWorld(t)
	w.call(t, "admin", http.MethodPut, "/servers/"+w.mail.String(), `{"used_by":"everyone"}`)
	w.call(t, "admin", http.MethodPut, "/servers/"+w.mail.String()+"/tools/delete", `{"used_by":"admins"}`)
	w.exec(t, `DELETE FROM mcp_tools WHERE name = 'delete'`)
	_, v := w.call(t, "admin", http.MethodGet, "", "")
	if got := v.Servers[1].Exceptions; len(got) != 1 || got[0].Found {
		t.Errorf("dropped, it is %+v; want it kept, and not found", got)
	}
	if rec, _ := w.call(t, "admin", http.MethodPut, "/servers/"+w.mail.String()+"/tools/delete", `{"used_by":"members"}`); rec.Code != http.StatusOK {
		t.Errorf("one dropped cannot be set: %d", rec.Code)
	}
	w.exec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, 'delete')`, w.mail, w.team)
	if guest := w.people["guest"]; w.may(t, &guest, w.mail, "delete") || !w.may(t, &guest, w.mail, "read") {
		t.Error("back again, it is a guest's to use")
	}
}

// Someone else's is asked by their id, and one's own without.
func TestWhatSomeoneMayUse(t *testing.T) {
	w := newWorld(t)
	for role, want := range map[string][]access.Level{
		"guest": {access.Everyone}, "member": {access.Everyone, access.Members}, "admin": access.Levels,
	} {
		_, own := w.call(t, role, http.MethodGet, "", "")
		_, asked := w.call(t, "member", http.MethodGet, "?user_id="+w.people[role].String(), "")
		if !slices.Equal(own.May, want) || !slices.Equal(asked.May, want) {
			t.Errorf("%s may use %v, and %v when asked about; want %v", role, own.May, asked.May, want)
		}
	}
	if rec, _ := w.call(t, "member", http.MethodGet, "?user_id=tom", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("no id: %d", rec.Code)
	}
}

// Nobody is asked about who is not in the team, a super admin least of all:
// the answer would say that they are one. They may ask about themselves.
func TestOnlyTheTeamsOwnAreAskedAbout(t *testing.T) {
	w := newWorld(t)
	var super uuid.UUID
	w.scan(t, &super, `INSERT INTO users (issuer, subject, is_super_admin) VALUES ('dev', 'root', true) RETURNING id`)
	for _, who := range []uuid.UUID{super, uuid.New()} {
		if rec, _ := w.call(t, "member", http.MethodGet, "?user_id="+who.String(), ""); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "may") {
			t.Errorf("one not in the team: %d %s", rec.Code, rec.Body)
		}
	}
	w.people["admin"] = super
	if rec, v := w.call(t, "admin", http.MethodGet, "?user_id="+super.String(), ""); rec.Code != http.StatusOK || len(v.May) != 3 {
		t.Errorf("a super admin about themselves: %d %+v", rec.Code, v.May)
	}
}

// All of a server is someone's when it is and so is every tool set apart
// from it, one it dropped included, whose files may still be there.
func TestWhoMayUseAllOfAServer(t *testing.T) {
	w := newWorld(t)
	for name, c := range map[string]struct {
		server, tool, apart access.Level
		who                 []string
	}{
		"nothing set apart":       {access.Members, "", "", []string{"admin", "member"}},
		"a tool for admins":       {access.Members, "delete", access.Admins, []string{"admin"}},
		"one dropped, for admins": {access.Members, "gone", access.Admins, []string{"admin"}},
		"a tool for more people":  {access.Members, "read", access.Everyone, []string{"admin", "member"}},
		"an open one's for some":  {access.Everyone, "delete", access.Members, []string{"admin", "member"}},
		"opened of an admins'":    {access.Admins, "read", access.Everyone, []string{"admin"}},
		"everyone's":              {access.Everyone, "", "", []string{"admin", "member", "guest", "nobody"}},
	} {
		w.exec(t, `DELETE FROM mcp_tool_access`)
		w.exec(t, `UPDATE mcp_servers SET used_by = $1 WHERE id = $2`, c.server, w.mail)
		if c.tool != "" {
			w.exec(t, `INSERT INTO mcp_tool_access VALUES ($1, $2, $3)`, w.mail, c.tool, c.apart)
		}
		for _, who := range []string{"admin", "member", "guest", "nobody"} {
			var person *uuid.UUID
			if id, ok := w.people[who]; ok {
				person = &id
			}
			got, err := w.store.MayUseWholeServer(t.Context(), db.MayUseWholeServerParams{Person: person, ServerID: w.mail})
			if err != nil || got != slices.Contains(c.who, who) {
				t.Errorf("%s: %s may use all of it %t, %v", name, who, got, err)
			}
		}
	}
	if _, err := w.store.MayUseWholeServer(t.Context(), db.MayUseWholeServerParams{ServerID: uuid.New()}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a server gone: %v", err)
	}
}

// What the graph leaves out for someone is what they may not use, in their
// team alone.
func TestTheToolsKeptFromSomeone(t *testing.T) {
	w := newWorld(t)
	w.exec(t, `INSERT INTO mcp_tool_access VALUES ($1, 'read', 'everyone'), ($1, 'delete', 'admins')`, w.mail)
	w.exec(t, `WITH t AS (INSERT INTO teams (name) VALUES ('other') RETURNING id),
		s AS (INSERT INTO mcp_servers (team_id, name, url) SELECT id, 'theirs', 'https://x.example/mcp' FROM t RETURNING id, team_id)
		INSERT INTO mcp_tools (mcp_server_id, team_id, name) SELECT id, team_id, 'theirs' FROM s`)
	for role, want := range map[string][]string{"admin": {}, "member": {"delete"}, "guest": {"delete", "list"}, "nobody": {"delete", "list"}} {
		var person *uuid.UUID
		if id, ok := w.people[role]; ok {
			person = &id
		}
		ids, err := w.store.ListToolsKeptFrom(t.Context(), db.ListToolsKeptFromParams{TeamID: w.team, Person: person})
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		w.scan(t, &names, `SELECT coalesce(array_agg(name ORDER BY name), '{}') FROM mcp_tools WHERE id = ANY ($1)`, ids)
		if !slices.Equal(names, want) {
			t.Errorf("kept from %s: %v, want %v", role, names, want)
		}
	}
}

// A role of the team's own that holds team:settings alone may use what
// members may as well: a level holds those after it, whatever asks.
func TestWhoeverMayUseTheMoreMayUseTheLess(t *testing.T) {
	w := newWorld(t)
	w.exec(t, `INSERT INTO roles (name) VALUES ('keeper'), ('helper')`)
	w.exec(t, `INSERT INTO role_permissions (role, action) VALUES ('keeper', 'team:settings'), ('helper', 'tool:use')`)
	for role, want := range map[string][]access.Level{"keeper": access.Levels, "helper": {access.Everyone, access.Members}} {
		who := w.person(t, role)
		held, err := access.Of(t.Context(), w.store, w.team, &who)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range access.Levels {
			w.exec(t, `UPDATE mcp_servers SET used_by = $1 WHERE id = $2`, l, w.mail)
			if should := slices.Contains(want, l); w.may(t, &who, w.mail, "read") != should || held.May(l) != should {
				t.Errorf("a %s at %s: may not match %t", role, l, should)
			}
		}
	}
}

// A server that holds another's secret and is for more people is named
// beside it: an agent reaches the same account through it.
func TestASecretHeldByAWiderServerIsSaid(t *testing.T) {
	w := newWorld(t)
	notes, third := w.server(t, "notes"), w.server(t, "third")
	w.exec(t, `UPDATE mcp_servers SET auth_secret_ref = 'acct#a' WHERE id = ANY ($1)`, []uuid.UUID{w.mail, third})
	w.exec(t, `UPDATE mcp_servers SET env = '{"T":"acct#b","U":"acct#a"}', url = NULL, command = '{x}' WHERE id = $1`, notes)
	said := func() map[string]string {
		_, v := w.call(t, "admin", http.MethodGet, "", "")
		out := map[string]string{}
		for _, s := range v.Servers {
			if s.SecretAlsoOn == nil {
				t.Errorf("%s: no list, want an empty one", s.Name)
			}
			if len(s.SecretAlsoOn) > 0 {
				out[s.Name] = strings.Join(s.SecretAlsoOn, " ")
			}
		}
		return out
	}
	if got := said(); len(got) != 0 {
		t.Errorf("all at one level: %v", got)
	}
	w.exec(t, `UPDATE mcp_servers SET used_by = 'admins' WHERE id = $1`, w.mail)
	if got := said(); len(got) != 1 || got["mail"] != "notes third" {
		t.Errorf("one kept to admins: %v", got)
	}
	w.exec(t, `UPDATE mcp_servers SET used_by = 'admins' WHERE id = $1`, third)
	w.exec(t, `UPDATE mcp_servers SET used_by = 'members' WHERE id = $1`, w.mail)
	w.exec(t, `INSERT INTO mcp_tool_access VALUES ($1, 'delete', 'admins')`, w.mail)
	if got := said(); len(got) != 2 || got["mail"] != "notes" || got["third"] != "mail notes" {
		t.Errorf("one with a tool kept: %v", got)
	}
	// Notes is for admins too now, but for one tool, which opens the account.
	w.exec(t, `UPDATE mcp_servers SET used_by = 'admins' WHERE id = ANY ($1)`, []uuid.UUID{w.mail, notes})
	if got := said(); len(got) != 0 {
		t.Errorf("all kept: %v", got)
	}
	w.exec(t, `INSERT INTO mcp_tool_access VALUES ($1, 'read', 'everyone')`, notes)
	if got := said(); len(got) != 2 || got["mail"] != "notes" || got["third"] != "notes" {
		t.Errorf("one with a tool opened: %v", got)
	}
}

// The servers kept to admins are those at that level, or with one tool at
// it, each with every secret that reaches it.
func TestTheServersKeptToAdmins(t *testing.T) {
	w := newWorld(t)
	w.exec(t, `UPDATE mcp_servers SET used_by = 'admins', auth_secret_ref = 'mail#a' WHERE id = $1`, w.mail)
	w.exec(t, `INSERT INTO mcp_tool_access VALUES ($1, 'list', 'admins')`, w.calendar)
	w.exec(t, `UPDATE mcp_servers SET env = '{"T":"calendar#b"}', url = NULL, command = '{x}' WHERE id = $1`, w.calendar)
	open := w.server(t, "notes")
	w.exec(t, `UPDATE mcp_servers SET auth_secret_ref = 'notes#c' WHERE id = $1`, open)
	k, err := access.KeptOf(t.Context(), w.store, w.team)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		server uuid.UUID
		ref    string
		kept   bool
	}{
		"the server": {w.mail, "", true}, "one with a tool kept": {w.calendar, "", true}, "another": {open, "notes#c", false},
		"a new one": {uuid.Nil, "new#d", false}, "its token": {uuid.Nil, "mail#a", true}, "its token's other key": {open, "mail#z", true},
		"its environment": {uuid.Nil, "calendar#b", true},
	} {
		if why := k.Why(c.server, c.ref); (why != "") != c.kept {
			t.Errorf("%s: %q, want kept %t", name, why, c.kept)
		}
	}
}
