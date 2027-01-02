package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/access"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/testhttp"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// theirAccess is what a fake store says of a run's person. The zero value is
// an admin; lost is what they lost since the run was built, by "server/tool",
// "server/" and "sandbox".
type theirAccess struct {
	as   access.Level // everyone for a guest, members for a member
	err  error
	lost map[string]bool
	gone bool // the server was deleted
	// asked is whom each question was of.
	asked []*uuid.UUID
	// noted are the runs whose agent's levels were kept.
	noted   []uuid.UUID
	noteErr error
}

func (f *fakeStore) GetToolAccess(_ context.Context, arg db.GetToolAccessParams) (db.GetToolAccessRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.theirs.asked = append(f.theirs.asked, arg.Person)
	return db.GetToolAccessRow{Members: f.theirs.as != access.Everyone, Admins: f.theirs.as == "" || f.theirs.as == access.Admins}, f.theirs.err
}

func (f *fakeStore) MayUseServerTool(_ context.Context, arg db.MayUseServerToolParams) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.theirs.asked = append(f.theirs.asked, arg.Person)
	if f.theirs.gone {
		return false, pgx.ErrNoRows
	}
	for _, g := range f.grants {
		if g.McpServer.ID == arg.ServerID {
			return !f.theirs.lost[g.McpServer.Name+"/"+arg.Tool], f.theirs.err
		}
	}
	return true, f.theirs.err
}

// MayUseWholeServer is, as the query is, of the server's level and of every
// tool's set apart from it.
func (f *fakeStore) MayUseWholeServer(_ context.Context, arg db.MayUseWholeServerParams) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.theirs.asked = append(f.theirs.asked, arg.Person)
	if f.theirs.gone {
		return false, pgx.ErrNoRows
	}
	as := cmp.Or(f.theirs.as, access.Admins)
	for _, g := range f.grants {
		if g.McpServer.ID != arg.ServerID {
			continue
		}
		for lost := range f.theirs.lost {
			if strings.HasPrefix(lost, g.McpServer.Name+"/") {
				return false, f.theirs.err
			}
		}
		if level := cmp.Or(access.Level(g.McpServer.UsedBy), access.Members); as.Wider(level) {
			return false, f.theirs.err
		}
	}
	for _, t := range f.catalogue {
		if t.McpServerID == arg.ServerID && as.Wider(cmp.Or(access.Level(t.UsedBy), access.Members)) {
			return false, f.theirs.err
		}
	}
	return true, f.theirs.err
}

func (f *fakeStore) MayUseSandbox(_ context.Context, arg db.MayUseSandboxParams) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.theirs.asked = append(f.theirs.asked, arg.Person)
	return !f.theirs.lost["sandbox"], f.theirs.err
}

func (f *fakeStore) NoteHeldLevels(_ context.Context, run uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.theirs.noted = append(f.theirs.noted, run)
	return f.theirs.noteErr
}

// membersUnlessSet is rows at the level a server has unless it is given one.
func membersUnlessSet(rows []db.ListGrantedMCPToolsRow) []db.ListGrantedMCPToolsRow {
	out := slices.Clone(rows)
	for i := range out {
		out[i].UsedBy = cmp.Or(out[i].UsedBy, string(access.Members))
	}
	return out
}

// accessFixture is an agent with the sandbox and two servers: mail, whose
// three tools are an admin's, a member's and everyone's, and calendar, a
// member's. It works for person.
func accessFixture(as access.Level) (*fixture, *uuid.UUID) {
	f := newFixture()
	person := uuid.New()
	f.run.UserID = &person
	f.store.theirs.as = as
	a := f.store.agents[f.agent.ID]
	a.Workspace = true
	f.store.agents[f.agent.ID] = a
	f.store.settings = &db.TeamSetting{TeamID: f.agent.TeamID, SandboxProvider: "sandboxd", SearchProvider: noSearchProvider, BrowserProvider: noBrowserProvider}
	f.builder.WithWorkspaces(&WorkspaceDeps{})
	mail, calendar := urlServer("mail", "http://mail.test", false), urlServer("calendar", "http://calendar.test", false)
	f.store.grants = []db.ListGrantedMCPServersRow{mail, calendar}
	row := func(s db.ListGrantedMCPServersRow, name string, by access.Level) db.ListGrantedMCPToolsRow {
		return db.ListGrantedMCPToolsRow{ID: uuid.New(), McpServerID: s.McpServer.ID, Name: name, InputSchema: []byte(`{"type":"object"}`), UsedBy: string(by)}
	}
	f.store.catalogue = []db.ListGrantedMCPToolsRow{
		row(mail, "delete", access.Admins), row(mail, "read", access.Members), row(mail, "status", access.Everyone),
		row(calendar, "list", access.Members),
	}
	return f, &person
}

// A run is given only the tools its person may use, and its agent is told
// what it was not given, and no more: a tool it never held is not named.
func TestARunIsGivenWhatItsPersonMayUse(t *testing.T) {
	for name, tc := range map[string]struct {
		as          access.Level
		has, lacks  []string
		told, quiet []string
	}{
		"a guest": {
			access.Everyone,
			[]string{"mail__status"},
			[]string{"mail__read", "mail__delete", "calendar__list", BashToolName, "Read", KeepFileToolName, PutFileToolName},
			[]string{"the sandbox", "calendar", "mail's read", "mail's delete"},
			[]string{"status"},
		},
		"a member": {
			access.Members,
			[]string{"mail__status", "mail__read", "calendar__list", BashToolName},
			[]string{"mail__delete"},
			[]string{"mail's delete"},
			[]string{"the sandbox", "calendar", "read"},
		},
		"an admin": {access.Admins, []string{"mail__status", "mail__read", "mail__delete", "calendar__list", BashToolName}, nil, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f, person := accessFixture(tc.as)
			built := f.build(t)
			names := toolNames(built)
			for _, want := range tc.has {
				if !slices.Contains(names, want) {
					t.Errorf("it has no %s, in %v", want, names)
				}
			}
			for _, no := range tc.lacks {
				if slices.Contains(names, no) {
					t.Errorf("it was given %s", no)
				}
				if _, ok := built.answerable[no]; ok {
					t.Errorf("an approved call to %s would be made", no)
				}
			}
			said := built.kept.told()
			for _, want := range tc.told {
				if !strings.Contains(said, want) {
					t.Errorf("the agent is not told of %q: %q", want, said)
				}
			}
			for _, no := range tc.quiet {
				if strings.Contains(said, no) {
					t.Errorf("the agent is told of %q, which was given: %q", no, said)
				}
			}
			if tc.told == nil && said != "" {
				t.Errorf("nothing was kept back, and the agent is told %q", said)
			}
			if (len(tc.told) > 0) != slices.ContainsFunc(built.Unavailable, func(u Unavailable) bool { return strings.Contains(u.Reason, "may not use") }) {
				t.Errorf("the trace says %v", built.Unavailable)
			}
			for _, who := range f.store.theirs.asked {
				if who == nil || *who != *person {
					t.Errorf("it was asked of %v, want the run's person", who)
				}
			}
		})
	}
}

// What a run has nobody behind it for, and a level the brain does not know,
// are nobody's.
func TestNobodyIsAGuest(t *testing.T) {
	f, _ := accessFixture(access.Everyone)
	f.run.UserID = nil
	f.build(t)
	if got := f.store.theirs.asked; len(got) == 0 || got[0] != nil {
		t.Errorf("asked of %v, want of nobody", got)
	}
	f, _ = accessFixture(access.Admins)
	f.store.catalogue[2].UsedBy = "owners"
	if names := toolNames(f.build(t)); slices.Contains(names, "mail__status") {
		t.Errorf("a tool at a level nobody knows was given: %v", names)
	}
}

// A store that cannot say gives no run, rather than one with every tool.
func TestARunIsNotBuiltWhereAccessIsNotKnown(t *testing.T) {
	f, _ := accessFixture(access.Admins)
	f.store.theirs.err = errors.New("the database is away")
	if err := f.buildErr(t); err == nil {
		t.Error("built with nothing known of its person")
	}
}

// It is asked again at each call, so what someone lost while a run works is
// not theirs at its next one, or for a call approved meanwhile.
func TestWhatIsLostIsLostFromTheNextCall(t *testing.T) {
	for name, tc := range map[string]struct {
		lose func(*fakeStore)
		tool string
	}{
		"a tool":               {func(s *fakeStore) { s.theirs.lost = map[string]bool{"mail/read": true} }, "mail__read"},
		"a server since gone":  {func(s *fakeStore) { s.theirs.gone = true }, "calendar__list"},
		"the sandbox":          {func(s *fakeStore) { s.theirs.lost = map[string]bool{"sandbox": true} }, BashToolName},
		"what cannot be known": {func(s *fakeStore) { s.theirs.err = errors.New("away") }, "mail__read"},
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := accessFixture(access.Admins)
			built := f.build(t)
			f.store.mu.Lock()
			tc.lose(f.store)
			f.store.mu.Unlock()
			for from, tl := range map[string]func() (string, error){
				"called": func() (string, error) { return tool(t, built, tc.tool).Invoke(t.Context(), json.RawMessage(`{}`)) },
				"approved": func() (string, error) {
					return answering(built.answerable[tc.tool]).Invoke(t.Context(), json.RawMessage(`{}`))
				},
			} {
				if out, err := tl(); err == nil || !strings.Contains(err.Error(), "not made") {
					t.Errorf("%s: %q, %v; want it not made", from, out, err)
				}
			}
		})
	}
}

// A command server's room is the whole server's, and any of its tools may
// have written there: someone without one of them is not handed its files,
// whichever way round the tool and its server are set.
func TestAServersFilesAreForWhoMayUseAllOfIt(t *testing.T) {
	for name, c := range map[string]struct {
		as           access.Level
		server, tool access.Level
		theirs       bool
	}{
		"a guest, a tool opened to them":        {access.Everyone, access.Members, access.Everyone, false},
		"a member, all of it theirs":            {access.Members, access.Members, access.Everyone, true},
		"a member, a tool kept to admins":       {access.Members, access.Members, access.Admins, false},
		"a member, a tool opened of an admins'": {access.Members, access.Admins, access.Members, false},
		"an admin, a tool kept to admins":       {access.Admins, access.Members, access.Admins, true},
	} {
		f, _ := accessFixture(c.as)
		tools := commandServer("tools")
		tools.McpServer.UsedBy = string(c.server)
		f.store.grants = []db.ListGrantedMCPServersRow{tools}
		row := func(name string, by access.Level) db.ListGrantedMCPToolsRow {
			return db.ListGrantedMCPToolsRow{ID: uuid.New(), McpServerID: tools.McpServer.ID, Name: name, InputSchema: []byte(`{"type":"object"}`), UsedBy: string(by)}
		}
		f.store.catalogue = []db.ListGrantedMCPToolsRow{row("status", access.Everyone), row("export", c.tool)}
		built := Built{servers: &runServers{b: f.builder}, answerable: map[string]agent.Tool{}, reads: map[string]bool{}}
		may, err := access.Of(t.Context(), f.store, f.run.TeamID, f.run.UserID)
		if err != nil {
			t.Fatal(err)
		}
		held, err := f.builder.tools(t.Context(), f.run, f.agent.ID, may, nil, reservedFor{}, nil, &built)
		if err != nil || len(held.tools) == 0 {
			t.Fatalf("%s: tools = %d, %v", name, len(held.tools), err)
		}
		if _, files := held.commands["tools"]; files != c.theirs {
			t.Errorf("%s: its files are theirs: %t, want %t", name, files, c.theirs)
		}
	}
}

// keep_file asks again of the room it reads: the sandbox, or the server with
// every tool of it, named as the model named it.
func TestKeepingAFileAsksOfItsRoom(t *testing.T) {
	for _, c := range []struct {
		lost, args string
		want       bool
	}{
		{"", `{"path":"a","server":"tools"}`, true},
		{"sandbox", `{"path":"a","server":"tools"}`, true},
		{"tools/", `{"path":"a","server":"tools"}`, false},
		{"tools/export", `{"path":"a","server":"tools"}`, false},
		{"tools/", `{"path":"a","server":" tools "}`, false},
		{"gone", `{"path":"a","server":"tools"}`, false},
		{"unknown", `{"path":"a","server":"tools"}`, false},
	} {
		f, _ := accessFixture(access.Admins)
		s := commandServer("tools")
		f.store.grants = append(f.store.grants, s)
		f.store.theirs.lost, f.store.theirs.gone = map[string]bool{c.lost: true}, c.lost == "gone"
		if c.lost == "unknown" {
			f.store.theirs.err = errors.New("away")
		}
		rooms := newServerRooms(t)
		rooms.files["tools"] = map[string]string{"a": "x"}
		k := &keepFile{
			keep: stubKeeper{err: errEmpty}, servers: map[string]db.McpServer{"tools": s.McpServer},
			rooms: rooms, client: testhttp.IsolatedClient(t), one: make(chan struct{}, 1), may: f.builder.mayKeep(f.run),
		}
		_, err := k.invoke(t.Context(), json.RawMessage(c.args))
		if read := len(rooms.asked) > 0; read != c.want || strings.Contains(err.Error(), "not made") == c.want {
			t.Errorf("having lost %q, the room of %s was read %t, %v; want %t", c.lost, c.args, read, err, c.want)
		}
	}
}

// The workspace is the sandbox's: one lost meanwhile is not read from.
func TestKeepingAWorkspaceFileAsksOfTheSandbox(t *testing.T) {
	f, _ := accessFixture(access.Admins)
	k := &keepFile{ws: &runWorkspace{}, may: f.builder.mayKeep(f.run)}
	if _, err := k.reader(t.Context(), ""); err != nil {
		t.Errorf("theirs, it is refused: %v", err)
	}
	f.store.theirs.lost = map[string]bool{"sandbox": true}
	if _, err := k.reader(t.Context(), ""); !errors.Is(err, errNoLonger) {
		t.Errorf("lost, it answers %v", err)
	}
}

// The graph does not show an agent a tool its person may not use: not to the
// orchestrator either. The builder sees the whole team, which it designs.
func TestTheGraphLeavesOutWhatIsNotTheirs(t *testing.T) {
	for name, c := range map[string]struct {
		run  db.Run
		left int
	}{
		"an agent": {db.Run{}, 1}, "the orchestrator": {db.Run{Hub: true}, 1}, "the builder": {db.Run{Builder: true}, 2},
	} {
		f, person := accessFixture(access.Everyone)
		theirs, kept := uuid.New(), uuid.New()
		reach := &fakeReach{tools: []uuid.UUID{theirs, kept}, teamTools: []uuid.UUID{theirs, kept}, kept: []uuid.UUID{kept}}
		f.builder.graph = &GraphDeps{Store: reach}
		c.run.TeamID, c.run.UserID = f.run.TeamID, person
		got, err := f.builder.reach(c.run, db.Agent{ID: f.agent.ID})(t.Context())
		if err != nil || len(got.Tools) != c.left || got.Tools[0] != theirs {
			t.Errorf("%s reaches %v, %v; want %d", name, got.Tools, err, c.left)
		}
		if c.left == 1 && (len(reach.keptAsked) != 1 || reach.keptAsked[0].Person != person || reach.keptAsked[0].TeamID != f.run.TeamID) {
			t.Errorf("%s: asked of %+v", name, reach.keptAsked)
		}
		if reach.keptErr = errors.New("away"); c.left == 1 {
			if _, err := f.builder.reach(c.run, db.Agent{ID: f.agent.ID})(t.Context()); err == nil {
				t.Errorf("%s: what is kept cannot be read, and the graph is searched", name)
			}
		}
	}
}

// Every tool of the brain's own is either a member's to have agents use, and
// kept from a guest as the sandbox is, or everyone's, for the reason given. A
// new one is decided here before it is anybody's.
func TestEveryBuiltInToolIsDecided(t *testing.T) {
	const (
		chat  = "it reads or writes the person's own conversation"
		web   = "it reaches the public web, and no account of the team's"
		work  = "it plans or hands on work that is still the person's, with their tools"
		asks  = "what it asks for is decided elsewhere, by who the person is"
		build = "the builder's, which only proposes"
	)
	everyones := map[string]string{
		AskToolName: chat, ReplyToolName: chat, ShowToolName: chat, HistoryToolName: chat, AttachmentsToolName: chat,
		ReadAttachmentToolName: chat, SendFileToolName: chat, BehindToolName: chat,
		WebSearchToolName: web, WebFetchToolName: web, BrowserOpenToolName: web, BrowserClickToolName: web,
		BrowserTypeToolName: web, BrowserSnapshotToolName: web, BrowserScreenshotToolName: web,
		DelegateToolName: work, PlanToolName: work, GraphToolName: work,
		RememberToolName: asks, LookToolName: "the person's own computer, which asks them",
		FindMCPServersToolName: build, ListMCPToolsToolName: build, ProposeToolName: build, TeamToolName: build,
	}
	kept := append([]string{KeepFileToolName, PutFileToolName}, WorkspaceToolNames...)

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	named := regexp.MustCompile(`(?m)^\s*(?:const )?\w+ToolName\s*=\s*"(\w+)"`)
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range named.FindAllStringSubmatch(string(src), -1) {
			seen++
			if why := everyones[m[1]]; (why != "") == slices.Contains(kept, m[1]) {
				t.Errorf("%s (%s): who may have agents use it is not decided", m[1], f)
			}
		}
	}
	if seen < len(everyones)+len(kept) {
		t.Errorf("only %d tools were found", seen)
	}
}

func TestManyKeptBackAreNamedShort(t *testing.T) {
	names := make([]string, mostKept+5)
	for i := range names {
		names[i] = "t"
	}
	if got := inShort(names); !strings.HasSuffix(got, "and 5 more") || strings.Count(got, "t,") != mostKept-1 {
		t.Errorf("in short: %q", got)
	}
}

// The agent is told with the person's message what it was not given, and the
// system prompt, which everyone's runs share the cache of, stays as it was.
func TestTheAgentIsToldWithTheMessage(t *testing.T) {
	system := map[string]string{}
	for _, role := range []string{"guest", "admin"} {
		f := newExecFixture(t, newScripted(answer("42", 1, 1)))
		var person uuid.UUID
		if err := f.raw.QueryRow(t.Context(), `INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, uuid.NewString()).Scan(&person); err != nil {
			t.Fatal(err)
		}
		f.mustExec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)`, f.team, person, role)
		f.mustExec(t, `UPDATE runs SET user_id = $2 WHERE id = $1`, f.run, person)
		f.mustExec(t, `WITH s AS (INSERT INTO mcp_servers (team_id, name, url) VALUES ($1, 'mail', 'http://mail.test') RETURNING id),
			g AS (INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id) SELECT $2, id, $1 FROM s)
			INSERT INTO mcp_tools (mcp_server_id, team_id, name) SELECT id, $1, 'read' FROM s`, f.team, f.agent)
		f.mustExecute(t)
		req := f.model.requests()[0]
		if got := strings.Contains(textOf(req.Messages), "Not for the person you are working for, by their role here: mail."); got != (role == "guest") {
			t.Errorf("working for a %s, the agent is told: %t", role, got)
		}
		for _, c := range req.System {
			system[role] += c.Text
		}
		if noted := slices.Contains(kinds(f.events(t)), "tool_unavailable"); role == "guest" && !noted {
			t.Error("the trace does not say what was kept back")
		}
	}
	if system["guest"] != system["admin"] {
		t.Error("the system prompt differs with who is asking")
	}
}

// What a run's agent holds is kept with its transcript before a tool of it is
// given, so a run that cannot keep it is not built. A replay works on no
// transcript of the conversation's.
func TestWhatARunIsBuiltWithIsNoted(t *testing.T) {
	f := newReplayFixture(t, answer("done", 1, 1))
	f.replay(t)
	if len(f.store.theirs.noted) != 0 {
		t.Errorf("a replay noted %v", f.store.theirs.noted)
	}
	held := newFixture()
	held.build(t)
	if !slices.Equal(held.store.theirs.noted, []uuid.UUID{held.run.ID}) {
		t.Errorf("noted %v, want the run built", held.store.theirs.noted)
	}
	held.store.theirs.noteErr = errors.New("away")
	if _, err := held.builder.Build(t.Context(), held.run, noSession{}, Lineage{}); err == nil {
		t.Error("a run was built on a transcript that does not know with what")
	}
}
