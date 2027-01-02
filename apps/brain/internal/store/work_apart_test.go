package store

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// apart is a team with a person of each kind and an MCP server for its
// admins alone, in one conversation.
type apart struct {
	runFixture
	mail   uuid.UUID
	people map[string]*uuid.UUID
}

func newApart(t *testing.T, s *Store) apart {
	t.Helper()
	if err := s.LoadRBAC(t.Context()); err != nil {
		t.Fatalf("LoadRBAC: %v", err)
	}
	a := apart{runFixture: newRunFixture(t, s, "platform"), people: map[string]*uuid.UUID{"nobody": nil}}
	for _, role := range []string{"admin", "member", "guest"} {
		id := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, role+uuid.NewString())
		exec(t, s, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)`, a.team, id, role)
		a.people[role] = &id
	}
	a.mail = insertServer(t, s, a.team, "mail")
	exec(t, s, `UPDATE mcp_servers SET used_by = 'admins' WHERE id = $1`, a.mail)
	exec(t, s, `INSERT INTO team_settings (team_id, sandbox_provider, sandbox_secret_id) VALUES ($1, 'e2b', gen_random_uuid())
		ON CONFLICT (team_id) DO UPDATE SET sandbox_provider = EXCLUDED.sandbox_provider, sandbox_secret_id = EXCLUDED.sandbox_secret_id`, a.team)
	return a
}

func (a apart) run(t *testing.T, s *Store, who string) db.Run {
	t.Helper()
	r, err := s.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), SessionID: a.session, Input: "look", AgentID: a.agent, TeamID: a.team, UserID: a.people[who],
	})
	if err != nil {
		t.Fatalf("CreateRun for %s: %v", who, err)
	}
	return r
}

func (a apart) atWork(t *testing.T, s *Store, who string) uuid.UUID {
	t.Helper()
	id, err := s.ActiveAgentRun(t.Context(), db.ActiveAgentRunParams{SessionID: a.session, AgentID: &a.agent, TeamID: a.team, Person: a.people[who]})
	if err != nil {
		return uuid.Nil
	}
	return id
}

// Whoever may use all that an agent holds shares its full work, whatever
// their role; anyone else has their level's. What the agents it can give work
// to hold is held too, however far down.
func TestWhoMayUseWhatAnAgentHolds(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	holder := insertAgent(t, s, a.team, "holder")
	between := insertAgent(t, s, a.team, "between")
	exec(t, s, `INSERT INTO agent_mcp_servers (agent_id, team_id, mcp_server_id) VALUES ($1, $2, $3)`, holder, a.team, a.mail)
	exec(t, s, `UPDATE agents SET delegation = 'listed' WHERE id = $1`, between)
	exec(t, s, `INSERT INTO agent_delegates (agent_id, team_id, delegate_id) VALUES ($1, $2, $3)`, between, a.team, holder)
	full, members, all := "admin ", "admin member ", "admin member guest nobody "
	for name, c := range map[string]struct {
		set        string // on the agent, $1
		hub, build bool
		full       string
	}{
		"nothing":                          {"", false, false, all},
		"the sandbox":                      {`UPDATE agents SET workspace = true WHERE id = $1`, false, false, members},
		"a server for admins":              {`INSERT INTO agent_mcp_servers (agent_id, team_id, mcp_server_id) SELECT $1, team_id, id FROM mcp_servers WHERE name = 'mail'`, false, false, full},
		"one that can give it work":        {`INSERT INTO agent_delegates (agent_id, team_id, delegate_id) SELECT a.id, a.team_id, d.id FROM agents a, agents d WHERE a.id = $1 AND d.name = 'between'`, false, false, full},
		"one that can give work to anyone": {`UPDATE agents SET delegation = 'team' WHERE id = $1`, false, false, full},
		"the orchestrator":                 {"", true, false, full},
		"the builder":                      {"", false, true, all},
	} {
		agent := insertAgent(t, s, a.team, "a-"+uuid.NewString()[:8])
		if strings.Contains(c.set, "agent_delegates") {
			exec(t, s, `UPDATE agents SET delegation = 'listed' WHERE id = $1`, agent)
		}
		if c.set != "" {
			exec(t, s, c.set, agent)
		}
		which := &agent
		if c.hub || c.build {
			which = nil
		}
		for who, person := range a.people {
			want := map[string]string{"admin": "", "member": "members", "guest": "everyone", "nobody": "everyone"}[who]
			if strings.Contains(c.full, who+" ") {
				want = ""
			}
			if got := scalar[string](t, s, `SELECT agent_access($1, $2, $3, $4, '')`, which, c.hub, a.team, person); got != want {
				t.Errorf("%s, for %s: %q, want %q", name, who, got, want)
			}
		}
		exec(t, s, `DELETE FROM agents WHERE id = $1`, agent)
	}
}

// A workspace is nothing to hold in a team with no sandbox.
func TestASandboxThatIsOffIsNotHeld(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	exec(t, s, `UPDATE agents SET workspace = true WHERE id = $1`, a.agent)
	exec(t, s, `UPDATE team_settings SET sandbox_provider = 'none', sandbox_secret_id = NULL WHERE team_id = $1`, a.team)
	if r := a.run(t, s, "guest"); *r.Transcript != transcriptKey(a.session, a.agent.String()) {
		t.Errorf("a guest's transcript is %s, want the full one", *r.Transcript)
	}
}

// A tool set apart from its server counts where the agent is granted it, and
// not where its grant leaves the tool out.
func TestAToolApartCountsWhereItIsGranted(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	exec(t, s, `UPDATE mcp_servers SET used_by = 'members' WHERE id = $1`, a.mail)
	exec(t, s, `INSERT INTO mcp_tool_access VALUES ($1, 'delete', 'admins')`, a.mail)
	exec(t, s, `INSERT INTO agent_mcp_servers (agent_id, team_id, mcp_server_id) VALUES ($1, $2, $3)`, a.agent, a.team, a.mail)
	level := func() string {
		return scalar[string](t, s, `SELECT agent_access($1, false, $2, $3, '')`, a.agent, a.team, a.people["member"])
	}
	if got := level(); got != "members" {
		t.Errorf("with a tool for admins, a member has %q", got)
	}
	exec(t, s, `UPDATE agent_mcp_servers SET allow = '{read}' WHERE agent_id = $1`, a.agent)
	if got := level(); got != "" {
		t.Errorf("not granted that tool, a member has %q, want all of it", got)
	}
}

// One agent works at once for an admin and for a guest in a conversation,
// each on a transcript of its own, and each is found only by people with the
// same access; where it holds nothing limited, all share the one.
func TestWorkIsFoundByWhoeverHasItsAccess(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	r := a.run(t, s, "admin")
	for who := range a.people {
		if a.atWork(t, s, who) != r.ID {
			t.Errorf("%s does not share the work of an agent that holds nothing", who)
		}
	}
	settle(t, s, r.ID)

	exec(t, s, `UPDATE agents SET workspace = true WHERE id = $1`, a.agent)
	admins := a.run(t, s, "admin")
	if *admins.Transcript != *r.Transcript {
		t.Errorf("the full transcript moved from %s to %s", *r.Transcript, *admins.Transcript)
	}
	if got := a.atWork(t, s, "guest"); got != uuid.Nil {
		t.Errorf("a guest finds the admin's run %s", got)
	}
	guests := a.run(t, s, "guest") // beside it: runs_one_writer is by transcript
	if *guests.Transcript != transcriptKey(a.session, a.agent.String())+":for:everyone" {
		t.Errorf("the guest's transcript is %s", *guests.Transcript)
	}
	for who, want := range map[string]uuid.UUID{"admin": admins.ID, "member": admins.ID, "guest": guests.ID, "nobody": guests.ID} {
		if got := a.atWork(t, s, who); got != want {
			t.Errorf("%s finds %s, want %s", who, got, want)
		}
	}
}

// What came too late for a run starts one for the first who wrote it, on the
// same transcript, and for the run's own person where nobody is known to have.
func TestWhatCameTooLateIsForWhoWroteIt(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		wrote []string
		want  string
	}{"two people": {[]string{"member", "admin"}, "member"}, "one unknown": {[]string{"nobody", "member"}, "member"}, "nobody known": {[]string{"nobody"}, "admin"}} {
		s := queryStore(t)
		a := newApart(t, s)
		r := a.run(t, s, "admin")
		claim(t, s, r.ID, "w1")
		for _, who := range c.wrote {
			if _, err := s.SteerTree(t.Context(), db.SteerTreeParams{RootID: r.ID, Text: "and this", Person: a.people[who]}); err != nil {
				t.Fatal(err)
			}
		}
		_, next, err := s.FinishRunWithEvent(t.Context(), db.FinishRunParams{ID: r.ID, Worker: "w1", Status: "succeeded"}, db.AppendRunEventParams{RunID: r.ID, Worker: "w1", Kind: "finished", Payload: []byte(`{}`)})
		if err != nil || next == uuid.Nil {
			t.Fatalf("%s: no run followed: %v", name, err)
		}
		got, err := s.GetRun(t.Context(), next)
		if err != nil || got.UserID == nil || *got.UserID != *a.people[c.want] || *got.Transcript != *r.Transcript {
			t.Errorf("%s: it is for %v on %v, %v; want the %s", name, got.UserID, got.Transcript, err, c.want)
		}
	}
}

// Words that came too late from one who has other access by then start the
// run's own person's: its transcript is no longer theirs to read.
func TestWhatCameTooLateFromOneWithOtherAccessIsNotForThem(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	exec(t, s, `UPDATE agents SET workspace = true WHERE id = $1`, a.agent)
	r := a.run(t, s, "admin")
	claim(t, s, r.ID, "w1")
	if _, err := s.SteerTree(t.Context(), db.SteerTreeParams{RootID: r.ID, Text: "and this", Person: a.people["member"]}); err != nil {
		t.Fatal(err)
	}
	exec(t, s, `UPDATE team_members SET role = 'guest' WHERE team_id = $1 AND user_id = $2`, a.team, a.people["member"])
	_, next, err := s.FinishRunWithEvent(t.Context(), db.FinishRunParams{ID: r.ID, Worker: "w1", Status: "succeeded"}, db.AppendRunEventParams{RunID: r.ID, Worker: "w1", Kind: "finished", Payload: []byte(`{}`)})
	if err != nil || next == uuid.Nil {
		t.Fatalf("no run followed: %v", err)
	}
	if got, err := s.GetRun(t.Context(), next); err != nil || *got.UserID != *a.people["admin"] {
		t.Errorf("it is for %v, %v; want the admin", got.UserID, err)
	}
}

// Nor is it the run's own person's once their access changed: they are
// answered on the transcript they have now, by the run they have at work there,
// or else by one that starts. The message behind it is asked there too, so it
// is taken, and by nobody who reads the old one.
func TestWhatFollowsARunWhosePersonHasOtherAccessIsOnTheirs(t *testing.T) {
	t.Parallel()
	for name, busy := range map[string]bool{"free": false, "at work": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := queryStore(t)
			a := newApart(t, s)
			exec(t, s, `UPDATE agents SET workspace = true WHERE id = $1`, a.agent)
			var theirs db.Run
			if busy {
				theirs = a.run(t, s, "guest")
			}
			r := a.run(t, s, "member")
			claim(t, s, r.ID, "w1")
			message := scalar[uuid.UUID](t, s, `WITH c AS (INSERT INTO channels (team_id, provider, name) VALUES ($1, 'telegram', 'late') RETURNING id)
				INSERT INTO messages (channel_id, session_id, user_id, external_id, text) SELECT id, $2, $3, 'm', 'and this' FROM c RETURNING id`, a.team, a.session, a.people["member"])
			if err := s.MarkMessageAsks(t.Context(), db.MarkMessageAsksParams{MessageID: message, RunID: r.ID}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SteerTree(t.Context(), db.SteerTreeParams{RootID: r.ID, Text: "and this", Person: a.people["member"]}); err != nil {
				t.Fatal(err)
			}
			exec(t, s, `UPDATE team_members SET role = 'guest' WHERE team_id = $1 AND user_id = $2`, a.team, a.people["member"])
			_, next, err := s.FinishRunWithEvent(t.Context(), db.FinishRunParams{ID: r.ID, Worker: "w1", Status: "succeeded"}, db.AppendRunEventParams{RunID: r.ID, Worker: "w1", Kind: "finished", Payload: []byte(`{}`)})
			if err != nil || (next == uuid.Nil) != busy {
				t.Fatalf("a run followed: %s, %v", next, err)
			}
			key := transcriptKey(a.session, a.agent.String()) + ":for:everyone"
			if busy {
				next = theirs.ID
				if got := scalar[string](t, s, `SELECT string_agg(session || ' ' || text || ' ' || user_id, ',') FROM agent_steers`); got != key+" and this "+a.people["member"].String() {
					t.Errorf("left to be read: %q", got)
				}
				if err := s.ConsumeSteer(t.Context(), next); err != nil {
					t.Fatal(err)
				}
			} else if got, err := s.GetRun(t.Context(), next); err != nil || *got.UserID != *a.people["member"] || *got.Transcript != key {
				t.Errorf("it is for %v on %s, %v; want the member on %s", got.UserID, *got.Transcript, err, key)
			}
			if got := scalar[string](t, s, `SELECT string_agg(transcript || ' ' || consumed_by, ',') FROM message_asks`); got != key+" "+next.String() {
				t.Errorf("the message was asked and taken as %q, want %s by %s", got, key, next)
			}
			if n := scalar[int](t, s, `SELECT count(*) FROM run_events WHERE kind = 'consumed' AND run_id = $1`, next); n != 1 {
				t.Errorf("%d messages said to be taken by it, want one", n)
			}
		})
	}
}

// Conversations from before levels were kept are noted with what their agents
// held at the upgrade, so a server opened after it shows nobody what it
// answered before, though the agent never ran again.
func TestTranscriptsFromBeforeAreNotedWithWhatTheirAgentsHold(t *testing.T) {
	s := migrationStore(t)
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	a := newApart(t, s)
	exec(t, s, `INSERT INTO agent_mcp_servers (agent_id, team_id, mcp_server_id) VALUES ($1, $2, $3)`, a.agent, a.team, a.mail)
	open := a
	open.agent = insertAgent(t, s, a.team, "open")
	r := a.run(t, s, "admin")
	settle(t, s, r.ID)
	settle(t, s, open.run(t, s, "admin").ID)
	exec(t, s, `DELETE FROM transcript_levels`)
	downTo(t, s, 20270102130000)
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate again: %v", err)
	}
	if got := scalar[string](t, s, `SELECT string_agg(transcript || ' ' || level, ',') FROM transcript_levels`); got != *r.Transcript+" admins" {
		t.Errorf("noted %q, want the admin's server alone", got)
	}
	exec(t, s, `UPDATE mcp_servers SET used_by = 'everyone' WHERE id = $1`, a.mail)
	if got := a.run(t, s, "guest"); *got.Transcript == *r.Transcript {
		t.Error("a guest reads on in what an admin's server answered")
	}
}

// What a transcript was written with stays with it: an agent that loses an
// admin's server, a delegate that had it, or has it opened to all, does not
// hand what it answered to those who could not use it then. A conversation
// where it never worked with it is everyone's.
func TestATranscriptKeepsTheLevelsItWasWrittenWith(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		delegate bool
		after    string
	}{
		"taken off":                   {false, `DELETE FROM agent_mcp_servers WHERE mcp_server_id = $1`},
		"opened":                      {false, `UPDATE mcp_servers SET used_by = 'everyone' WHERE id = $1`},
		"a delegate's, which is gone": {true, `DELETE FROM agents WHERE id = (SELECT agent_id FROM agent_mcp_servers WHERE mcp_server_id = $1)`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := queryStore(t)
			a := newApart(t, s)
			holder := a.agent
			if c.delegate {
				holder = insertAgent(t, s, a.team, "holder")
				exec(t, s, `UPDATE agents SET delegation = 'team' WHERE id = $1`, a.agent)
			}
			exec(t, s, `INSERT INTO agent_mcp_servers (agent_id, team_id, mcp_server_id) VALUES ($1, $2, $3)`, holder, a.team, a.mail)
			r := a.run(t, s, "admin")
			for range 2 { // a resume builds it again
				if err := s.NoteHeldLevels(t.Context(), r.ID); err != nil {
					t.Fatal(err)
				}
			}
			settle(t, s, r.ID)
			exec(t, s, c.after, a.mail)

			full := transcriptKey(a.session, a.agent.String())
			for who, want := range map[string]string{"admin": full, "member": full + ":for:members", "guest": full + ":for:everyone"} {
				got := a.run(t, s, who)
				if *got.Transcript != want {
					t.Errorf("%s is on %s, want %s", who, *got.Transcript, want)
				}
				settle(t, s, got.ID)
			}
			exec(t, s, `DELETE FROM transcript_levels`)
			if got := a.run(t, s, "guest"); *got.Transcript != full {
				t.Errorf("written with nothing kept back, a guest is on %s", *got.Transcript)
			}
		})
	}
}

// A delegate's run notes what it holds with the transcript of its root, where
// its report goes, and what anyone may use is nothing to note.
func TestADelegatesLevelsAreItsRootsTranscripts(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	root := a.run(t, s, "admin")
	helper := insertAgent(t, s, a.team, "helper")
	open := insertServer(t, s, a.team, "open")
	exec(t, s, `UPDATE mcp_servers SET used_by = 'everyone' WHERE id = $1`, open)
	exec(t, s, `INSERT INTO agent_mcp_servers (agent_id, team_id, mcp_server_id) VALUES ($1, $2, $3), ($1, $2, $4)`, helper, a.team, a.mail, open)
	child := scalar[uuid.UUID](t, s, `INSERT INTO runs (id, team_id, session_id, root_run_id, parent_run_id, agent_id, agent_name, input, token_budget, depth, parent_tool_call)
		SELECT gen_random_uuid(), team_id, session_id, id, id, $2, 'helper', 'look', token_budget, 1, 'c1' FROM runs WHERE id = $1 RETURNING id`, root.ID, helper)
	if err := s.NoteHeldLevels(t.Context(), child); err != nil {
		t.Fatal(err)
	}
	if got := scalar[string](t, s, `SELECT string_agg(transcript || ' ' || level, ',') FROM transcript_levels`); got != *root.Transcript+" admins" {
		t.Errorf("noted %q", got)
	}
}

// A stop is for all that the agent has at work, for whomever, and no other's.
func TestAnAgentsWorkIsFoundWhoeverItIsFor(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	exec(t, s, `UPDATE agents SET workspace = true WHERE id = $1`, a.agent)
	admins, guests := a.run(t, s, "admin"), a.run(t, s, "guest")
	b := a
	b.agent = insertAgent(t, s, a.team, "another")
	b.run(t, s, "admin")
	got, err := s.AgentRunsAtWork(t.Context(), db.AgentRunsAtWorkParams{SessionID: a.session, AgentID: a.agent})
	if err != nil || len(got) != 2 || got[0] != guests.ID || got[1] != admins.ID {
		t.Errorf("at work %v, %v; want the guest's and the admin's", got, err)
	}
	chain, err := s.StartChain(t.Context(), db.StartChainParams{ID: uuid.New(), TeamID: a.team, SessionID: a.session, RootID: admins.ID, MaxHandovers: 5, TokenBudget: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if got, err = s.AgentRunsAtWork(t.Context(), db.AgentRunsAtWorkParams{SessionID: a.session, AgentID: a.agent, Chain: chain}); err != nil || len(got) != 1 || got[0] != guests.ID {
		t.Errorf("outside the admin's chain %v, %v; want the guest's", got, err)
	}
	settle(t, s, guests.ID)
	if got, err = s.AgentRunsAtWork(t.Context(), db.AgentRunsAtWorkParams{SessionID: a.session, AgentID: a.agent}); err != nil || len(got) != 1 {
		t.Errorf("at work %v, %v; want the one left", got, err)
	}
}

// Words that wait for a run are still their writer's once two accounts of
// theirs are made one.
func TestASteerGoesWithItsWritersAccount(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	r := a.run(t, s, "admin")
	if _, err := s.SteerTree(t.Context(), db.SteerTreeParams{RootID: r.ID, Text: "and this", Person: a.people["member"]}); err != nil {
		t.Fatal(err)
	}
	if err := s.CarryUser(t.Context(), db.CarryUserParams{FromUser: *a.people["member"], ToUser: *a.people["guest"]}); err != nil {
		t.Fatal(err)
	}
	if got := scalar[uuid.UUID](t, s, `SELECT user_id FROM agent_steers`); got != *a.people["guest"] {
		t.Errorf("the words are %s's, want the account it became", got)
	}
}

// A file a tool returned opens for work on the same transcript, a delegate's
// too, and for everyone once sent; a person's own look finds it always.
func TestAToolsFileIsForItsOwnWork(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApart(t, s)
	exec(t, s, `UPDATE agents SET workspace = true WHERE id = $1`, a.agent)
	admins, guests := a.run(t, s, "admin"), a.run(t, s, "guest")
	file := scalar[uuid.UUID](t, s, `INSERT INTO attachments (session_id, team_id, run_id, tool, call_id, object_key, key_version, media_type, size_bytes, filename)
		VALUES ($1, $2, $3, 'mail__export', 'c1', 'k', 1, 'text/csv', 3, 'mail.csv') RETURNING id`, a.session, a.team, admins.ID)
	opens := func(reader *uuid.UUID) bool {
		t.Helper()
		_, err := s.GetAttachmentInSession(t.Context(), db.GetAttachmentInSessionParams{ID: file, SessionID: a.session, Reader: reader})
		rows, listErr := s.ListAttachmentsBySession(t.Context(), db.ListAttachmentsBySessionParams{SessionID: a.session, Reader: reader, PageSize: 5})
		if listErr != nil || (len(rows) == 1) != (err == nil) {
			t.Fatalf("read %v, listed %d, %v", err, len(rows), listErr)
		}
		return err == nil
	}
	if !opens(&admins.ID) || opens(&guests.ID) || !opens(nil) {
		t.Errorf("the admin's work opens it %t, the guest's %t, a person %t", opens(&admins.ID), opens(&guests.ID), opens(nil))
	}
	if err := s.MarkAttachmentSent(t.Context(), file); err != nil {
		t.Fatal(err)
	}
	if !opens(&guests.ID) {
		t.Error("sent to the conversation, the guest's work does not open it")
	}
}

// Every query that makes a transcript's key says whom it is for: one without
// a person would find, or start, the full work for anyone. One added is
// listed here, with who that is.
func TestEveryTranscriptKeyNamesItsPerson(t *testing.T) {
	t.Parallel()
	const theirs, writer = "sqlc.narg('user_id')::uuid", "(SELECT m.user_id FROM messages m WHERE m.id = a.message_id)"
	want := map[string]string{
		"CreateRun": theirs, "CreateHubRun": theirs, "CreateChannelRun": theirs,
		"CreateTriggeredRun":  "sqlc.arg('user_id')::uuid",
		"CreateHandoverRun":   "from_run.user_id",
		"ActiveAgentRun":      "sqlc.narg('person')::uuid",
		"ActiveSessionChain":  writer,
		"MessageAsksAnswerer": writer,
		"FollowUpPlace":       theirs + " and who.id",
		"RecordTaken":         "(SELECT m.user_id FROM messages m WHERE m.id = sqlc.arg('message_id')::uuid)",
		"DeviceMessageAsked":  "m.user_id",
		"DeviceTalksWith":     "said.user_id",
	}
	files, err := filepath.Glob(filepath.Join("queries", "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for name, body := range queriesIn(string(raw)) {
			for _, rest := range strings.Split(body, "agent_transcript(")[1:] {
				if got[name] != "" {
					got[name] += " and "
				}
				got[name] += strings.Join(strings.Fields(argsOf(rest)[4]), " ")
			}
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("keys are made for\n%v\nwant\n%v", got, want)
	}
}

// argsOf are a call's arguments, from just past its opening bracket.
func argsOf(s string) []string {
	args, deep := []string{""}, 0
	for _, r := range s {
		switch {
		case r == ')' && deep == 0:
			return append(args, make([]string, 5)...)
		case r == ',' && deep == 0:
			args = append(args, "")
			continue
		case r == '(':
			deep++
		case r == ')':
			deep--
		}
		args[len(args)-1] += string(r)
	}
	return make([]string, 5)
}

// Going back leaves a database the brain before it runs on. Coming forward, a
// tool's file that was sent is the conversation's, and no other.
func TestTheWorkApartMigrationKnowsWhichFilesWereSent(t *testing.T) {
	s := migrationStore(t)
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	c := newConversation(t, s, "sent-before")
	r := c.working(t, s, "m-1")
	kept := func(name string) uuid.UUID {
		return scalar[uuid.UUID](t, s, `INSERT INTO attachments (session_id, team_id, run_id, tool, call_id, object_key, key_version, media_type, size_bytes, filename)
			SELECT session_id, team_id, id, 'mail__export', $2, $2, 1, 'text/csv', 3, $2 FROM runs WHERE id = $1 RETURNING id`, r.ID, name)
	}
	sent, unsent, onDashboard := kept("sent"), kept("unsent"), kept("on-dashboard")
	sendFile(t, s, r.ID, sent, "call-1", nil)
	exec(t, s, `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, 900, 'file_sent', jsonb_build_object('file', jsonb_build_object('id', $2::uuid)))`, r.ID, onDashboard)

	downTo(t, s, 20270102110000)
	if scalar[bool](t, s, `SELECT to_regproc('agent_access') IS NOT NULL OR to_regproc('agent_holds') IS NOT NULL OR to_regproc('same_work') IS NOT NULL
		OR to_regprocedure('agent_transcript(uuid, uuid, boolean, boolean)') IS NULL`) {
		t.Error("going back left the functions of today, or took the one before")
	}
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate again: %v", err)
	}
	for id, want := range map[uuid.UUID]bool{sent: true, unsent: false, onDashboard: true} {
		if got := scalar[bool](t, s, `SELECT sent_at IS NOT NULL FROM attachments WHERE id = $1`, id); got != want {
			t.Errorf("the file is sent: %t, want %t", got, want)
		}
	}
}
