package memory

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

var commands = []clitest.Build{New}

const (
	teamID    = "6f1b8f4e-6d2a-4d1e-9a1e-2b8f4e6d2a4d"
	memoryID  = "3f9a41c2-7e58-4b0d-9a11-8d2c0e5b71c1"
	agentID   = "9a114b0d-7e58-4b0d-9a11-8d2c0e5b71c1"
	sessionID = "7d2e8c90-1a2b-4c3d-8e4f-5a6b7c8d9e0f"

	teamPath   = "/teams/" + teamID + "/memories"
	minePath   = "/teams/" + teamID + "/me/memories"
	memoryPath = teamPath + "/" + memoryID
)

const oneTeam = `{"items":[{"id":"` + teamID + `","name":"acme","role":"admin"}]}`

func memory(text string) string {
	t, _ := json.Marshal(text)
	return `{"id":"` + memoryID + `","scope":"team","text":` + string(t) + `,"always":true,"valid_until":"2026-12-31",
  "ended":false,"status":"active","source":"person","created_at":"2026-12-05T10:00:00Z","changed_at":"2026-12-05T10:00:00Z"}`
}

func routes(extra map[string]clitest.Reply) map[string]clitest.Reply {
	r := map[string]clitest.Reply{
		"GET /teams":                              {Status: http.StatusOK, Body: oneTeam},
		"GET /teams/{id}/agents":                  {Status: http.StatusOK, Body: `{"items":[{"id":"` + agentID + `","name":"deployer"}]}`},
		"GET /teams/{id}/memories":                {Status: http.StatusOK, Body: `{"items":[` + memory("Prod runs on GCP.") + `]}`},
		"POST /teams/{id}/memories":               {Status: http.StatusCreated, Body: memory("Prod runs on GCP.")},
		"GET /teams/{id}/memories/{mid}":          {Status: http.StatusOK, Body: memory("Prod runs on GCP.")},
		"PATCH /teams/{id}/memories/{mid}":        {Status: http.StatusOK, Body: memory("Prod runs on GKE.")},
		"DELETE /teams/{id}/memories/{mid}":       {Status: http.StatusNoContent},
		"POST /teams/{id}/memories/{mid}/restore": {Status: http.StatusOK, Body: memory("Prod runs on GCP.")},
		"GET /teams/{id}/memories/{mid}/history":  {Status: http.StatusOK, Body: `[` + memory("Prod runs on GKE.") + `,` + memory("Prod runs on GCP.") + `]`},
		"GET /teams/{id}/me/memories":             {Status: http.StatusOK, Body: `{"items":[]}`},
		"POST /teams/{id}/me/memories":            {Status: http.StatusCreated, Body: memory("I work in IST.")},
		"DELETE /teams/{id}/me/memories":          {Status: http.StatusOK, Body: `{"deleted":3}`},
		"PATCH /teams/{id}/me/memories/{mid}":     {Status: http.StatusOK, Body: memory("I work in CET.")},
		"DELETE /teams/{id}/me/memories/{mid}":    {Status: http.StatusNoContent},
	}
	for k, v := range extra {
		r[k] = v
	}
	return r
}

// sent is the body of the one request to method path, or fails.
func sent(t *testing.T, script *clitest.Transcript, method, path string) map[string]any {
	t.Helper()
	for _, e := range script.All() {
		if e.Method == method && e.Path == path {
			var body map[string]any
			if err := json.Unmarshal([]byte(e.Body), &body); err != nil {
				t.Fatalf("the %s body is not json: %v\n%s", method, err, e.Body)
			}
			return body
		}
	}
	t.Fatalf("no %s %s in %+v", method, path, script.All())
	return nil
}

// query is the query of the one request to method path, or fails.
func query(t *testing.T, script *clitest.Transcript, method, path string) url.Values {
	t.Helper()
	for _, e := range script.All() {
		if e.Method == method && e.Path == path {
			v, err := url.ParseQuery(e.Query)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
	}
	t.Fatalf("no %s %s in %+v", method, path, script.All())
	return nil
}

// nothingWritten fails when any request but a read reached the brain.
func nothingWritten(t *testing.T, script *clitest.Transcript) {
	t.Helper()
	for _, e := range script.All() {
		if e.Method != http.MethodGet {
			t.Errorf("a refused command still sent %s %s", e.Method, e.Path)
		}
	}
}

func TestEveryVerbIsRegistered(t *testing.T) {
	out, err := clitest.Execute(t, commands, "memory", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"list", "add", "get", "edit", "rm", "restore", "history", "forget"} {
		if !strings.Contains(out, "  "+verb+" ") {
			t.Errorf("memory --help does not name %q:\n%s", verb, out)
		}
	}
}

func TestListIsTheTeamsActiveMemoryUnlessToldOtherwise(t *testing.T) {
	script := clitest.Routes(t, routes(nil))
	out, err := clitest.Execute(t, commands, "memory", "list", "acme")
	if err != nil {
		t.Fatal(err)
	}
	q := query(t, script, http.MethodGet, teamPath)
	if q.Get("scope") != "team" || strings.Join(q["status"], ",") != "active" {
		t.Errorf("list asked %v, want the team's active memory", q)
	}
	for _, w := range []string{memoryID, "always", "Prod runs on GCP.", "until 2026-12-31"} {
		if !strings.Contains(out, w) {
			t.Errorf("the list has no %q:\n%s", w, out)
		}
	}
}

func TestListNamesItsOwnerAndStatuses(t *testing.T) {
	script := clitest.Routes(t, routes(nil))
	if _, err := clitest.Execute(t, commands, "memory", "list", "acme", "--agent", "deployer", "--dropped", "--query", "gcp"); err != nil {
		t.Fatal(err)
	}
	q := query(t, script, http.MethodGet, teamPath)
	if q.Get("scope") != "agent" || q.Get("agent") != agentID || q.Get("q") != "gcp" ||
		strings.Join(q["status"], ",") != "active,dropped,replaced" {
		t.Errorf("list asked %v, want the agent's, by id, every status, with the query", q)
	}

	script = clitest.Routes(t, routes(nil))
	if _, err := clitest.Execute(t, commands, "memory", "list", "acme", "--conversation", sessionID); err != nil {
		t.Fatal(err)
	}
	if q := query(t, script, http.MethodGet, teamPath); q.Get("scope") != "conversation" || q.Get("session") != sessionID {
		t.Errorf("list asked %v, want the conversation's", q)
	}
}

func TestListMineReadsOnlyYourOwn(t *testing.T) {
	script := clitest.Routes(t, routes(nil))
	out, err := clitest.Execute(t, commands, "memory", "list", "acme", "--mine")
	if err != nil {
		t.Fatal(err)
	}
	if script.Calls(http.MethodGet, minePath) != 1 || script.Calls(http.MethodGet, teamPath) != 0 {
		t.Errorf("list --mine went to %+v, want only /me/memories", script.All())
	}
	if !strings.Contains(out, "no memories") {
		t.Errorf("an empty list says nothing:\n%s", out)
	}
}

// What is known of you in chats is asked for at your own address, which takes
// no permission, and shows where each line is used and whose word it is.
func TestListAboutMeReadsWhatIsKnownOfYou(t *testing.T) {
	script := clitest.Routes(t, routes(map[string]clitest.Reply{"GET /teams/{id}/me/memories": {Status: http.StatusOK, Body: `{"items":[{
		"id":"` + memoryID + `","scope":"about","text":"approves payouts","always":false,"ended":false,"status":"active","source":"run",
		"created_at":"2026-12-12T10:00:00Z","changed_at":"2026-12-12T10:00:00Z",
		"about":{"person":"Raj","bot":false,"chat_id":"` + memoryID + `","chat":"#finance","channel_id":"` + memoryID + `","channel":"Acme","provider":"slack","said_by":"Priya","learned_by":"scout"}}],
		"next_cursor":"abc"}`}}))
	out, err := clitest.Execute(t, commands, "memory", "list", "acme", "--about-me")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{memoryID, "approves payouts", "#finance", "learned by scout from Priya", "oa memory list acme --about-me --cursor"} {
		if !strings.Contains(out, want) {
			t.Errorf("the list is missing %q:\n%s", want, out)
		}
	}
	if script.Calls(http.MethodGet, minePath) != 1 || script.Calls(http.MethodGet, teamPath) != 0 {
		t.Errorf("list --about-me went to %+v, want only /me/memories", script.All())
	}
	for _, e := range script.All() {
		if e.Path == minePath && e.Query != "scope=about" {
			t.Errorf("asked with %q, want scope=about", e.Query)
		}
	}
}

func TestARefusedCommandSendsNothing(t *testing.T) {
	for name, args := range map[string][]string{
		"dropped with mine":   {"list", "acme", "--mine", "--dropped"},
		"dropped about me":    {"list", "acme", "--about-me", "--dropped"},
		"about me and mine":   {"list", "acme", "--about-me", "--mine"},
		"two owners":          {"list", "acme", "--mine", "--agent", "deployer"},
		"not a date":          {"add", "acme", "Prod runs on GCP.", "--until", "31/12/2026"},
		"empty text":          {"add", "acme", "  "},
		"a conversation name": {"add", "acme", "--conversation", "standup", "Release 3.2."},
		"edit with nothing":   {"edit", "acme", memoryID},
		"until and no-until":  {"edit", "acme", memoryID, "--until", "2026-12-31", "--no-until"},
		"a memory not an id":  {"get", "acme", "prod"},
		"forget without mine": {"forget", "acme", "--yes"},
		"add always false":    {"add", "acme", "x", "--always", "false"},
		"edit always false":   {"edit", "acme", memoryID, "--always", "false"},
		"edit always TRUE":    {"edit", "acme", memoryID, "--always", "TRUE"},
		"edit mine always":    {"edit", "acme", memoryID, "--mine", "--always", "false"},
		"add until empty":     {"add", "acme", "x", "--until", ""},
		"edit always 0":       {"edit", "acme", memoryID, "--always", "0"},
		"until empty":         {"edit", "acme", memoryID, "--until", "", "--always=true"},
	} {
		t.Run(name, func(t *testing.T) {
			script := clitest.Routes(t, routes(nil))
			if _, err := clitest.Execute(t, commands, append([]string{"memory"}, args...)...); err == nil {
				t.Fatal("it was not refused")
			}
			nothingWritten(t, script)
		})
	}
}

func TestAddSendsItsOwnerAndFlags(t *testing.T) {
	script := clitest.Routes(t, routes(nil))
	out, err := clitest.Execute(t, commands, "memory", "add", "acme", "--agent", "deployer", "The deploy repo", "is infra-live.",
		"--always", "--until", "2026-12-31")
	if err != nil {
		t.Fatal(err)
	}
	body := sent(t, script, http.MethodPost, teamPath)
	want := `{"agent_id":"` + agentID + `","always":true,"scope":"agent","text":"The deploy repo is infra-live.","valid_until":"2026-12-31"}`
	if got, _ := json.Marshal(body); string(got) != want {
		t.Errorf("sent %s\nwant %s", got, want)
	}
	if !strings.Contains(out, "kept") {
		t.Errorf("add says nothing of what it did:\n%s", out)
	}

	script = clitest.Routes(t, routes(nil))
	if _, err := clitest.Execute(t, commands, "memory", "add", "acme", "Prod runs on GCP."); err != nil {
		t.Fatal(err)
	}
	if body := sent(t, script, http.MethodPost, teamPath); body["scope"] != "team" || body["agent_id"] != nil || body["session_id"] != nil {
		t.Errorf("no owner flag sent %v, want the team's", body)
	}
}

func TestAddMineGoesToYourOwn(t *testing.T) {
	script := clitest.Routes(t, routes(nil))
	if _, err := clitest.Execute(t, commands, "memory", "add", "acme", "--mine", "I work in IST."); err != nil {
		t.Fatal(err)
	}
	body := sent(t, script, http.MethodPost, minePath)
	if body["text"] != "I work in IST." || body["scope"] != nil {
		t.Errorf("sent %v to /me, want the text and no scope", body)
	}
	if script.Calls(http.MethodPost, teamPath) != 0 {
		t.Error("add --mine also wrote to the team's memories")
	}
}

// --no-until is the one field with three states: left out keeps the date,
// null clears it. The generated request drops a nil, so this is the guard.
func TestEditSendsOnlyWhatChangesAndNullClearsTheDate(t *testing.T) {
	script := clitest.Routes(t, routes(nil))
	if _, err := clitest.Execute(t, commands, "memory", "edit", "acme", memoryID, "--no-until", "--always=false"); err != nil {
		t.Fatal(err)
	}
	patches := 0
	for _, e := range script.All() {
		if e.Method != http.MethodPatch {
			continue
		}
		patches++
		if e.Path != memoryPath || e.Body != `{"always":false,"valid_until":null}` {
			t.Errorf("edit sent %s %s, want always false and valid_until null", e.Path, e.Body)
		}
	}
	if patches != 1 {
		t.Errorf("edit sent %d PATCHes, want exactly one", patches)
	}

	script = clitest.Routes(t, routes(nil))
	if _, err := clitest.Execute(t, commands, "memory", "edit", "acme", memoryID, "Prod runs on GKE."); err != nil {
		t.Fatal(err)
	}
	if body := sent(t, script, http.MethodPatch, memoryPath); len(body) != 1 || body["text"] != "Prod runs on GKE." {
		t.Errorf("a text-only edit sent %v, want the text alone", body)
	}
}

func TestEditAndRemoveMineUseYourOwnRoutes(t *testing.T) {
	script := clitest.Routes(t, routes(nil))
	if _, err := clitest.Execute(t, commands, "memory", "edit", "acme", memoryID, "--mine", "I work in CET."); err != nil {
		t.Fatal(err)
	}
	if script.Calls(http.MethodPatch, minePath+"/"+memoryID) != 1 || script.Calls(http.MethodPatch, memoryPath) != 0 {
		t.Errorf("edit --mine went to %+v", script.All())
	}

	script = clitest.Routes(t, routes(nil))
	out, err := clitest.Execute(t, commands, "memory", "rm", "acme", memoryID, "--mine")
	if err != nil {
		t.Fatal(err)
	}
	if script.Calls(http.MethodDelete, minePath+"/"+memoryID) != 1 || script.Calls(http.MethodDelete, memoryPath) != 0 {
		t.Errorf("rm --mine went to %+v", script.All())
	}
	if !strings.Contains(out, "deleted") {
		t.Errorf("rm --mine does not say it deleted:\n%s", out)
	}
}

// Whoever is in the team may delete their own, so a refusal names no
// permission to ask for; and forgetting everything says what it leaves.
func TestWhatIsYoursTakesNoPermissionAndSaysWhatStays(t *testing.T) {
	clitest.Routes(t, routes(map[string]clitest.Reply{
		"DELETE /teams/{id}/me/memories/{mid}": {Status: http.StatusForbidden, Body: `{"error":"forbidden"}`},
	}))
	_, err := clitest.Execute(t, commands, "memory", "rm", "acme", memoryID, "--mine")
	if err == nil || strings.Contains(err.Error(), "memory:write") {
		t.Errorf("err = %v, want a refusal that names no permission", err)
	}
	out, err := clitest.ExecuteWithStdin(t, commands, "no\n", "memory", "forget", "acme", "--mine")
	if err == nil || !strings.Contains(out, "in its chats stays") {
		t.Errorf("forget asked %q, %v; want it to say what stays", out, err)
	}
}

func TestRemoveDropsAndOnlyA204Counts(t *testing.T) {
	script := clitest.Routes(t, routes(nil))
	out, err := clitest.Execute(t, commands, "memory", "rm", "acme", memoryID)
	if err != nil {
		t.Fatal(err)
	}
	if script.Calls(http.MethodDelete, memoryPath) != 1 || !strings.Contains(out, "dropped") {
		t.Errorf("rm sent %+v and said %q", script.All(), out)
	}

	clitest.Routes(t, routes(map[string]clitest.Reply{
		"DELETE /teams/{id}/memories/{mid}": {Status: http.StatusOK, Body: `{}`},
	}))
	if out, err := clitest.Execute(t, commands, "memory", "rm", "acme", memoryID); err == nil {
		t.Errorf("a 200 was taken for a drop:\n%s", out)
	}
}

func TestARefusalNamesWhatEachOwnerNeeds(t *testing.T) {
	forbidden := clitest.Reply{Status: http.StatusForbidden, Body: `{"error":"forbidden"}`}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"the team's":          {[]string{"add", "acme", "Prod runs on GCP."}, "memory:write in that team"},
		"an agent's":          {[]string{"add", "acme", "--agent", "deployer", "Infra-live."}, "memory:write and agent:write"},
		"reading the team's":  {[]string{"list", "acme"}, "memory:read"},
		"a conversation add":  {[]string{"add", "acme", "--conversation", sessionID, "Release 3.2."}, "memory:write and session:read_all"},
		"a conversation read": {[]string{"list", "acme", "--conversation", sessionID}, "memory:read and session:read_all"},
		"an edit by id":       {[]string{"edit", "acme", memoryID, "x"}, "agent:write as well for an agent's"},
		"a drop by id":        {[]string{"rm", "acme", memoryID}, "agent:write as well for an agent's"},
		"your own edit":       {[]string{"edit", "acme", memoryID, "--mine", "x"}, "memory:write in that team"},
		"a get by id":         {[]string{"get", "acme", memoryID}, "session:read_all for a conversation's"},
	} {
		t.Run(name, func(t *testing.T) {
			clitest.Routes(t, routes(map[string]clitest.Reply{
				"POST /teams/{id}/memories":           forbidden,
				"GET /teams/{id}/memories":            forbidden,
				"PATCH /teams/{id}/memories/{mid}":    forbidden,
				"PATCH /teams/{id}/me/memories/{mid}": forbidden,
				"DELETE /teams/{id}/memories/{mid}":   forbidden,
				"GET /teams/{id}/memories/{mid}":      forbidden,
			}))
			_, err := clitest.Execute(t, commands, append([]string{"memory"}, c.args...)...)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to name %q", err, c.want)
			}
		})
	}
}

func TestForgetAsksForTheTeamsName(t *testing.T) {
	script := clitest.Routes(t, routes(nil))
	if _, err := clitest.ExecuteWithStdin(t, commands, "y\n", "memory", "forget", "acme", "--mine"); err == nil {
		t.Fatal("a y was taken for the team's name")
	}
	nothingWritten(t, script)

	script = clitest.Routes(t, routes(nil))
	out, err := clitest.ExecuteWithStdin(t, commands, "acme\n", "memory", "forget", "acme", "--mine")
	if err != nil {
		t.Fatal(err)
	}
	if script.Calls(http.MethodDelete, minePath) != 1 || !strings.Contains(out, "3 memories deleted") {
		t.Errorf("forget sent %+v and said %q", script.All(), out)
	}

	script = clitest.Routes(t, routes(nil))
	if _, err := clitest.Execute(t, commands, "memory", "forget", "acme", "--mine", "--yes"); err != nil {
		t.Fatal(err)
	}
	if script.Calls(http.MethodDelete, minePath) != 1 {
		t.Errorf("forget --yes sent %+v", script.All())
	}
}

func TestRestoreAndHistory(t *testing.T) {
	script := clitest.Routes(t, routes(nil))
	out, err := clitest.Execute(t, commands, "memory", "restore", "acme", memoryID)
	if err != nil {
		t.Fatal(err)
	}
	if script.Calls(http.MethodPost, memoryPath+"/restore") != 1 || !strings.Contains(out, "restored") {
		t.Errorf("restore sent %+v and said %q", script.All(), out)
	}

	clitest.Routes(t, routes(nil))
	out, err = clitest.Execute(t, commands, "memory", "history", "acme", memoryID)
	if err != nil {
		t.Fatal(err)
	}
	gke, gcp := strings.Index(out, "GKE"), strings.Index(out, "GCP")
	if gke < 0 || gcp < 0 || gke > gcp {
		t.Errorf("history is not newest first:\n%s", out)
	}
}

// Text a person wrote is quoted in a table and carried as it is in json and
// yaml; every format prints the list.
func TestEveryFormatAndAnEscapeOnlyQuotedInTheTable(t *testing.T) {
	evil := "Prod runs on GCP.\x1b[2J"
	for _, format := range []string{"table", "json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			clitest.Routes(t, routes(map[string]clitest.Reply{
				"GET /teams/{id}/memories": {Status: http.StatusOK, Body: `{"items":[` + memory(evil) + `]}`},
			}))
			out, err := clitest.Execute(t, commands, "memory", "list", "acme", "-o", format)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out, "\x1b[2J") {
				t.Errorf("a raw escape reached the %s output:\n%q", format, out)
			}
			if format == "json" {
				var page struct {
					Items []struct{ Text string } `json:"items"`
				}
				if err := json.Unmarshal([]byte(out), &page); err != nil || len(page.Items) != 1 || page.Items[0].Text != evil {
					t.Errorf("json = %q (%v), want the text as it arrived", out, err)
				}
			}
		})
	}
}

// The next page's command is one a shell runs as it reads: every word a
// person typed is quoted, and the page size is kept.
func TestTheNextPageIsAShellSafeCommand(t *testing.T) {
	clitest.Routes(t, routes(map[string]clitest.Reply{
		"GET /teams/{id}/memories": {Status: http.StatusOK, Body: `{"items":[` + memory("x") + `],"next_cursor":"abc"}`},
	}))
	out, err := clitest.Execute(t, commands, "memory", "list", "acme", "--agent", "deployer", "--query", "it's $HOME", "--limit", "5")
	if err != nil {
		t.Fatal(err)
	}
	want := `oa memory list acme --agent deployer --query 'it'\''s $HOME' --limit 5 --cursor abc`
	if !strings.Contains(out, want) {
		t.Errorf("the next page is not %s:\n%s", want, out)
	}
}

// A memory not found says where else it may be.
func TestANotFoundMemoryPointsAtMine(t *testing.T) {
	notFound := clitest.Reply{Status: http.StatusNotFound, Body: "memory not found\n", ContentType: "text/plain"}
	clitest.Routes(t, routes(map[string]clitest.Reply{
		"PATCH /teams/{id}/memories/{mid}":    notFound,
		"PATCH /teams/{id}/me/memories/{mid}": notFound,
	}))
	_, err := clitest.Execute(t, commands, "memory", "edit", "acme", memoryID, "x")
	if err == nil || !strings.Contains(err.Error(), "reached with --mine") {
		t.Errorf("err = %v, want it to point at --mine", err)
	}
	_, err = clitest.Execute(t, commands, "memory", "edit", "acme", memoryID, "--mine", "x")
	if err == nil || !strings.Contains(err.Error(), "only your own") {
		t.Errorf("err = %v, want it to say --mine reaches only your own", err)
	}
}

func TestForgetWithoutATerminalNeedsYes(t *testing.T) {
	script := clitest.Routes(t, routes(nil))
	_, err := clitest.ExecuteWithStdin(t, commands, "acme\n", "--non-interactive", "memory", "forget", "acme", "--mine")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("err = %v, want it to ask for --yes", err)
	}
	nothingWritten(t, script)
}

// A quoted text that holds a true or false word is the person's text, and
// kept; only a word of its own beside --always is taken for the flag's value.
func TestAQuotedTextWithABoolWordIsKept(t *testing.T) {
	script := clitest.Routes(t, routes(nil))
	if _, err := clitest.Execute(t, commands, "memory", "add", "acme", "The flag is false in prod.", "--always"); err != nil {
		t.Fatal(err)
	}
	if body := sent(t, script, http.MethodPost, teamPath); body["text"] != "The flag is false in prod." || body["always"] != true {
		t.Errorf("sent %v, want the quoted text kept and always", body)
	}
}

func TestRmHasNoDeleteAlias(t *testing.T) {
	out, err := clitest.Execute(t, commands, "memory", "rm", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Aliases:\n  rm, drop\n") {
		t.Errorf("rm's aliases are not rm and drop alone:\n%s", out)
	}
}
