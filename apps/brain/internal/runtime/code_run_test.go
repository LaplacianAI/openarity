package runtime

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/codebox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

var (
	testSandboxOnce sync.Once
	testSandbox     *codebox.Pool
	testSandboxErr  error
)

// codeSandbox is one code sandbox for the package's tests, its children this
// test binary, as a worker's are the brain's.
func codeSandbox(t *testing.T) *codebox.Pool {
	t.Helper()
	testSandboxOnce.Do(func() {
		testSandbox, testSandboxErr = codebox.New(codebox.Config{
			Path: os.Args[0], Children: 1, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	})
	if testSandboxErr != nil {
		t.Fatalf("the code sandbox: %v", testSandboxErr)
	}
	return testSandbox
}

// inCodeMode turns the fixture's agent's code mode on, and gives its
// executor the sandbox, as cmd/brain does.
func (f *execFixture) inCodeMode(t *testing.T) {
	t.Helper()
	p := codeSandbox(t)
	f.mustExec(t, `UPDATE agents SET code = true WHERE id = $1`, f.agent)
	f.exec.builder.WithCode(p.Memory())
	f.exec.runner.WithCode(p)
}

func script(id, source string) turn {
	args, _ := json.Marshal(map[string]string{"source": source})
	return callTool(id, agent.RunCodeToolName, string(args))
}

// A run in code mode is offered run_code in place of its tools, runs its
// script in the sandbox, and records the script's calls under it.
func TestARunInCodeModeCallsItsToolsFromAScript(t *testing.T) {
	f := newExecFixture(t, newScripted(
		script("c1", `const a = await tools.fetch({}); const b = await tools.fetch({page: 2}); return [a, b]`),
		answer("fetched twice", 10, 5),
	))
	server := serve(t, "fetch")
	var id string
	if err := f.raw.QueryRow(t.Context(),
		`INSERT INTO mcp_servers (team_id, name, url, bare) VALUES ($1, 'web', $2, true) RETURNING id`,
		f.team, server.url).Scan(&id); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	f.mustExec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, 'fetch')`, id, f.team)
	f.mustExec(t, `INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id) VALUES ($1, $2, $3)`, f.agent, id, f.team)
	f.inCodeMode(t)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	var offered []string
	for _, tl := range f.model.requests()[0].Tools {
		offered = append(offered, tl.Name)
	}
	if !slices.Contains(offered, agent.RunCodeToolName) || slices.Contains(offered, "fetch") {
		t.Errorf("the model was offered %v: want run_code, and fetch only from a script", offered)
	}

	var nested []string
	var result toolResultPayload
	for _, e := range f.events(t) {
		switch e.Kind {
		case "tool_call":
			c := payload[toolCallPayload](t, e)
			if c.Parent == "c1" {
				nested = append(nested, c.ID+" "+c.Name)
			}
		case "tool_result":
			if r := payload[toolResultPayload](t, e); r.ID == "c1" {
				result = r
			}
		}
	}
	if !slices.Equal(nested, []string{"c1#1 fetch", "c1#2 fetch"}) {
		t.Errorf("the script's calls recorded = %v", nested)
	}
	var cell struct {
		Status string   `json:"status"`
		Value  []string `json:"value"`
	}
	if err := json.Unmarshal([]byte(result.Output), &cell); err != nil || cell.Status != "ok" ||
		!slices.Equal(cell.Value, []string{"fetch ran", "fetch ran"}) {
		t.Errorf("run_code's result = %q (%v)", result.Output, err)
	}
	var kept []string
	rows, err := f.raw.Query(t.Context(), `SELECT seq || ' ' || tool || ' ' || state FROM code_calls WHERE run_id = $1 ORDER BY seq`, f.run)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		kept = append(kept, k)
	}
	if !slices.Equal(kept, []string{"1 fetch done", "2 fetch done"}) {
		t.Errorf("the script's record = %v, want both calls done", kept)
	}
	server.waitClosed(t, 1)
}

// A call in a script that asks is the gate's refusal to the script; the run
// parks after the turn, and the approved call is made once and told, as a
// direct call's is.
func TestAScriptsCallThatAsksIsMadeOnceApproved(t *testing.T) {
	f, server, sam := gatedFixture(t, newScripted(
		script("c1", `try { await tools.mail__send({to: "billing@acme.example"}) } catch (e) { return e.message }`),
		answer(askedWords, 10, 5),
		answer("Sent.", 10, 5),
	))
	f.inCodeMode(t)

	f.mustExecute(t)
	req := f.request(t)
	if req.CallID != "c1#1" || req.Tool != "mail__send" {
		t.Errorf("the request is for %s %s, want the script's first call", req.CallID, req.Tool)
	}
	if got := f.row(t).Status; got != "waiting" {
		t.Fatalf("the run is %s, want waiting", got)
	}
	if n := server.calls.Load(); n != 0 {
		t.Fatalf("the gated call was made %d times before its answer", n)
	}
	if _, err := Decide(t.Context(), f.store, &resumes{}, Answer{
		ApprovalID: req.ID, TeamID: f.team, By: sam, Approve: true, Via: "dashboard", MaySelf: true,
	}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if n := server.calls.Load(); n != 1 {
		t.Errorf("the approved call was made %d times, want once", n)
	}
	calls := f.model.requests()
	if told := textOf(calls[len(calls)-1].Messages); !strings.Contains(told, "send ran") {
		t.Errorf("the model was not told what the approved call returned: %q", told)
	}
	// The call made after the wait is recorded under its script, as the one
	// that asked was.
	wantParents(t, f, "c1#1", "c1")
}

// wantParents checks every tool_call and tool_result of call id name parent.
func wantParents(t *testing.T, f *execFixture, id, parent string) {
	t.Helper()
	var seen int
	for _, e := range f.events(t) {
		switch e.Kind {
		case "tool_call":
			if c := payload[toolCallPayload](t, e); c.ID == id {
				seen++
				if c.Parent != parent {
					t.Errorf("tool_call %d of %s has parent %q, want %q", e.Seq, id, c.Parent, parent)
				}
			}
		case "tool_result":
			if r := payload[toolResultPayload](t, e); r.ID == id {
				seen++
				if r.Parent != parent {
					t.Errorf("tool_result %d of %s has parent %q, want %q", e.Seq, id, r.Parent, parent)
				}
			}
		}
	}
	if seen != 4 {
		t.Errorf("%s has %d call and result events, want the asking pair and the made pair", id, seen)
	}
}

// With approvals off, a script's write is made at once and nothing parks.
func TestAScriptsWriteWithApprovalsOffIsMade(t *testing.T) {
	f, server, _ := gatedFixture(t, newScripted(
		script("c1", `return await tools.mail__send({to: "billing@acme.example"})`),
		answer("Sent.", 10, 5),
	))
	if _, err := f.store.SetTeamApproval(t.Context(), db.SetTeamApprovalParams{
		TeamID: f.team, ApprovalMode: "off", ApprovalTtlMinutes: 60,
	}); err != nil {
		t.Fatalf("SetTeamApproval: %v", err)
	}
	f.inCodeMode(t)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if n := server.calls.Load(); n != 1 {
		t.Errorf("the write was made %d times, want once", n)
	}
}

// seeingScheduling hands a run schedule and watch tools that say, at each
// call, whether the run has read: what the real tools ask before a confirm.
type seeingScheduling struct {
	mu   sync.Mutex
	seen []bool
}

func (s *seeingScheduling) Tools(_ context.Context, r SchedulingRun) ([]agent.Tool, string, error) {
	out := s.StandIns()
	for i := range out {
		out[i].Invoke = func(context.Context, json.RawMessage) (string, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.seen = append(s.seen, r.ReadOutside())
			return "noted", nil
		}
	}
	return out, "", nil
}

func (*seeingScheduling) StandIns() []agent.Tool { return (&fakeScheduling{}).StandIns() }

// A script's own call marks nothing: a confirm it makes first is told the run
// has not read, and one it makes after a fetch is told it has, as the flag
// is set by the call the script made.
func TestAScriptMarksTheRunOnlyByWhatItCalls(t *testing.T) {
	f := newExecFixture(t, newScripted(
		script("c1", `const a = await tools.schedule({action: "confirm", ref: "a"}); await tools.fetch({});
			const b = await tools.schedule({action: "confirm", ref: "b"}); return [a, b]`),
		answer("done", 10, 5),
	))
	server := serve(t, "fetch")
	var id string
	f.mustScan(t, `INSERT INTO mcp_servers (team_id, name, url, bare) VALUES ($1, 'web', $2, true) RETURNING id`,
		[]any{f.team, server.url}, &id)
	f.mustExec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, 'fetch')`, id, f.team)
	f.mustExec(t, `INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id) VALUES ($1, $2, $3)`, f.agent, id, f.team)
	var user string
	f.mustScan(t, `INSERT INTO users (issuer, subject) VALUES ('dev', 'sam') RETURNING id`, nil, &user)
	f.mustExec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`, f.team, user)
	f.mustExec(t, `UPDATE runs SET user_id = $2 WHERE id = $1`, f.run, user)
	f.mustExec(t, `UPDATE agents SET schedule = true WHERE id = $1`, f.agent)
	s := &seeingScheduling{}
	f.exec.builder.WithScheduling(s)
	f.inCodeMode(t)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Equal(s.seen, []bool{false, true}) {
		t.Errorf("the confirms saw read = %v; want false before the fetch, true after", s.seen)
	}
}
