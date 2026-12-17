package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// beforeApps is the newest migration before MCP Apps:
// 20261231091400_validate_background_events.sql.
const beforeApps = validateBackgroundEvents

// appsTeam is a team whose agent is granted one server offering a tool for
// each visibility: none said, both, the model's alone, an app's alone, and
// nobody's (one discovery could not read).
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
		"plain": nil, "both": {"model", "app"}, "model": {"model"}, "app_only": {"app"}, "nobody": {},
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
		if slices.Contains(got, ids["app_only"]) || slices.Contains(got, ids["nobody"]) || len(got) != len(want) {
			t.Errorf("%s holds %d tools, want %d and neither the app's nor nobody's", what, len(got), len(want))
		}
	}
	// Nor proposed for one, by the improver or a proposal.
	servers, err := s.ListTeamServersWithTools(t.Context(), team.ID)
	if err != nil || len(servers) != 1 || !slices.Equal(servers[0].Tools, want) {
		t.Errorf("the improver is shown %+v, %v; want %v", servers, err, want)
	}
	names = nil
	toolNames, err := s.ListTeamToolNames(t.Context(), team.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range toolNames {
		names = append(names, r.Tool)
	}
	if !slices.Equal(names, want) {
		t.Errorf("a proposal is shown %v, want %v", names, want)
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
	keep := func(sha, html string) error {
		return s.KeepAppPage(t.Context(), db.KeepAppPageParams{TeamID: team.ID, Sha256: sha, Html: html})
	}
	if err := keep(hash, "<p>first</p>"); err != nil {
		t.Fatal(err)
	}
	if err := keep(hash, "<p>first</p>"); err != nil {
		t.Fatalf("the same page again: %v", err)
	}
	html, err := s.GetAppPage(t.Context(), db.GetAppPageParams{TeamID: team.ID, Sha256: hash})
	if err != nil || html != "<p>first</p>" {
		t.Errorf("read %q, %v; want the page as kept", html, err)
	}
	if _, err := s.GetAppPage(t.Context(), db.GetAppPageParams{TeamID: mustCreate(t, s, "apps-other").ID, Sha256: hash}); err == nil {
		t.Error("another team read the page")
	}
	for name, c := range map[string]struct{ sha, html string }{
		"a hash not hex":   {strings.Repeat("Z", 64), "<p></p>"},
		"a hash too short": {"abc", "<p></p>"},
		"a page over 2 MB": {strings.Repeat("cd", 32), strings.Repeat("a", 2<<20+1)},
	} {
		if err := keep(c.sha, c.html); err == nil {
			t.Errorf("%s was kept", name)
		}
	}
}

// A page no event has named for 30 days is deleted; one kept again, or
// read, in that time is not, and reading one named within the day writes
// nothing.
func TestAPageUnreadFor30DaysIsDeleted(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "apps-unread")
	page := func(n int) string { return strings.Repeat(fmt.Sprintf("%02x", n), 32) }
	age := func(sha string, ago time.Duration) {
		t.Helper()
		if _, err := s.pool.Exec(t.Context(), `UPDATE app_pages SET read_at = now() - $3::interval WHERE team_id = $1 AND sha256 = $2`,
			team.ID, sha, fmt.Sprintf("%d seconds", int(ago.Seconds()))); err != nil {
			t.Fatal(err)
		}
	}
	readAt := func(sha string) time.Time {
		t.Helper()
		var at time.Time
		if err := s.pool.QueryRow(t.Context(), `SELECT read_at FROM app_pages WHERE team_id = $1 AND sha256 = $2`, team.ID, sha).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	for n := 1; n <= 4; n++ {
		if err := s.KeepAppPage(t.Context(), db.KeepAppPageParams{TeamID: team.ID, Sha256: page(n), Html: "<p></p>"}); err != nil {
			t.Fatal(err)
		}
		age(page(n), 40*24*time.Hour)
	}
	age(page(4), time.Hour)
	// Kept again by a run, and read by a person: both start over.
	if err := s.KeepAppPage(t.Context(), db.KeepAppPageParams{TeamID: team.ID, Sha256: page(2), Html: "<p></p>"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TouchAppPage(t.Context(), db.TouchAppPageParams{TeamID: team.ID, Sha256: page(3)}); err != nil {
		t.Fatal(err)
	}
	// Named an hour ago: a read writes nothing.
	before := readAt(page(4))
	if _, err := s.TouchAppPage(t.Context(), db.TouchAppPageParams{TeamID: team.ID, Sha256: page(4)}); err != nil {
		t.Fatal(err)
	}
	if !readAt(page(4)).Equal(before) {
		t.Error("a page read within the day was written again")
	}
	if err := s.KeepAppPage(t.Context(), db.KeepAppPageParams{TeamID: team.ID, Sha256: page(4), Html: "<p></p>"}); err != nil {
		t.Fatal(err)
	}
	if !readAt(page(4)).Equal(before) {
		t.Error("a page kept within the day was written again")
	}

	n, err := s.DeleteUnreadAppPages(t.Context(), db.DeleteUnreadAppPagesParams{Before: time.Now().Add(-30 * 24 * time.Hour), Batch: 10})
	if err != nil || n != 1 {
		t.Fatalf("deleted %d, %v; want the one unread page", n, err)
	}
	if _, err := s.GetAppPage(t.Context(), db.GetAppPageParams{TeamID: team.ID, Sha256: page(1)}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("the unread page is still read: %v", err)
	}
	for n := 2; n <= 4; n++ {
		if _, err := s.GetAppPage(t.Context(), db.GetAppPageParams{TeamID: team.ID, Sha256: page(n)}); err != nil {
			t.Errorf("page %d was deleted: %v", n, err)
		}
	}
}

// A batch deletes no more than it is given, and the next takes the rest.
func TestUnreadPagesAreDeletedABatchAtATime(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "apps-batches")
	for n := 1; n <= 3; n++ {
		if err := s.KeepAppPage(t.Context(), db.KeepAppPageParams{TeamID: team.ID, Sha256: strings.Repeat(fmt.Sprintf("%02x", n), 32), Html: "<p></p>"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE app_pages SET read_at = now() - interval '40 days' WHERE team_id = $1`, team.ID); err != nil {
		t.Fatal(err)
	}
	arg := db.DeleteUnreadAppPagesParams{Before: time.Now().Add(-30 * 24 * time.Hour), Batch: 2}
	first, err := s.DeleteUnreadAppPages(t.Context(), arg)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.DeleteUnreadAppPages(t.Context(), arg)
	if err != nil {
		t.Fatal(err)
	}
	if first != 2 || second != 1 {
		t.Errorf("deleted %d then %d, want 2 then 1", first, second)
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
// the run's other events stay, of every kind the migrations before it
// allow; migrating again works.
func TestMCPAppsRollBack(t *testing.T) {
	s := migrationStore(t)
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	c := newConversation(t, s, "apps-down")
	r := c.working(t, s, "m-1")
	// Rolling back below the apps undoes every later migration too, the
	// bots among them; migrating up again names each channel's agent from
	// the team's hub agent (20261231093650), which a live team must have.
	hub := insertAgent(t, s, c.team, "hub")
	setHub(t, s, c.team, &hub)
	for i, kind := range []string{"app", "app_called", "text", "reported", "approval_prompted"} {
		if _, err := s.pool.Exec(t.Context(), `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, $2, $3, '{}')`,
			r.ID, 900+i, kind); err != nil {
			t.Fatalf("a %s event: %v", kind, err)
		}
	}

	downTo(t, s, beforeApps)
	if n := count(t, s, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind IN ('app', 'app_called')`, r.ID); n != 0 {
		t.Errorf("rolled back, %d app events are still there", n)
	}
	if n := count(t, s, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind IN ('text', 'reported', 'approval_prompted')`, r.ID); n != 3 {
		t.Errorf("rolling back left %d of the run's 3 other events", n)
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
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, 949, 'reported', '{}')`, r.ID); err != nil {
		t.Errorf("rolled back, a reported event is refused: %v", err)
	}
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate after rolling back: %v", err)
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, 951, 'reported', '{}')`, r.ID); err != nil {
		t.Errorf("migrated again, a reported event is refused: %v", err)
	}
}

// A yes names a tool as the API takes one: present, 128 bytes at most.
func TestAnAppsYesNamesAToolAsTheAPITakesOne(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "apps-yes-name")
	url := "https://charts.example/mcp"
	server := mustCreateServer(t, s, db.CreateMCPServerParams{TeamID: c.team, Name: "charts", Url: &url, Env: []byte(`{}`)})
	grant := func(tool string) error {
		return s.GrantApp(t.Context(), db.GrantAppParams{SessionID: c.session.ID, McpServerID: server.ID, Tool: tool})
	}
	if err := grant(strings.Repeat("t", 128)); err != nil {
		t.Errorf("a 128-byte name: %v", err)
	}
	for _, tool := range []string{"", strings.Repeat("t", 129)} {
		if err := grant(tool); err == nil {
			t.Errorf("a %d-byte name was kept", len(tool))
		}
	}
}

// A page kept again within the day is left as it was, and one kept past it
// is named again; its words are never written over.
func TestAPageKeptAgainIsWrittenAtMostOnceADay(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "apps-keep-again")
	for _, c := range []struct {
		sha     string
		ago     time.Duration
		renamed bool
	}{
		{strings.Repeat("a1", 32), 23 * time.Hour, false},
		{strings.Repeat("b2", 32), 25 * time.Hour, true},
	} {
		if err := s.KeepAppPage(t.Context(), db.KeepAppPageParams{TeamID: team.ID, Sha256: c.sha, Html: "<p>first</p>"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.pool.Exec(t.Context(), `UPDATE app_pages SET read_at = now() - $3::interval WHERE team_id = $1 AND sha256 = $2`,
			team.ID, c.sha, fmt.Sprintf("%d seconds", int(c.ago.Seconds()))); err != nil {
			t.Fatal(err)
		}
		if err := s.KeepAppPage(t.Context(), db.KeepAppPageParams{TeamID: team.ID, Sha256: c.sha, Html: "<p>other</p>"}); err != nil {
			t.Fatal(err)
		}
		var html string
		var fresh bool
		if err := s.pool.QueryRow(t.Context(), `SELECT html, read_at > now() - interval '1 hour' FROM app_pages WHERE team_id = $1 AND sha256 = $2`,
			team.ID, c.sha).Scan(&html, &fresh); err != nil {
			t.Fatal(err)
		}
		if fresh != c.renamed || html != "<p>first</p>" {
			t.Errorf("kept %v ago, then again: named again %v (want %v), words %q", c.ago, fresh, c.renamed, html)
		}
	}
}

// touchPage touches sha's page in team, and says whether it is kept.
func touchPage(t *testing.T, s *Store, team uuid.UUID, sha string) bool {
	t.Helper()
	kept, err := s.TouchAppPage(t.Context(), db.TouchAppPageParams{TeamID: team, Sha256: sha})
	if err != nil {
		t.Fatal(err)
	}
	return kept
}

// A page's touch says whether it is kept: one never kept is not.
func TestAPagesTouchSaysWhetherItIsKept(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "apps-touch")
	sha := strings.Repeat("c3", 32)
	if touchPage(t, s, team.ID, sha) {
		t.Error("a page never kept is kept")
	}
	if err := s.KeepAppPage(t.Context(), db.KeepAppPageParams{TeamID: team.ID, Sha256: sha, Html: "<p></p>"}); err != nil {
		t.Fatal(err)
	}
	if !touchPage(t, s, team.ID, sha) {
		t.Error("a kept page is not")
	}
}

// A page the cleanup deleted is no longer kept, so a client told it has
// the page is told it is gone.
func TestAPageTheCleanupDeletedIsNoLongerKept(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "apps-cleaned")
	sha := strings.Repeat("c4", 32)
	if err := s.KeepAppPage(t.Context(), db.KeepAppPageParams{TeamID: team.ID, Sha256: sha, Html: "<p></p>"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE app_pages SET read_at = now() - interval '2 days' WHERE team_id = $1`, team.ID); err != nil {
		t.Fatal(err)
	}
	// Any cutoff after its last read: how long pages are kept is the
	// runtime's to say.
	if n, err := s.DeleteUnreadAppPages(t.Context(), db.DeleteUnreadAppPagesParams{Before: time.Now().Add(-24 * time.Hour), Batch: 10}); err != nil || n != 1 {
		t.Fatalf("deleted %d, %v", n, err)
	}
	if touchPage(t, s, team.ID, sha) {
		t.Error("a page the cleanup deleted is kept")
	}
}
