package cli_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/blueprints"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/mcpservers"
)

const (
	slowTeam   = "6f1b8f4e-6d2a-4d1e-9a1e-2b8f4e6d2a4d"
	slowServer = "1c0e5b71-8d2c-4b0d-9a11-3f9a41c27e58"
	slowTeams  = `{"items":[{"id":"` + slowTeam + `","name":"platform","role":"admin"}]}`
	slowList   = `{"items":[{"id":"` + slowServer + `","team_id":"` + slowTeam + `","name":"linkedin",
  "command":["uvx","linkedin-api-mcp"],"env":{},"bare":false,
  "created_at":"2026-10-01T00:00:00Z","updated_at":"2026-10-01T00:00:00Z"}]}`
	slowTools = `{"items":[{"name":"search_people","description":"Search people","input_schema":{"type":"object"}}]}`

	// The timeouts the tests shorten to, and a reply slower than the
	// ordinary one and well inside the slow one, with room on each side
	// for a loaded runner under -race.
	testOrdinary = 500 * time.Millisecond
	testSlow     = 10 * time.Second
	testDelay    = 2 * time.Second
)

// A command server's first discovery waits for its sandbox room to start,
// longer than any other request takes. The other commands, and the lookups
// discover makes first, still give up at the ordinary timeout. Not parallel:
// it shortens both timeouts for the package.
func TestDiscoverWaitsForASlowRoomThatAnOrdinaryRequestWouldNot(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	slow := testDelay
	clitest.Routes(t, map[string]clitest.Reply{
		"GET /teams":                  {Status: http.StatusOK, Body: slowTeams},
		"GET /teams/{id}/mcp-servers": {Status: http.StatusOK, Body: slowList},
		"POST /teams/{id}/mcp-servers/{serverID}/discover": {Status: http.StatusOK, Body: slowTools, Delay: slow},
		"GET /teams/{id}/mcp-servers/{serverID}/tools":     {Status: http.StatusOK, Body: slowTools, Delay: slow},
	})
	commands := []clitest.Build{mcpservers.New}

	out, err := clitest.Execute(t, commands, "mcp-servers", "discover", "platform", "linkedin")
	if err != nil || !strings.Contains(out, "search_people") {
		t.Fatalf("discover gave up on a slow room: %v\n%s", err, out)
	}
	// The same wait on an ordinary command is past its timeout.
	_, err = clitest.Execute(t, commands, "mcp-servers", "tools", "platform", "linkedin")
	if !timedOut(err) {
		t.Fatalf("an ordinary command waited as long as discovery: %v", err)
	}
}

// Finding the server is an ordinary request: a brain slow to list servers is
// not given discovery's wait.
func TestDiscoverLooksTheServerUpWithTheOrdinaryTimeout(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	clitest.Routes(t, map[string]clitest.Reply{
		"GET /teams":                  {Status: http.StatusOK, Body: slowTeams},
		"GET /teams/{id}/mcp-servers": {Status: http.StatusOK, Body: slowList, Delay: testDelay},
		"POST /teams/{id}/mcp-servers/{serverID}/discover": {Status: http.StatusOK, Body: slowTools},
	})
	_, err := clitest.Execute(t, []clitest.Build{mcpservers.New}, "mcp-servers", "discover", "platform", "linkedin")
	if !timedOut(err) {
		t.Fatalf("looking the server up waited as long as discovery: %v", err)
	}
}

func timedOut(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

const (
	applyTeam     = "8b0b1a52-3c1f-4c55-9a8e-6f4e3f1d2a10"
	applyProposal = "5e1f0c3a-2b4d-4e6f-8a9b-0c1d2e3f4a5b"
	applyPlan     = `{"changes":[{"kind":"mcp_server","name":"helpdesk","action":"create"}],"refusals":[],"digest":"sha256:shown"}`
	applyAnswer   = `{"changes":[{"kind":"mcp_server","name":"helpdesk","action":"create","id":"22222222-2222-2222-2222-222222222222"}],
  "discovered":[{"server":"helpdesk","tools":["create_ticket"]}]}`
	applyOpen = `{"id":"` + applyProposal + `","session_id":"` + slowServer + `","run_id":"` + slowServer + `",
  "summary":"A helpdesk server","state":"open","created_at":"2026-11-11T10:00:01Z","plan":` + applyPlan + `}`
)

func applyFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "team.yaml")
	if err := os.WriteFile(path, []byte("mcp_servers:\n  - name: helpdesk\n    url: https://helpdesk.example/mcp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// An apply's answer comes after the brain discovers the servers it wrote, a
// room's start included, so apply waits as discover does; the plan before
// it is an ordinary request and gives up at the ordinary timeout. Not
// parallel: it shortens both timeouts for the package.
func TestApplyWaitsForTheDiscoveryItStartsButNotForItsPlan(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	clitest.Routes(t, map[string]clitest.Reply{
		"POST /teams/{id}/blueprints/plan":  {Status: http.StatusOK, Body: applyPlan},
		"POST /teams/{id}/blueprints/apply": {Status: http.StatusOK, Body: applyAnswer, Delay: testDelay},
	})
	commands := []clitest.Build{blueprints.NewApply}
	out, err := clitest.Execute(t, commands, "apply", applyTeam, "-f", applyFile(t), "--yes")
	if err != nil || !strings.Contains(out, "discovered helpdesk") {
		t.Fatalf("apply gave up on its discovery: %v\n%s", err, out)
	}

	clitest.Routes(t, map[string]clitest.Reply{
		"POST /teams/{id}/blueprints/plan":  {Status: http.StatusOK, Body: applyPlan, Delay: testDelay},
		"POST /teams/{id}/blueprints/apply": {Status: http.StatusOK, Body: applyAnswer},
	})
	if _, err := clitest.Execute(t, commands, "apply", applyTeam, "-f", applyFile(t), "--yes"); !timedOut(err) {
		t.Fatalf("the plan waited as long as the apply: %v", err)
	}
}

// Applying a proposal waits as an apply does; reading it first does not.
func TestApplyingAProposalWaitsForTheDiscoveryItStarts(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	clitest.Routes(t, map[string]clitest.Reply{
		"GET /teams/{id}/proposals/{proposalID}":        {Status: http.StatusOK, Body: applyOpen},
		"POST /teams/{id}/proposals/{proposalID}/apply": {Status: http.StatusOK, Body: applyAnswer, Delay: testDelay},
	})
	commands := []clitest.Build{blueprints.NewProposals}
	out, err := clitest.Execute(t, commands, "proposals", "apply", applyTeam, applyProposal, "--yes")
	if err != nil || !strings.Contains(out, "discovered helpdesk") {
		t.Fatalf("applying a proposal gave up on its discovery: %v\n%s", err, out)
	}

	clitest.Routes(t, map[string]clitest.Reply{
		"GET /teams/{id}/proposals/{proposalID}":        {Status: http.StatusOK, Body: applyOpen, Delay: testDelay},
		"POST /teams/{id}/proposals/{proposalID}/apply": {Status: http.StatusOK, Body: applyAnswer},
	})
	if _, err := clitest.Execute(t, commands, "proposals", "apply", applyTeam, applyProposal, "--yes"); !timedOut(err) {
		t.Fatalf("reading the proposal waited as long as applying it: %v", err)
	}
}

const applyNotInTime = `{"changes":[{"kind":"mcp_server","name":"helpdesk","action":"create","id":"22222222-2222-2222-2222-222222222222"}],
  "discovered":[{"server":"helpdesk","tools":[],"error":"it was not discovered in time; discover it again"}]}`

// A server the apply ran out of time for has nothing to fix: apply says so
// once, tells the person what to run, and still succeeds. Under -o json the
// brain's error is in the document as it came.
func TestAServerNotDiscoveredInTimeIsToldToDiscoverItAgain(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	clitest.Routes(t, map[string]clitest.Reply{
		"POST /teams/{id}/blueprints/plan":  {Status: http.StatusOK, Body: applyPlan},
		"POST /teams/{id}/blueprints/apply": {Status: http.StatusOK, Body: applyNotInTime},
	})
	commands := []clitest.Build{blueprints.NewApply}

	out, err := clitest.Execute(t, commands, "apply", applyTeam, "-f", applyFile(t), "--yes")
	if err != nil {
		t.Fatalf("apply: %v\n%s", err, out)
	}
	for _, want := range []string{"not discovered in time helpdesk", "Run: oa mcp-servers discover " + applyTeam + " helpdesk", "oa waits up to 5 minutes."} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Once that is fixed") || strings.Contains(out, "discover it again") {
		t.Errorf("a server with nothing wrong was told to fix it, or told twice:\n%s", out)
	}

	out, err = clitest.Execute(t, commands, "apply", applyTeam, "-f", applyFile(t), "--yes", "-o", "json")
	if err != nil || !strings.Contains(out, `"error": "it was not discovered in time; discover it again"`) {
		t.Errorf("json: %v\n%s", err, out)
	}
}

// oa giving up on an apply does not stop the brain writing it: the error says
// the apply may have been written, and how to find out. Not parallel.
func TestAnApplyOaStoppedWaitingForMayHaveBeenWritten(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testOrdinary)
	clitest.Routes(t, map[string]clitest.Reply{
		"POST /teams/{id}/blueprints/plan":              {Status: http.StatusOK, Body: applyPlan},
		"POST /teams/{id}/blueprints/apply":             {Status: http.StatusOK, Body: applyAnswer, Delay: testDelay},
		"GET /teams/{id}/proposals/{proposalID}":        {Status: http.StatusOK, Body: applyOpen},
		"POST /teams/{id}/proposals/{proposalID}/apply": {Status: http.StatusOK, Body: applyAnswer, Delay: testDelay},
	})

	_, err := clitest.Execute(t, []clitest.Build{blueprints.NewApply}, "apply", applyTeam, "-f", applyFile(t), "--yes")
	if !timedOut(err) || !strings.Contains(err.Error(), "its answer did not come; oa plan "+applyTeam) {
		t.Errorf("apply: %v", err)
	}
	_, err = clitest.Execute(t, []clitest.Build{blueprints.NewProposals}, "proposals", "apply", applyTeam, applyProposal, "--yes")
	if !timedOut(err) || !strings.Contains(err.Error(), "its answer did not come; oa proposals get "+applyTeam+" "+applyProposal) {
		t.Errorf("proposals apply: %v", err)
	}
}

// Both applies' help says they discover and wait, not that discovery is the
// person's to run.
func TestTheAppliesHelpSaysTheyWaitForDiscovery(t *testing.T) {
	for _, args := range [][]string{{"apply", "--help"}, {"proposals", "apply", "--help"}} {
		out, err := clitest.Execute(t, []clitest.Build{blueprints.NewApply, blueprints.NewProposals}, args...)
		if err != nil || !strings.Contains(out, "waits up to 5 minutes") || strings.Contains(out, "are not discovered") {
			t.Errorf("%v: %v\n%s", args, err, out)
		}
	}
}

// Applying a proposal says a server not discovered in time as apply does.
func TestAProposalsServerNotDiscoveredInTimeIsToldToDiscoverItAgain(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	clitest.Routes(t, map[string]clitest.Reply{
		"GET /teams/{id}/proposals/{proposalID}":        {Status: http.StatusOK, Body: applyOpen},
		"POST /teams/{id}/proposals/{proposalID}/apply": {Status: http.StatusOK, Body: applyNotInTime},
	})
	out, err := clitest.Execute(t, []clitest.Build{blueprints.NewProposals}, "proposals", "apply", applyTeam, applyProposal, "--yes")
	if err != nil || !strings.Contains(out, "not discovered in time helpdesk") ||
		!strings.Contains(out, "Run: oa mcp-servers discover "+applyTeam+" helpdesk") || strings.Contains(out, "Once that is fixed") {
		t.Errorf("%v\n%s", err, out)
	}
}

// Every reason that ends "; discover it again" needs nothing fixed, so it is
// told to run discover, said once; a reason that needs fixing still says so.
func TestOnlyAReasonToFixIsToldToFixIt(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	clitest.Routes(t, map[string]clitest.Reply{
		"POST /teams/{id}/blueprints/plan": {Status: http.StatusOK, Body: applyPlan},
		"POST /teams/{id}/blueprints/apply": {Status: http.StatusOK, Body: `{"changes":[],"discovered":[
  {"server":"notes","tools":[],"error":"the server changed while it was being discovered; discover it again"},
  {"server":"crm","tools":[],"error":"auth_secret_ref names a secret that is not in the secret store, or is empty"}]}`},
	})
	out, err := clitest.Execute(t, []clitest.Build{blueprints.NewApply}, "apply", applyTeam, "-f", applyFile(t), "--yes")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"not discovered notes: the server changed while it was being discovered\n",
		"Run: oa mcp-servers discover " + applyTeam + " notes",
		"Once that is fixed: oa mcp-servers discover " + applyTeam + " crm",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "discover it again") {
		t.Errorf("the reason was said twice:\n%s", out)
	}
}

// Ctrl-C during the wait does not stop the brain writing: it is said as an
// apply that may have been written. Not parallel.
func TestAnInterruptedApplyMayHaveBeenWritten(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	clitest.Routes(t, map[string]clitest.Reply{
		"POST /teams/{id}/blueprints/plan":  {Status: http.StatusOK, Body: applyPlan},
		"POST /teams/{id}/blueprints/apply": {Status: http.StatusOK, Body: applyAnswer, Delay: testDelay},
	})
	// Cancelled, as main cancels on SIGINT: not a deadline, which is a
	// timeout already.
	ctx, cancel := context.WithCancel(t.Context())
	defer time.AfterFunc(testDelay/2, cancel).Stop()
	_, err := clitest.ExecuteContext(ctx, t, []clitest.Build{blueprints.NewApply}, "apply", applyTeam, "-f", applyFile(t), "--yes")
	if err == nil || !strings.Contains(err.Error(), maybeWritten) {
		t.Errorf("interrupted: %v", err)
	}
}

// A blueprint from stdin cannot be read again, so the hint asks for the same
// one rather than -f -. Not parallel.
func TestAnApplyFromStdinIsToldToPlanTheSameBlueprint(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testOrdinary)
	clitest.Routes(t, map[string]clitest.Reply{
		"POST /teams/{id}/blueprints/plan":  {Status: http.StatusOK, Body: applyPlan},
		"POST /teams/{id}/blueprints/apply": {Status: http.StatusOK, Body: applyAnswer, Delay: testDelay},
	})
	blueprint, err := os.ReadFile(applyFile(t))
	if err != nil {
		t.Fatal(err)
	}
	_, err = clitest.ExecuteWithStdin(t, []clitest.Build{blueprints.NewApply}, string(blueprint), "apply", applyTeam, "-f", "-", "--yes")
	if err == nil || !strings.Contains(err.Error(), "-f <the same blueprint> shows") || strings.Contains(err.Error(), "-f - ") {
		t.Errorf("stdin: %v", err)
	}
}

// maybeWritten is what a lost answer says of the apply.
const maybeWritten = "may have been written"

// lost is whether err says an apply may have been written, with hint, the
// command that finds out.
func lost(err error, hint string) bool {
	return err != nil && strings.Contains(err.Error(), maybeWritten) && strings.Contains(err.Error(), hint)
}

// wantLost fails unless err, from what, is a lost answer naming hint when
// wantIt, or an error that does not say an apply may have been written.
func wantLost(t *testing.T, what string, err error, wantIt bool, hint string) {
	t.Helper()
	switch {
	case err == nil:
		t.Errorf("%s: no error", what)
	case wantIt && !lost(err, hint):
		t.Errorf("%s: %v; want a lost answer naming %q", what, err, hint)
	case !wantIt && strings.Contains(err.Error(), maybeWritten):
		t.Errorf("%s: %v; want it said as it came", what, err)
	}
}

// A proxy in front of the brain giving up (502, 503, 504) is a lost answer,
// not a refusal: said as an apply that may have been written, on both
// applies. A 500 is the brain's own answer, and says nothing was written.
// Not parallel.
func TestAProxyGivingUpIsALostAnswer(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	for _, tc := range []struct {
		status    int
		lostReply bool
	}{
		{http.StatusBadGateway, true},
		{http.StatusServiceUnavailable, true},
		{http.StatusGatewayTimeout, true},
		{http.StatusInternalServerError, false},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			clitest.Routes(t, map[string]clitest.Reply{
				"POST /teams/{id}/blueprints/plan":              {Status: http.StatusOK, Body: applyPlan},
				"POST /teams/{id}/blueprints/apply":             {Status: tc.status, Body: "<html>gateway</html>"},
				"GET /teams/{id}/proposals/{proposalID}":        {Status: http.StatusOK, Body: applyOpen},
				"POST /teams/{id}/proposals/{proposalID}/apply": {Status: tc.status, Body: "<html>gateway</html>"},
			})
			_, err := clitest.Execute(t, []clitest.Build{blueprints.NewApply}, "apply", applyTeam, "-f", applyFile(t), "--yes")
			wantLost(t, "apply", err, tc.lostReply, "oa plan "+applyTeam)
			_, err = clitest.Execute(t, []clitest.Build{blueprints.NewProposals}, "proposals", "apply", applyTeam, applyProposal, "--yes")
			wantLost(t, "proposals apply", err, tc.lostReply, "oa proposals get "+applyTeam)
		})
	}
}

// A team and a server whose names a shell would split are quoted in every
// command oa suggests, so the suggestion runs as written. Not parallel.
func TestATeamNameIsQuotedInTheCommandsSuggested(t *testing.T) {
	const teams = `{"items":[{"id":"` + applyTeam + `","name":"ops (eu)","role":"admin"}]}`
	t.Run("a server not discovered", func(t *testing.T) {
		cli.SetTimeouts(t, testOrdinary, testSlow)
		clitest.Routes(t, map[string]clitest.Reply{
			"GET /teams":                       {Status: http.StatusOK, Body: teams},
			"POST /teams/{id}/blueprints/plan": {Status: http.StatusOK, Body: applyPlan},
			"POST /teams/{id}/blueprints/apply": {Status: http.StatusOK, Body: `{"changes":[],"discovered":[
  {"server":"ops db","tools":[],"error":"it was not discovered in time; discover it again"}]}`},
		})
		out, err := clitest.Execute(t, []clitest.Build{blueprints.NewApply}, "apply", "ops (eu)", "-f", applyFile(t), "--yes")
		if err != nil || !strings.Contains(out, "Run: oa mcp-servers discover 'ops (eu)' 'ops db'") {
			t.Errorf("%v\n%s", err, out)
		}
	})
	t.Run("an apply's lost answer", func(t *testing.T) {
		cli.SetTimeouts(t, testOrdinary, testSlow)
		clitest.Routes(t, map[string]clitest.Reply{
			"GET /teams":                        {Status: http.StatusOK, Body: teams},
			"POST /teams/{id}/blueprints/plan":  {Status: http.StatusOK, Body: applyPlan},
			"POST /teams/{id}/blueprints/apply": {Status: http.StatusGatewayTimeout, Body: "gateway"},
		})
		_, err := clitest.Execute(t, []clitest.Build{blueprints.NewApply}, "apply", "ops (eu)", "-f", applyFile(t), "--yes")
		if !lost(err, "oa plan 'ops (eu)' -f ") || !lost(err, "oa mcp-servers discover 'ops (eu)' <server>") {
			t.Errorf("%v", err)
		}
	})
	t.Run("a proposal's lost answer", func(t *testing.T) {
		cli.SetTimeouts(t, testOrdinary, testSlow)
		clitest.Routes(t, map[string]clitest.Reply{
			"GET /teams":                                    {Status: http.StatusOK, Body: teams},
			"GET /teams/{id}/proposals/{proposalID}":        {Status: http.StatusOK, Body: applyOpen},
			"POST /teams/{id}/proposals/{proposalID}/apply": {Status: http.StatusGatewayTimeout, Body: "gateway"},
		})
		_, err := clitest.Execute(t, []clitest.Build{blueprints.NewProposals}, "proposals", "apply", "ops (eu)", applyProposal, "--yes")
		if !lost(err, "oa proposals get 'ops (eu)' "+applyProposal) {
			t.Errorf("%v", err)
		}
	})
}

// Under -o json, applying a proposal prints the brain's reason as it came.
func TestAProposalsReasonIsInItsJSON(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	clitest.Routes(t, map[string]clitest.Reply{
		"GET /teams/{id}/proposals/{proposalID}":        {Status: http.StatusOK, Body: applyOpen},
		"POST /teams/{id}/proposals/{proposalID}/apply": {Status: http.StatusOK, Body: applyNotInTime},
	})
	out, err := clitest.Execute(t, []clitest.Build{blueprints.NewProposals}, "proposals", "apply", applyTeam, applyProposal, "--yes", "-o", "json")
	if err != nil || !strings.Contains(out, `"error": "it was not discovered in time; discover it again"`) || strings.Contains(out, "Run:") {
		t.Errorf("%v\n%s", err, out)
	}
}

// The note before the wait is for an apply that writes MCP servers, said to
// a person, by both applies: not for one that writes only skills, and not
// under -o json.
func TestTheNoteIsOnlyForAnApplyThatDiscovers(t *testing.T) {
	cli.SetTimeouts(t, testOrdinary, testSlow)
	const skillsOnly = `{"changes":[{"kind":"skill","name":"faq","action":"create"}],"refusals":[],"digest":"sha256:shown"}`
	clitest.Routes(t, map[string]clitest.Reply{
		"POST /teams/{id}/blueprints/plan":  {Status: http.StatusOK, Body: skillsOnly},
		"POST /teams/{id}/blueprints/apply": {Status: http.StatusOK, Body: `{"changes":[],"discovered":[]}`},
	})
	if out, err := clitest.Execute(t, []clitest.Build{blueprints.NewApply}, "apply", applyTeam, "-f", applyFile(t), "--yes"); err != nil ||
		strings.Contains(out, "Applying.") {
		t.Errorf("skills only: %v\n%s", err, out)
	}

	clitest.Routes(t, map[string]clitest.Reply{
		"POST /teams/{id}/blueprints/plan":  {Status: http.StatusOK, Body: applyPlan},
		"POST /teams/{id}/blueprints/apply": {Status: http.StatusOK, Body: applyAnswer},
	})
	if out, err := clitest.Execute(t, []clitest.Build{blueprints.NewApply}, "apply", applyTeam, "-f", applyFile(t), "--yes", "-o", "json"); err != nil ||
		strings.Contains(out, "Applying.") {
		t.Errorf("json: %v\n%s", err, out)
	}
	clitest.Routes(t, map[string]clitest.Reply{
		"GET /teams/{id}/proposals/{proposalID}":        {Status: http.StatusOK, Body: applyOpen},
		"POST /teams/{id}/proposals/{proposalID}/apply": {Status: http.StatusOK, Body: applyAnswer},
	})
	if out, err := clitest.Execute(t, []clitest.Build{blueprints.NewProposals}, "proposals", "apply", applyTeam, applyProposal, "--yes"); err != nil ||
		!strings.Contains(out, "Applying.") {
		t.Errorf("proposals apply: %v\n%s", err, out)
	}
}
