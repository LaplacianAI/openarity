package store

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// beforeApps is the newest migration before MCP Apps:
// 20261231090300_one_writer_per_transcript.sql.
const beforeApps = 20261231090300

// appsTeam is a team whose agent is granted one server offering a tool for
// each visibility: none said, both, the model's alone, an app's alone.
func appsTeam(t *testing.T, s *Store, name string) (db.Team, db.Agent, db.McpServer, map[string]uuid.UUID) {
	t.Helper()

	team := mustCreate(t, s, name)
	agent := mustCreateAgent(t, s, team.ID, "charts")
	url := "https://charts.example/mcp"
	server := mustCreateServer(t, s, db.CreateMCPServerParams{TeamID: team.ID, Name: "charts", Url: &url, Env: []byte(`{}`)})
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id) VALUES ($1, $2, $3)`, agent.ID, server.ID, team.ID); err != nil {
		t.Fatal(err)
	}
	ids := map[string]uuid.UUID{}
	for name, visibility := range map[string][]string{
		"plain": nil, "both": {"model", "app"}, "model": {"model"}, "app_only": {"app"},
	} {
		if err := s.UpsertMCPTool(t.Context(), db.UpsertMCPToolParams{
			McpServerID: server.ID, TeamID: team.ID, Name: name, InputSchema: []byte(`{"type":"object"}`), UiVisibility: visibility,
		}); err != nil {
			t.Fatalf("UpsertMCPTool %s: %v", name, err)
		}
		ids[name] = scalar[uuid.UUID](t, s, `SELECT id FROM mcp_tools WHERE mcp_server_id = $1 AND name = $2`, server.ID, name)
	}
	return team, agent, server, ids
}

// A tool only an app may call is offered to no run: not in its tools, not
// in the graph's reach for it or for the hub, not to a replay's candidate.
func TestAToolOnlyAnAppCallsIsNeverOfferedToARun(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team, agent, server, ids := appsTeam(t, s, "apps-offered")
	want := []string{"both", "model", "plain"}

	rows, err := s.ListGrantedMCPTools(t.Context(), agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range rows {
		names = append(names, r.Name)
	}
	if !slices.Equal(names, want) {
		t.Errorf("a run is given %v, want %v", names, want)
	}
	candidates, err := s.ListCandidateMCPTools(t.Context(), []uuid.UUID{server.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != len(want) {
		t.Errorf("a replay's candidate is given %d tools, want %d", len(candidates), len(want))
	}
	granted, err := s.ListGrantedToolIDs(t.Context(), agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	reach, err := s.ListTeamReach(t.Context(), db.ListTeamReachParams{TeamID: team.ID})
	if err != nil {
		t.Fatal(err)
	}
	for what, got := range map[string][]uuid.UUID{"the agent's reach": granted, "the hub's reach": reach.ToolIds} {
		if slices.Contains(got, ids["app_only"]) || len(got) != len(want) {
			t.Errorf("%s holds %d tools, the app's among them: %v", what, len(got), slices.Contains(got, ids["app_only"]))
		}
	}
}

// A tool's page and visibility are kept as discovery found them, and a
// change to either alone rewrites the tool, as one to its words does.
func TestAToolsPageIsKeptAndAChangeToItRewritesTheTool(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	_, _, server, _ := appsTeam(t, s, "apps-upsert")
	page := "ui://charts/view"
	upsert := func(visibility []string) {
		t.Helper()
		if err := s.UpsertMCPTool(t.Context(), db.UpsertMCPToolParams{
			McpServerID: server.ID, TeamID: server.TeamID, Name: "view", InputSchema: []byte(`{"type":"object"}`),
			UiResource: &page, UiVisibility: visibility,
		}); err != nil {
			t.Fatal(err)
		}
	}
	read := func() db.McpTool {
		t.Helper()
		tool, err := s.GetMCPToolByName(t.Context(), db.GetMCPToolByNameParams{McpServerID: server.ID, Name: "view"})
		if err != nil {
			t.Fatal(err)
		}
		return tool
	}

	upsert([]string{"app"})
	first := read()
	if first.UiResource == nil || *first.UiResource != page || !slices.Equal(first.UiVisibility, []string{"app"}) {
		t.Fatalf("kept %v %v", first.UiResource, first.UiVisibility)
	}
	upsert([]string{"app"})
	if again := read(); !again.UpdatedAt.Equal(first.UpdatedAt) {
		t.Error("the same tool again was rewritten")
	}
	upsert([]string{"model", "app"})
	if changed := read(); changed.UpdatedAt.Equal(first.UpdatedAt) || !slices.Equal(changed.UiVisibility, []string{"model", "app"}) {
		t.Errorf("a new visibility was not kept: %v", changed.UiVisibility)
	}
}

// What the schema holds a tool's page and visibility to.
func TestAToolsPageAndVisibilityAreChecked(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	_, _, server, _ := appsTeam(t, s, "apps-checked")
	for name, c := range map[string]struct {
		resource   *string
		visibility []string
	}{
		"a page not ui://":  {resource: new("https://charts.example/view")},
		"a page too long":   {resource: new("ui://" + strings.Repeat("a", 2048))},
		"someone unknown":   {visibility: []string{"model", "user"}},
		"an empty somebody": {visibility: []string{""}},
	} {
		err := s.UpsertMCPTool(t.Context(), db.UpsertMCPToolParams{
			McpServerID: server.ID, TeamID: server.TeamID, Name: "bad", InputSchema: []byte(`{"type":"object"}`),
			UiResource: c.resource, UiVisibility: c.visibility,
		})
		if err == nil {
			t.Errorf("%s was kept", name)
		}
	}
}

// A page is kept once by its hash, whatever reads it after; and only a page
// as the extension describes it is kept at all.
func TestAPageIsKeptOnceByItsHash(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "apps-pages")
	hash := strings.Repeat("ab", 32)
	keep := func(sha, html string, csp []byte) error {
		return s.KeepAppPage(t.Context(), db.KeepAppPageParams{TeamID: team.ID, Sha256: sha, Html: html, Csp: csp})
	}
	if err := keep(hash, "<p>first</p>", []byte(`{"connectDomains":[]}`)); err != nil {
		t.Fatal(err)
	}
	if err := keep(hash, "<p>first</p>", nil); err != nil {
		t.Fatalf("the same page again: %v", err)
	}
	page, err := s.GetAppPage(t.Context(), db.GetAppPageParams{TeamID: team.ID, Sha256: hash})
	if err != nil || page.Html != "<p>first</p>" || string(page.Csp) != `{"connectDomains": []}` {
		t.Errorf("read %+v, %v; want the first as kept", page, err)
	}
	if _, err := s.GetAppPage(t.Context(), db.GetAppPageParams{TeamID: mustCreate(t, s, "apps-other").ID, Sha256: hash}); err == nil {
		t.Error("another team read the page")
	}
	for name, c := range map[string]struct {
		sha, html string
		csp       []byte
	}{
		"a hash not hex":         {strings.Repeat("Z", 64), "<p></p>", nil},
		"a hash too short":       {"abc", "<p></p>", nil},
		"a page over 2 MB":       {strings.Repeat("cd", 32), strings.Repeat("a", 2<<20+1), nil},
		"a policy not an object": {strings.Repeat("ef", 32), "<p></p>", []byte(`["*"]`)},
	} {
		if err := keep(c.sha, c.html, c.csp); err == nil {
			t.Errorf("%s was kept", name)
		}
	}
}

// A yes goes with its conversation and its server.
func TestAnAppsYesGoesWithWhatItNames(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	for _, gone := range []string{"conversation", "server"} {
		t.Run(gone, func(t *testing.T) {
			c := newConversation(t, s, "apps-yes-"+gone)
			url := "https://charts.example/mcp"
			server := mustCreateServer(t, s, db.CreateMCPServerParams{TeamID: c.team, Name: "charts", Url: &url, Env: []byte(`{}`)})
			if err := s.GrantApp(t.Context(), db.GrantAppParams{SessionID: c.session.ID, McpServerID: server.ID, Tool: "chart"}); err != nil {
				t.Fatal(err)
			}
			ok, err := s.HasAppGrant(t.Context(), db.HasAppGrantParams{SessionID: c.session.ID, McpServerID: server.ID, Tool: "chart"})
			if err != nil || !ok {
				t.Fatalf("the yes was not kept: %v", err)
			}
			sql, id := `DELETE FROM sessions WHERE id = $1`, c.session.ID
			if gone == "server" {
				sql, id = `DELETE FROM mcp_servers WHERE id = $1`, server.ID
			}
			if _, err := s.pool.Exec(t.Context(), sql, id); err != nil {
				t.Fatal(err)
			}
			if n := scalar[int64](t, s, `SELECT count(*) FROM app_grants WHERE mcp_server_id = $1`, server.ID); n != 0 {
				t.Errorf("the %s went and its yes stayed", gone)
			}
		})
	}
}

// Rolling back takes the apps shown and the calls made through them, and
// the run's other events stay; migrating again works.
func TestMCPAppsRollBack(t *testing.T) {
	s := migrationStore(t)
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	c := newConversation(t, s, "apps-down")
	r := c.working(t, s, "m-1")
	for i, kind := range []string{"app", "app_called", "text"} {
		if _, err := s.pool.Exec(t.Context(), `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, $2, $3, '{}')`,
			r.ID, 900+i, kind); err != nil {
			t.Fatalf("a %s event: %v", kind, err)
		}
	}

	downTo(t, s, beforeApps)
	if n := count(t, s, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind IN ('app', 'app_called')`, r.ID); n != 0 {
		t.Errorf("rolled back, %d app events are still there", n)
	}
	if n := count(t, s, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'text'`, r.ID); n != 1 {
		t.Error("rolling back took the run's other events")
	}
	if n := count(t, s, `SELECT count(*) FROM information_schema.tables WHERE table_name IN ('app_pages', 'app_grants')`); n != 0 {
		t.Errorf("rolled back, %d app tables are still there", n)
	}
	if n := count(t, s, `SELECT count(*) FROM information_schema.columns
		WHERE (table_name = 'mcp_servers' AND column_name = 'apps')
		   OR (table_name = 'mcp_tools' AND column_name LIKE 'ui_%')`); n != 0 {
		t.Errorf("rolled back, %d app columns are still there", n)
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, 950, 'app', '{}')`, r.ID); err == nil {
		t.Error("rolled back, an app event is still allowed")
	}
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate after rolling back: %v", err)
	}
}
