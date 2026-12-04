package blueprints

import (
	"net/http"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

const (
	runID     = "11111111-2222-3333-4444-555555555555"
	sessionID = "66666666-7777-8888-9999-000000000000"
	aProposal = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	otherRun  = "99999999-2222-3333-4444-555555555555"
)

var buildCommands = []clitest.Build{NewBuild, NewProposals}

const said = `{"session_id":"` + sessionID + `","message_id":"` + otherRun + `","run_id":"` + runID + `"}`

const finishedBuilder = `{"id":"` + runID + `","session_id":"` + sessionID + `","agent":"builder","status":"succeeded",
  "input":"x","output":"I propose a triage agent.","input_tokens":1,"output_tokens":1,"created_at":"2026-11-11T10:00:00Z","depth":0,"hub":false,"builder":true,"delegates":[],"reply":null}`

const builderStream = "id: 1\nevent: step\ndata: {\"step\":1}\n\n" +
	"id: 2\nevent: finished\ndata: {\"status\":\"succeeded\"}\n\n" +
	"event: end\ndata: {\"status\":\"succeeded\"}\n\n"

const openProposal = `{"id":"` + aProposal + `","session_id":"` + sessionID + `","run_id":"` + runID + `",
  "summary":"A triage agent with the FAQ","state":"open","created_at":"2026-11-11T10:00:01Z",
  "plan":{"changes":[{"kind":"agent","name":"triage","action":"create"}],"refusals":[],"digest":"sha256:now"}}`

func buildRoutes(proposals string) map[string]clitest.Reply {
	return map[string]clitest.Reply{
		"POST /teams/{id}/sessions":                     {Status: http.StatusCreated, Body: said},
		"POST /teams/{id}/sessions/{sid}/messages":      {Status: http.StatusAccepted, Body: said},
		"GET /teams/{id}/runs/{runID}/events":           {Status: http.StatusOK, Body: builderStream},
		"GET /teams/{id}/runs/{runID}":                  {Status: http.StatusOK, Body: finishedBuilder},
		"GET /teams/{id}/proposals":                     {Status: http.StatusOK, Body: proposals},
		"GET /teams/{id}/proposals/{proposalID}":        {Status: http.StatusOK, Body: openProposal},
		"POST /teams/{id}/proposals/{proposalID}/apply": {Status: http.StatusOK, Body: `{"changes":[{"kind":"agent","name":"triage","action":"create","id":"` + otherRun + `"}]}`},
	}
}

func TestBuildAsksTheBuilderAndShowsItsProposal(t *testing.T) {
	script := clitest.Routes(t, buildRoutes(`{"items":[`+openProposal+`]}`))

	out, err := clitest.Execute(t, buildCommands, "build", teamID, "An agent that triages email.")
	if err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	start := script.All()[0]
	if start.Path != "/teams/"+teamID+"/sessions" || !strings.Contains(start.Body, `"builder":true`) ||
		!strings.Contains(start.Body, `"text":"An agent that triages email."`) {
		t.Errorf("started with %s %s, want a conversation with the builder", start.Path, start.Body)
	}
	for _, want := range []string{
		"I propose a triage agent.", "A triage agent with the FAQ", "triage", "create",
		"oa proposals apply " + teamID + " " + aProposal, "--session " + sessionID,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if n := script.Calls("POST", "/teams/"+teamID+"/proposals/"+aProposal+"/apply"); n != 0 {
		t.Errorf("build applied the proposal: %d calls", n)
	}
	for _, e := range script.All() {
		if e.Path == "/teams/"+teamID+"/proposals" && e.Query != "session="+sessionID {
			t.Errorf("proposals asked with %q, want this session's", e.Query)
		}
	}
}

// A run that asked a question proposed nothing; an older open proposal in the
// session is not this run's to show.
func TestBuildWithNoProposalSaysHowToAnswer(t *testing.T) {
	older := strings.Replace(openProposal, `"run_id":"`+runID, `"run_id":"`+otherRun, 1)
	clitest.Routes(t, buildRoutes(`{"items":[`+older+`]}`))

	out, err := clitest.Execute(t, buildCommands, "build", teamID, "An agent.")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(out, "No proposal yet") || strings.Contains(out, "oa proposals apply") {
		t.Errorf("output:\n%s\nwant no proposal and how to answer", out)
	}
}

func TestBuildCarriesOnASession(t *testing.T) {
	script := clitest.Routes(t, buildRoutes(`{"items":[]}`))
	if _, err := clitest.Execute(t, buildCommands, "build", teamID, "Sonnet.", "--session", sessionID); err != nil {
		t.Fatal(err)
	}
	sent := script.All()[0]
	if sent.Path != "/teams/"+teamID+"/sessions/"+sessionID+"/messages" || strings.Contains(sent.Body, `"builder"`) {
		t.Errorf("sent %s %s, want a message in the session, which is already the builder's", sent.Path, sent.Body)
	}
	if _, err := clitest.Execute(t, buildCommands, "build", teamID, "x", "--session", "nope"); err == nil {
		t.Error("a session that is not an id was taken")
	}
}

func TestApplyingAProposalShowsItsPlanAndSendsItsDigest(t *testing.T) {
	script := clitest.Routes(t, buildRoutes(`{"items":[]}`))

	out, err := clitest.Execute(t, buildCommands, "proposals", "apply", teamID, aProposal, "--yes")
	if err != nil {
		t.Fatalf("apply: %v\n%s", err, out)
	}
	applyPath := "/teams/" + teamID + "/proposals/" + aProposal + "/apply"
	var body string
	for _, e := range script.All() {
		if e.Path == applyPath {
			body = e.Body
		}
	}
	if body != `{"plan_digest":"sha256:now"}` {
		t.Errorf("apply body = %q, want the digest of the plan shown", body)
	}
	if !strings.Contains(out, "applied") || !strings.Contains(out, "1 created") {
		t.Errorf("output:\n%s\nwant what was applied", out)
	}
}

func TestAProposalNoLongerOpenIsNotApplied(t *testing.T) {
	routes := buildRoutes(`{"items":[]}`)
	routes["GET /teams/{id}/proposals/{proposalID}"] = clitest.Reply{
		Status: http.StatusOK,
		Body:   strings.Replace(openProposal, `"state":"open"`, `"state":"superseded"`, 1),
	}
	script := clitest.Routes(t, routes)

	_, err := clitest.Execute(t, buildCommands, "proposals", "apply", teamID, aProposal, "--yes")
	if err == nil || !strings.Contains(err.Error(), "superseded") {
		t.Errorf("err = %v, want it to say superseded", err)
	}
	if n := script.Calls("POST", "/teams/"+teamID+"/proposals/"+aProposal+"/apply"); n != 0 {
		t.Errorf("%d applies sent", n)
	}
}

func TestARefusedProposalIsShownAndNotApplied(t *testing.T) {
	routes := buildRoutes(`{"items":[]}`)
	routes["GET /teams/{id}/proposals/{proposalID}"] = clitest.Reply{Status: http.StatusOK, Body: strings.Replace(openProposal,
		`"refusals":[]`, `"refusals":[{"kind":"agent","name":"triage","message":"agent:write is needed"}]`, 1)}
	script := clitest.Routes(t, routes)

	out, err := clitest.Execute(t, buildCommands, "proposals", "apply", teamID, aProposal, "--yes")
	if err == nil || !strings.Contains(out, "agent:write is needed") {
		t.Errorf("err = %v, out:\n%s\nwant the refusal shown and an error", err, out)
	}
	if n := script.Calls("POST", "/teams/"+teamID+"/proposals/"+aProposal+"/apply"); n != 0 {
		t.Errorf("%d applies sent", n)
	}
}

func TestAnApplyThatLostARaceSaysSo(t *testing.T) {
	routes := buildRoutes(`{"items":[]}`)
	routes["POST /teams/{id}/proposals/{proposalID}/apply"] = clitest.Reply{
		Status: http.StatusConflict,
		Body:   "the proposal was applied or superseded meanwhile: nothing was applied", ContentType: "text/plain",
	}
	clitest.Routes(t, routes)

	_, err := clitest.Execute(t, buildCommands, "proposals", "apply", teamID, aProposal, "--yes")
	if err == nil || !strings.Contains(err.Error(), "meanwhile") {
		t.Errorf("err = %v, want the brain's sentence", err)
	}
}

func TestApplyAsksBeforeItWritesUnlessToldNot(t *testing.T) {
	script := clitest.Routes(t, buildRoutes(`{"items":[]}`))
	if _, err := clitest.Execute(t, buildCommands, "-o", "json", "proposals", "apply", teamID, aProposal); err == nil {
		t.Error("apply under json without --yes went ahead")
	}
	if len(script.All()) != 0 {
		t.Errorf("%d requests sent", len(script.All()))
	}
}

func TestProposalsAreListedAndReadByID(t *testing.T) {
	clitest.Routes(t, buildRoutes(`{"items":[`+openProposal+`]}`))
	out, err := clitest.Execute(t, buildCommands, "proposals", "list", teamID)
	if err != nil || !strings.Contains(out, "A triage agent with the FAQ") || !strings.Contains(out, aProposal) {
		t.Errorf("list: %v\n%s", err, out)
	}
	out, err = clitest.Execute(t, buildCommands, "proposals", "get", teamID, aProposal)
	if err != nil || !strings.Contains(out, "open") || !strings.Contains(out, "create") {
		t.Errorf("get: %v\n%s", err, out)
	}
	if _, err := clitest.Execute(t, buildCommands, "proposals", "get", teamID, "nope"); err == nil {
		t.Error("a proposal that is not an id was taken")
	}
}

// With no ask, oa build lists the conversations to carry on: one per session,
// from its newest builder run, and how to go on.
func TestBuildWithNoAskListsTheConversations(t *testing.T) {
	const other = "12121212-3434-5656-7878-909090909090"
	run := func(id, session, status, input, at string) string {
		return `{"id":"` + id + `","session_id":"` + session + `","agent":"builder","status":"` + status + `",
  "input":"` + input + `","input_tokens":1,"output_tokens":1,"created_at":"` + at + `","depth":0,"hub":false,"builder":true,"delegates":[],"reply":null}`
	}
	script := clitest.Routes(t, map[string]clitest.Reply{
		"GET /teams/{id}/runs": {Status: http.StatusOK, Body: `{"items":[` +
			run(runID, sessionID, "running", "Add a deploy agent\\u001b[2J", "2026-11-11T10:02:00Z") + "," +
			run(otherRun, sessionID, "succeeded", "Older turn", "2026-11-11T10:01:00Z") + "," +
			run(aProposal, other, "failed", "Billing agents", "2026-11-11T10:00:00Z") + `]}`},
	})

	out, err := clitest.Execute(t, buildCommands, "build", teamID)
	if err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	if q := script.All()[0].Query; !strings.Contains(q, "builder=true") {
		t.Errorf("query = %q, want builder runs only", q)
	}
	for _, want := range []string{sessionID, other, "Add a deploy agent", "Billing agents", "--session <session>"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Count(out, sessionID) != 1 || strings.Contains(out, "Older turn") {
		t.Errorf("a session is listed more than once:\n%s", out)
	}
	if strings.Contains(out, "\x1b[2J") {
		t.Errorf("an ask reached the terminal raw:\n%q", out)
	}
	if n := script.Calls(http.MethodPost, "/teams/{id}/runs"); n != 0 {
		t.Errorf("listing started %d runs", n)
	}
}

func TestBuildWithNoAskAndNoConversationsSaysHowToStart(t *testing.T) {
	clitest.Routes(t, map[string]clitest.Reply{"GET /teams/{id}/runs": {Status: http.StatusOK, Body: `{"items":[]}`}})

	out, err := clitest.Execute(t, buildCommands, "build", teamID)
	if err != nil || !strings.Contains(out, "No conversations with the builder yet") {
		t.Errorf("out %q, err %v", out, err)
	}
	jsonOut, err := clitest.Execute(t, buildCommands, "build", teamID, "-o", "json")
	if err != nil || strings.TrimSpace(jsonOut) != "[]" {
		t.Errorf("json = %q, err %v; want an empty array", jsonOut, err)
	}
}

// A message the builder will not answer is stored all the same; the command
// says why and follows nothing.
func TestBuildSaysWhyTheBuilderWillNotAnswer(t *testing.T) {
	routes := buildRoutes(`{"items":[]}`)
	routes["POST /teams/{id}/sessions"] = clitest.Reply{
		Status: http.StatusCreated,
		Body:   `{"session_id":"` + sessionID + `","message_id":"` + otherRun + `","unanswered":"the team has no model set, so its builder cannot run"}`,
	}
	script := clitest.Routes(t, routes)

	_, err := clitest.Execute(t, buildCommands, "build", teamID, "An agent.")
	if err == nil || !strings.Contains(err.Error(), "its builder cannot run") {
		t.Fatalf("err = %v, want the reason", err)
	}
	if n := len(script.All()); n != 1 {
		t.Errorf("made %d requests, want only the message", n)
	}
}

// The commands the builder's hints suggest name the team as a shell reads
// it back, in each case the builder can be in.
func TestTheBuildersHintsQuoteTheTeam(t *testing.T) {
	teams := `{"items":[{"id":"` + teamID + `","name":"ops (eu)","role":"admin"}]}`
	const answer = "oa build 'ops (eu)' '<your answer>' --session " + sessionID
	for _, tc := range []struct {
		name      string
		proposals string
		runs      string
		args      []string
		want      []string
	}{
		{
			"a proposal", `{"items":[` + openProposal + `]}`, `{"items":[]}`,
			[]string{"build", "ops (eu)", "An agent that triages email."},
			[]string{"Apply it: oa proposals apply 'ops (eu)' " + aProposal, "Change it: " + answer},
		},
		{
			"no proposal yet", `{"items":[]}`, `{"items":[]}`,
			[]string{"build", "ops (eu)", "An agent."},
			[]string{"No proposal yet. Answer with: " + answer},
		},
		{
			"conversations", `{"items":[]}`, `{"items":[` + finishedBuilder + `]}`,
			[]string{"build", "ops (eu)"},
			[]string{"Carry one on: oa build 'ops (eu)' '<your message>'"},
		},
		{
			"no conversations", `{"items":[]}`, `{"items":[]}`,
			[]string{"build", "ops (eu)"},
			[]string{"Start one: oa build 'ops (eu)' '<what you want>'"},
		},
		{
			"proposals listed", `{"items":[` + openProposal + `],"next_cursor":"abc"}`, `{"items":[]}`,
			[]string{"proposals", "list", "ops (eu)"},
			[]string{"oa proposals list 'ops (eu)'"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			routes := buildRoutes(tc.proposals)
			routes["GET /teams"] = clitest.Reply{Status: http.StatusOK, Body: teams}
			routes["GET /teams/{id}/runs"] = clitest.Reply{Status: http.StatusOK, Body: tc.runs}
			clitest.Routes(t, routes)
			out, err := clitest.Execute(t, buildCommands, tc.args...)
			for _, want := range tc.want {
				if err != nil || !strings.Contains(out, want) {
					t.Errorf("%v, want %q in:\n%s", err, want, out)
				}
			}
		})
	}
}
