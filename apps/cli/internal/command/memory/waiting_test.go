package memory

import (
	"net/http"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

const (
	mineID    = "3f9c21ab-7e58-4b0d-9a11-8d2c0e5b71c1"
	teamsID   = "c52a90de-7e58-4b0d-9a11-8d2c0e5b71c1"
	twinID    = "c52a90df-7e58-4b0d-9a11-8d2c0e5b71c1"
	waitPath  = minePath + "/waiting"
	learnPath = minePath + "/learning"
)

func waitRoutes(extra map[string]clitest.Reply) map[string]clitest.Reply {
	r := map[string]clitest.Reply{
		"GET /teams/{id}/me/memories/waiting": {Status: http.StatusOK, Body: `{"items":[
			{"id":"` + mineID + `","scope":"user","text":"Maya wants technical topics explained simply, with an example from the shop, and never with an abbreviation left unexplained.","seen":3,
			 "replaces":{"id":"` + memoryID + `","text":"Maya wants short answers."},"valid_until":"2020-01-31","last_said_at":"2026-12-29T09:00:00Z"},
			{"id":"` + teamsID + `","scope":"team","text":"A push removes the approval.","seen":1,"last_said_at":"2026-12-28T09:00:00Z"},
			{"id":"` + twinID + `","scope":"agent","agent":"deployer","text":"The deploy repo is infra-live.","seen":1,"last_said_at":"2026-12-28T09:00:00Z"}]}`},
		"POST /teams/{id}/me/memories/waiting/{rid}/keep":    {Status: http.StatusOK, Body: `{"status":"remembered","memory_id":"` + memoryID + `"}`},
		"POST /teams/{id}/me/memories/waiting/{rid}/decline": {Status: http.StatusNoContent},
		"GET /teams/{id}/me/memories/learning":               {Status: http.StatusOK, Body: `{"team":false,"mine":true}`},
		"PUT /teams/{id}/me/memories/learning":               {Status: http.StatusOK, Body: `{"team":true,"mine":false}`},
	}
	for k, v := range extra {
		r[k] = v
	}
	return routes(r)
}

func TestWhatWaitsSaysWhoseItWouldBeAndHowOften(t *testing.T) {
	clitest.Routes(t, waitRoutes(nil))
	out, err := clitest.Execute(t, commands, "memory", "waiting", "acme")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"3f9c21ab ", "you", "3 times", "the team", "once", "deployer", "replaces one", "ended 2020-01-31", "…"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// One named is shown whole, with what a yes would replace: nobody has to
// answer what they cannot read.
func TestOneSuggestionIsReadWhole(t *testing.T) {
	for _, ref := range []string{"3f9c", mineID} {
		clitest.Routes(t, waitRoutes(nil))
		out, err := clitest.Execute(t, commands, "memory", "waiting", "acme", ref)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{mineID, "never with an abbreviation left unexplained.", "Maya wants short answers.", "3 times", "ended 2020-01-31"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: output lacks %q:\n%s", ref, want, out)
			}
		}
	}
}

func TestNothingWaitingSaysWhereToLook(t *testing.T) {
	clitest.Routes(t, waitRoutes(map[string]clitest.Reply{
		"GET /teams/{id}/me/memories/waiting": {Status: http.StatusOK, Body: `{"items":[]}`},
	}))
	out, err := clitest.Execute(t, commands, "memory", "waiting", "acme")
	if err != nil || !strings.Contains(out, "nothing is waiting") || !strings.Contains(out, "oa memory learning acme") {
		t.Errorf("output = %q, %v; want it to say where to look", out, err)
	}
}

func TestASuggestionIsNamedByTheStartOfItsID(t *testing.T) {
	script := clitest.Routes(t, waitRoutes(nil))
	out, err := clitest.Execute(t, commands, "memory", "keep", "acme", "3f9c21ab", "Maya", "is new to databases.")
	if err != nil {
		t.Fatal(err)
	}
	if body := sent(t, script, "POST", waitPath+"/"+mineID+"/keep"); body["text"] != "Maya is new to databases." {
		t.Errorf("sent %v, want the new words", body)
	}
	if !strings.Contains(out, "kept") {
		t.Errorf("output = %q, want it to say kept", out)
	}
	if out, err = clitest.Execute(t, commands, "memory", "decline", "acme", "3f9c21ab"); err != nil || !strings.Contains(out, "declined") {
		t.Errorf("decline = %q, %v", out, err)
	}
}

// Kept as it was suggested, no words are sent: an empty text would be refused.
func TestKeepingAsItIsSendsNoText(t *testing.T) {
	script := clitest.Routes(t, waitRoutes(map[string]clitest.Reply{
		"POST /teams/{id}/me/memories/waiting/{rid}/keep": {Status: http.StatusOK, Body: `{"status":"shared"}`},
	}))
	out, err := clitest.Execute(t, commands, "memory", "keep", "acme", teamsID)
	if err != nil {
		t.Fatal(err)
	}
	if body := sent(t, script, "POST", waitPath+"/"+teamsID+"/keep"); len(body) != 0 {
		t.Errorf("sent %v, want nothing", body)
	}
	if !strings.Contains(out, "shared") || !strings.Contains(out, "Improvements") {
		t.Errorf("output = %q, want where it waits now", out)
	}
	for _, e := range script.All() {
		if e.Method == "GET" && e.Path == waitPath {
			t.Error("a whole id was looked up")
		}
	}
}

func TestAnIDThatNamesNoSuggestionOrTwoIsRefused(t *testing.T) {
	for ref, says := range map[string]string{
		"c52a90d":  "2 suggestions start with",
		"deadbeef": "answered or updated already, or was never yours",
		"Maya":     "is neither",
		"c5":       "is neither",
	} {
		script := clitest.Routes(t, waitRoutes(nil))
		_, err := clitest.Execute(t, commands, "memory", "decline", "acme", ref)
		if err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("decline %s = %v, want it to say %q", ref, err, says)
		}
		for _, e := range script.All() {
			if e.Method == "POST" {
				t.Errorf("decline %s was sent: %+v", ref, e)
			}
		}
	}
}

func TestLearningFromYourChats(t *testing.T) {
	script := clitest.Routes(t, waitRoutes(nil))
	out, err := clitest.Execute(t, commands, "memory", "learning", "acme")
	if err != nil || !strings.Contains(out, "none of yours is read") {
		t.Errorf("learning = %q, %v; want it to say the team's is off", out, err)
	}
	if out, err = clitest.Execute(t, commands, "memory", "learning", "acme", "off"); err != nil {
		t.Fatal(err)
	}
	if body := sent(t, script, "PUT", learnPath); body["mine"] != false {
		t.Errorf("sent %v, want mine false", body)
	}
	if !strings.Contains(out, "off") {
		t.Errorf("output = %q, want off", out)
	}
	if _, err := clitest.Execute(t, commands, "memory", "learning", "acme", "no"); err == nil {
		t.Error("a word that is neither on nor off was taken")
	}
}
