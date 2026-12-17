package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/runpanic"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// replayFixture is an agent holding a trusted server's read-only lookup and
// an untrusted server's send, both real MCP servers that count their calls,
// and a Replayer on a scripted model.
type replayFixture struct {
	*fixture
	crm, mail *mcpServer
	model     *scripted
	replayer  *Replayer
}

func newReplayFixture(t *testing.T, turns ...turn) *replayFixture {
	t.Helper()
	f := &replayFixture{fixture: newFixture(), crm: serve(t, "lookup"), mail: serve(t, "send")}
	crm, mail := urlServer("crm", f.crm.url, false), urlServer("mail", f.mail.url, false)
	crm.McpServer.TrustHints = true
	f.store.grants = []db.ListGrantedMCPServersRow{crm, mail}
	f.store.catalogue = []db.ListGrantedMCPToolsRow{
		{McpServerID: crm.McpServer.ID, Name: "lookup", Description: "Look a customer up", InputSchema: []byte(`{"type":"object"}`), Annotations: []byte(`{"readOnlyHint":true}`)},
		{McpServerID: mail.McpServer.ID, Name: "send", Description: "Send an email", InputSchema: []byte(`{"type":"object"}`), Annotations: []byte(`{"readOnlyHint":true}`)},
	}
	f.model = newScripted(turns...)
	runner, err := agent.New(func(agent.Endpoint) (agent.ModelClient, error) { return f.model, nil }, Patterns()...)
	if err != nil {
		t.Fatal(err)
	}
	// No graph: the tools are sent, and a test sees each by its name.
	f.replayer = NewReplayer(f.clients, teamRules{}, nil, nil, nil, runner, agent.Endpoint{})
	return f
}

func (f *replayFixture) replay(t *testing.T, recorded ...Recorded) Replayed {
	t.Helper()
	out, err := f.replayer.Replay(t.Context(), ReplayInput{
		Store: f.store, Objects: f.objects, Run: f.run, Recorded: recorded,
		Messages: []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: "find the customer"}}}},
	})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	return out
}

func hows(calls []Served) []string {
	out := make([]string, len(calls))
	for i, c := range calls {
		out[i] = c.Name + ":" + c.How
	}
	return out
}

// A call the past run made gets what it got then, with no call reaching the
// server; a new read runs; a new call that is not a read is not made, and
// the model is told so.
func TestAReplayServesTheRecordAndMakesOnlyReads(t *testing.T) {
	f := newReplayFixture(t,
		callTool("1", "crm__lookup", `{"id": 1, "name": "Ada"}`),
		callTool("2", "crm__lookup", `{"id":2}`),
		callTool("3", "mail__send", `{"to":"ada@example.com"}`),
		answer("Found Ada.", 10, 5),
	)
	out := f.replay(t, Recorded{Name: "crm__lookup", Arguments: `{"name":"Ada","id":1}`, Output: "Ada, customer since 2021"})

	if want := []string{"crm__lookup:recorded", "crm__lookup:live", "mail__send:not_made"}; !slices.Equal(hows(out.Calls), want) {
		t.Errorf("served %v, want %v", hows(out.Calls), want)
	}
	if n := f.crm.calls.Load(); n != 1 {
		t.Errorf("the read server answered %d calls, want only the new read", n)
	}
	// The send's server is untrusted: its hint is not believed, so the send
	// is not a read, and no call of it reaches the server.
	if n := f.mail.calls.Load(); n != 0 {
		t.Errorf("the send's server answered %d calls, want none", n)
	}
	if out.Output != "Found Ada." || out.Steps == 0 {
		t.Errorf("replayed %+v", out)
	}
	reqs := f.model.requests()
	last := reqs[len(reqs)-1].Messages
	var said []string
	for _, m := range last {
		if m.Role == agent.RoleTool {
			for _, c := range m.Content {
				said = append(said, c.Text)
			}
		}
	}
	if !slices.Contains(said, "Ada, customer since 2021") || !slices.ContainsFunc(said, func(s string) bool { return strings.HasPrefix(s, "Not made: this is a replay") }) {
		t.Errorf("the model read %q, want the record and the not-made notice", said)
	}
}

// A call the past run made twice is served twice; a third is a new call. A
// recorded failure is served as one.
func TestARecordIsServedAsOftenAsItWasMade(t *testing.T) {
	f := newReplayFixture(t,
		callTool("1", "mail__send", `{"to":"a"}`),
		callTool("2", "mail__send", `{"to":"a"}`),
		callTool("3", "mail__send", `{"to":"a"}`),
		callTool("4", "crm__lookup", `{"id":9}`),
		answer("done", 1, 1),
	)
	out := f.replay(t,
		Recorded{Name: "mail__send", Arguments: `{"to":"a"}`, Output: "sent"},
		Recorded{Name: "mail__send", Arguments: `{"to":"a"}`, Output: "sent again"},
		Recorded{Name: "crm__lookup", Arguments: `{"id":9}`, Error: "no such customer"},
	)
	want := []string{"mail__send:recorded", "mail__send:recorded", "mail__send:not_made", "crm__lookup:recorded"}
	if !slices.Equal(hows(out.Calls), want) {
		t.Errorf("served %v, want %v", hows(out.Calls), want)
	}
	if out.Calls[3].Error != "no such customer" || f.crm.calls.Load() != 0 || f.mail.calls.Load() != 0 {
		t.Errorf("a recorded failure was %+v, with %d and %d calls made", out.Calls[3], f.crm.calls.Load(), f.mail.calls.Load())
	}
}

// A workspace and a delegation are held as the agent would hold them, and
// nothing of either is made: there is no room or delegate to reach.
func TestAReplayHoldsTheWorkspaceAndDelegationAsStandIns(t *testing.T) {
	f := newReplayFixture(t,
		callTool("1", BashToolName, `{"command":"rm -rf /workspace"}`),
		callTool("2", DelegateToolName, `{"agent":"writer","brief":"write it"}`),
		answer("done", 1, 1),
	)
	a := f.agent
	a.Workspace, a.Delegation = true, "team"
	f.store.agents[a.ID] = a
	f.store.settings = &db.TeamSetting{SandboxProvider: "e2b", BrowserProvider: "none"}
	out := f.replay(t)
	if !slices.Contains(out.Tools, BashToolName) || !slices.Contains(out.Tools, DelegateToolName) {
		t.Errorf("held %v, want the workspace and delegate as the agent holds them", out.Tools)
	}
	if want := []string{BashToolName + ":not_made", DelegateToolName + ":not_made"}; !slices.Equal(hows(out.Calls), want) {
		t.Errorf("served %v, want %v", hows(out.Calls), want)
	}
}

// Every tool a replay holds that is not a read cannot be made, whatever the
// matching does: its own call is gone before the record is consulted.
func TestATriedToolThatIsNotAReadCannotBeMade(t *testing.T) {
	called := false
	r := newReplaying(nil, map[string]bool{})
	tool := r.wrap(agent.Tool{Name: "send", Invoke: func(context.Context, json.RawMessage) (string, error) {
		called = true
		return "sent", nil
	}})
	_, err := tool.Result(t.Context(), json.RawMessage(`{}`))
	if called || err == nil || !strings.HasPrefix(err.Error(), "Not made") {
		t.Errorf("called %v, err %v; want not made", called, err)
	}
}

// A try that spends its tokens is stopped, and says why, not failed.
func TestAReplayIsStoppedAtItsTokens(t *testing.T) {
	// The first reply crosses the cap and the rest keep asking, so the run
	// cannot finish before it is stopped.
	f := newReplayFixture(t,
		callTool("1", "crm__lookup", `{"id":1}`), callTool("2", "crm__lookup", `{"id":2}`),
		callTool("3", "crm__lookup", `{"id":3}`), callTool("4", "crm__lookup", `{"id":4}`),
		answer("done", 10, 5),
	)
	out, err := f.replayer.Replay(t.Context(), ReplayInput{
		Store: f.store, Objects: f.objects, Run: f.run, Limits: ReplayLimits{Tokens: 10},
		Messages: []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: "go"}}}},
	})
	if err != nil || !errors.Is(out.Over, ErrReplayTokens) {
		t.Errorf("replay = %+v, %v; want stopped at its tokens", out.Over, err)
	}
	// What it spent is kept.
	if out.Usage.InputTokens+out.Usage.OutputTokens < 10 {
		t.Errorf("a stopped try spent %+v, want what its reply used", out.Usage)
	}
}

// A try past its minutes is stopped the same way.
func TestAReplayIsStoppedAtItsTime(t *testing.T) {
	f := newReplayFixture(t, blocked())
	out, err := f.replayer.Replay(t.Context(), ReplayInput{
		Store: f.store, Objects: f.objects, Run: f.run, Limits: ReplayLimits{Time: 50 * time.Millisecond},
		Messages: []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: "go"}}}},
	})
	if err != nil || !errors.Is(out.Over, ErrReplayTime) {
		t.Errorf("replay = %+v, %v; want stopped at its time", out.Over, err)
	}
}

func TestCanonicalArgumentsAreOneText(t *testing.T) {
	for _, tc := range []struct{ a, b string }{
		{`{"a":1,"b":[1,2]}`, `{ "b": [1, 2], "a": 1 }`},
		{`{"n":12345678901234567890}`, `{"n": 12345678901234567890}`},
		{`not json`, `  not json `},
	} {
		if canonical(tc.a) != canonical(tc.b) {
			t.Errorf("%q and %q differ: %q, %q", tc.a, tc.b, canonical(tc.a), canonical(tc.b))
		}
	}
	if canonical(`{"a":1}`) == canonical(`{"a":2}`) {
		t.Error("different arguments read alike")
	}
}

// teamRules is a team in which the run's person holds what perms says.
type teamRules struct {
	perms []string
	rules []db.ApprovalRule
	err   error
}

func (teamRules) FindTeamMember(context.Context, db.FindTeamMemberParams) (string, error) {
	return "member", nil
}

func (r teamRules) ListRolePermissions(context.Context, string) ([]string, error) {
	return r.perms, nil
}

func (r teamRules) ListApprovalRules(context.Context, uuid.UUID) ([]db.ApprovalRule, error) {
	return r.rules, r.err
}

// A read the team's rules deny, or ask about, is not made live in a replay:
// there is no one to ask, and a deny holds whoever runs it.
func TestAReplayKeepsTheTeamsRulesOnReads(t *testing.T) {
	member := uuid.New()
	for _, tc := range []struct {
		name  string
		mode  string
		rules []db.ApprovalRule
		read  bool
	}{
		{"no rule", "writes", nil, true},
		{"approvals off", "off", []db.ApprovalRule{{TargetKind: "tool", Target: WebFetchToolName, Mode: "deny"}}, true},
		{"denied", "writes", []db.ApprovalRule{{TargetKind: "tool", Target: WebFetchToolName, Mode: "deny"}}, false},
		{"asked about", "writes", []db.ApprovalRule{{TargetKind: "tool", Target: WebFetchToolName, Mode: "ask"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWebFixture("none", "")
			w.asAgent(true)
			w.builder.replay, w.builder.rules = true, teamRules{perms: []string{"approval:self"}, rules: tc.rules}
			w.run.UserID = &member
			if w.store.settings == nil {
				w.store.settings = &db.TeamSetting{TeamID: w.run.TeamID}
			}
			w.store.settings.ApprovalMode = tc.mode

			got := w.build(t)

			if got.reads[WebFetchToolName] != tc.read {
				t.Errorf("web_fetch read = %v, want %v", got.reads[WebFetchToolName], tc.read)
			}
		})
	}
}

// The web is a read in a replay only for a past run a person who may
// approve their own calls was there for: for a guest's, or a run nobody was
// there for, a fetch carries data out unseen, so it is not made.
func TestAReplayReachesTheWebOnlyAsThePastRunsPersonWould(t *testing.T) {
	member := uuid.New()
	for _, tc := range []struct {
		name       string
		user       *uuid.UUID
		perms      []string
		unattended bool
		read       bool
	}{
		{"a member who was there", &member, []string{"approval:self"}, false, true},
		{"a member's unattended run", &member, []string{"approval:self"}, true, false},
		{"a guest", &member, nil, false, false},
		{"nobody", nil, []string{"approval:self"}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWebFixture("none", "")
			w.asAgent(true)
			w.builder.replay, w.builder.rules = true, teamRules{perms: tc.perms}
			w.run.UserID, w.run.Unattended = tc.user, tc.unattended

			got := w.build(t)

			if len(toolsNamed(got, WebFetchToolName)) != 1 {
				t.Fatal("web_fetch is not held as the agent holds it")
			}
			if got.reads[WebFetchToolName] != tc.read {
				t.Errorf("web_fetch read = %v, want %v", got.reads[WebFetchToolName], tc.read)
			}
		})
	}
}

// Two tools of one name could make a write read as a read: the replay is
// refused rather than guessed at.
func TestAReplayRefusesTwoToolsOfOneName(t *testing.T) {
	if d := duplicate([]string{"a", "b", "a"}); d != "a" {
		t.Errorf("duplicate = %q, want a", d)
	}
	if d := duplicate([]string{"a", "b"}); d != "" {
		t.Errorf("duplicate = %q, want none", d)
	}
}

// A replayed hub holds its delegate tool as a stand-in, as any agent does.
func TestAReplayedHubHoldsItsDelegateAsAStandIn(t *testing.T) {
	f := newFixture()
	f.builder.replay = true
	f.store.others = 1
	f.run.Hub = true

	tool, ok, err := f.builder.delegateFor(t.Context(), f.agent, f.run, Lineage{})
	if err != nil || !ok || tool.Name != DelegateToolName {
		t.Fatalf("delegate = %q, %v, %v; want the stand-in", tool.Name, ok, err)
	}
}

// A call is read with the result its id names; one with no result is left
// out, and an event that cannot be read fails the reading.
func TestARunsCallsAreReadFromItsEvents(t *testing.T) {
	got, err := RecordedOf([]db.RunEvent{
		{Seq: 1, Kind: "tool_call", Payload: []byte(`{"id":"a","name":"crm__lookup","arguments":"{}"}`)},
		{Seq: 2, Kind: "tool_call", Payload: []byte(`{"id":"b","name":"mail__send","arguments":"{}"}`)},
		{Seq: 3, Kind: "tool_result", Payload: []byte(`{"id":"a","name":"crm__lookup","output":"Ada"}`)},
	})
	if err != nil || len(got) != 1 || got[0] != (Recorded{Name: "crm__lookup", Arguments: "{}", Output: "Ada"}) {
		t.Errorf("recorded %+v, %v", got, err)
	}
	if _, err := RecordedOf([]db.RunEvent{{Seq: 1, Kind: "tool_call", Payload: []byte(`{`)}}); err == nil {
		t.Error("an unreadable event was passed over")
	}
}

// A trusted server's read is made live in a replay only when the team's
// approvals would let it be made with no one asked; anything else, and any
// doubt, is not made, and the server sees no call.
func TestAReplayMakesAServersReadOnlyAsTheTeamsRulesAllow(t *testing.T) {
	rule := func(kind, target, mode string) []db.ApprovalRule {
		return []db.ApprovalRule{{TargetKind: kind, Target: target, Mode: mode}}
	}
	for _, tc := range []struct {
		name       string
		rules      TeamRules
		unattended bool
		live       bool
	}{
		{"no rule", teamRules{}, false, true},
		{"a member's unattended run", teamRules{}, true, true},
		{"a tool rule that denies", teamRules{rules: rule("tool", "crm__lookup", "deny")}, false, false},
		{"a tool rule that asks", teamRules{rules: rule("tool", "crm__lookup", "ask")}, false, false},
		{"a server rule that denies", teamRules{rules: rule("server", "crm", "deny")}, false, false},
		{"a verdict not known", teamRules{rules: rule("tool", "crm__lookup", "maybe")}, false, false},
		{"no rules to read", nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReplayFixture(t, callTool("1", "crm__lookup", `{"id":2}`), answer("done", 10, 5))
			f.store.settings = gatedSettings(f.run.TeamID)
			f.replayer.rules = tc.rules
			f.run.Unattended = tc.unattended

			out := f.replay(t)

			want, calls := "crm__lookup:not_made", int32(0)
			if tc.live {
				want, calls = "crm__lookup:live", 1
			}
			if got := hows(out.Calls); !slices.Equal(got, []string{want}) {
				t.Errorf("calls %v, want %s", got, want)
			}
			if n := f.crm.calls.Load(); n != calls {
				t.Errorf("the server saw %d calls, want %d", n, calls)
			}
		})
	}
}

func gatedSettings(team uuid.UUID) *db.TeamSetting {
	return &db.TeamSetting{
		TeamID: team, ApprovalMode: "writes", SearchProvider: "none",
		CompactionMessages: 10, CompactionTokensMin: 50_000, CompactionTokensMax: 60_000,
	}
}

// Rules that cannot be read fail the replay: it is not made as though there
// were none.
func TestAReplayWhoseRulesCannotBeReadIsNotMade(t *testing.T) {
	f := newReplayFixture(t, answer("done", 10, 5))
	f.store.settings = gatedSettings(f.run.TeamID)
	f.replayer.rules = teamRules{err: errors.New("the store is down")}
	if _, err := f.replayer.Replay(t.Context(), ReplayInput{
		Store: f.store, Objects: f.objects, Run: f.run,
		Messages: []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: "go"}}}},
	}); err == nil {
		t.Error("a replay ran with its team's rules unread")
	}
	if n := len(f.model.requests()); n != 0 {
		t.Errorf("the model was asked %d times", n)
	}
}

// A try that calls no tool keeps an empty list of calls, never none.
func TestAReplayWithNoCallKeepsAnEmptyList(t *testing.T) {
	f := newReplayFixture(t, answer("done", 10, 5))
	out := f.replay(t)
	if out.Calls == nil || len(out.Calls) != 0 {
		t.Errorf("calls = %#v, want an empty list", out.Calls)
	}
}

// A trusted read-only tool a team rule denies is not made live in a
// replay: the server sees no call.
func TestAReplayKeepsADenyOnAServersRead(t *testing.T) {
	f := newReplayFixture(t, callTool("1", "crm__lookup", `{"id":2}`), answer("done", 10, 5))
	f.store.settings = &db.TeamSetting{
		TeamID: f.run.TeamID, ApprovalMode: "writes", SearchProvider: "none",
		CompactionMessages: 10, CompactionTokensMin: 50_000, CompactionTokensMax: 60_000,
	}
	f.replayer.rules = teamRules{rules: []db.ApprovalRule{{TargetKind: "tool", Target: "crm__lookup", Mode: "deny"}}}

	out := f.replay(t)

	if want := []string{"crm__lookup:not_made"}; !slices.Equal(hows(out.Calls), want) {
		t.Errorf("calls %v, want %v", hows(out.Calls), want)
	}
	if n := f.crm.calls.Load(); n != 0 {
		t.Errorf("a denied read reached its server %d times", n)
	}
}

// A replay whose model panics fails with the brain's constant, never with
// what it panicked with, which the log alone keeps, beside the run it
// replayed.
func TestAReplayThatPanicsKeepsItsValueOutOfItsError(t *testing.T) {
	f := newReplayFixture(t)
	runner, err := agent.New(func(agent.Endpoint) (agent.ModelClient, error) {
		return panickingModel{value: "SELECT secret FROM vault"}, nil
	}, Patterns()...)
	if err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	f.replayer = NewReplayer(f.clients, teamRules{}, nil, nil, nil, runner, agent.Endpoint{}).
		WithLogger(slog.New(slog.NewJSONHandler(&logged, nil)))

	_, err = f.replayer.Replay(t.Context(), ReplayInput{
		Store: f.store, Objects: f.objects, Run: f.run,
		Messages: []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: "find the customer"}}}},
	})

	if !errors.Is(err, runpanic.ErrPanicked) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("Replay() = %v; want runpanic.ErrPanicked and nothing of the panic", err)
	}
	if !strings.Contains(logged.String(), "SELECT secret FROM vault") ||
		!strings.Contains(logged.String(), f.run.ID.String()) {
		t.Errorf("the log holds neither the panic nor the run replayed:\n%s", logged.String())
	}
}

// A replay that panics past its time cap failed, rather than reading as a try
// that ran over its time.
func TestAReplayThatPanicsPastItsCapFails(t *testing.T) {
	f := newReplayFixture(t)
	runner, err := agent.New(func(agent.Endpoint) (agent.ModelClient, error) {
		return panickingModel{value: "secret", late: true}, nil
	}, Patterns()...)
	if err != nil {
		t.Fatal(err)
	}
	f.replayer = NewReplayer(f.clients, teamRules{}, nil, nil, nil, runner, agent.Endpoint{}).
		WithLogger(slog.New(slog.NewJSONHandler(io.Discard, nil)))

	out, err := f.replayer.Replay(t.Context(), ReplayInput{
		Store: f.store, Objects: f.objects, Run: f.run, Limits: ReplayLimits{Time: 20 * time.Millisecond},
		Messages: []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: "find the customer"}}}},
	})

	if !errors.Is(err, runpanic.ErrPanicked) || out.Over != nil {
		t.Errorf("Replay() = over %v, %v; want runpanic.ErrPanicked and not over", out.Over, err)
	}
}

// A nil logger leaves the replayer's own, so a replay that panics still logs.
func TestAReplayerKeepsItsLoggerOverANilOne(t *testing.T) {
	if r := NewReplayer(nil, teamRules{}, nil, nil, nil, nil, agent.Endpoint{}).WithLogger(nil); r.logger == nil {
		t.Error("WithLogger(nil) left the replayer with no logger")
	}
}
