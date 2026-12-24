package people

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
	channelID = "3f9a41c2-7e58-4b0d-9a11-8d2c0e5b71c1"
	priyaID   = "9c4e1a2b-3d5f-4a6b-8c7d-1e2f3a4b5c6d"
	omarID    = "0f1e2d3c-4b5a-4968-8776-655443332211"
)

const oneTeam = `{"items":[{"id":"` + teamID + `","name":"acme","role":"admin"}]}`

const oneChannel = `{"items":[{"id":"` + channelID + `","team_id":"` + teamID + `","provider":"slack","name":"Acme Slack"}]}`

const twoPeople = `{
  "items": [
    {"user_id": "` + priyaID + `", "name": "Priya", "email": "priya@example.com", "role": "admin",
     "channel_user": false, "last_spoke_at": "2026-12-18T09:30:00Z",
     "accounts": [
       {"channel_id": "` + channelID + `", "channel_name": "Acme Slack", "provider": "slack", "sender_ref": "U0123"},
       {"channel_id": "51aa7c02-1b2c-4d3e-8f40-5a6b7c8d9e0f", "channel_name": "Support line", "provider": "whatsapp", "sender_ref": "+919800000000"}
     ]},
    {"user_id": "` + omarID + `", "name": "عمر\u200cرضا", "role": "guest", "channel_user": true, "accounts": []}
  ],
  "next_cursor": "eyJuIjoib21hciJ9"
}`

func routes(people clitest.Reply) map[string]clitest.Reply {
	return map[string]clitest.Reply{
		"GET /teams":               {Status: http.StatusOK, Body: oneTeam},
		"GET /teams/{id}/channels": {Status: http.StatusOK, Body: oneChannel},
		"GET /teams/{id}/people":   people,
	}
}

// peopleQuery is the query the list was asked with.
func peopleQuery(t *testing.T, script *clitest.Transcript) url.Values {
	t.Helper()
	for _, e := range script.All() {
		if e.Method == http.MethodGet && e.Path == "/teams/"+teamID+"/people" {
			q, err := url.ParseQuery(e.Query)
			if err != nil {
				t.Fatalf("query %q: %v", e.Query, err)
			}
			return q
		}
	}
	t.Fatal("the people were never asked for")
	return nil
}

// Each row is the person, their role, how they came in, every account and
// when they last spoke; one who never did says so, and the next page is
// offered with the same filters.
func TestPeopleListRendersEachPersonWithTheirAccounts(t *testing.T) {
	clitest.Routes(t, routes(clitest.Reply{Status: http.StatusOK, Body: twoPeople}))

	out, err := clitest.Execute(t, commands, "people", "list", "acme", "--kind", "channel")
	if err != nil {
		t.Fatalf("people list: %v\n%s", err, out)
	}
	for _, want := range []string{
		"Priya", "admin", "signin", "Acme Slack", `"U0123"`, "Support line", `"+919800000000"`, "2026-12-18 09:30 UTC", priyaID,
		"عمر\u200cرضا", "guest", "channel", "no accounts", "never spoke", omarID,
		"oa people list acme --kind channel --cursor",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the table is missing %q:\n%s", want, out)
		}
	}
}

// The filters reach the brain: the channel by its id, resolved from its
// name, the kind and the query trimmed.
func TestPeopleListSendsItsFilters(t *testing.T) {
	script := clitest.Routes(t, routes(clitest.Reply{Status: http.StatusOK, Body: `{"items": []}`}))

	out, err := clitest.Execute(t, commands, "people", "list", "acme",
		"--channel", "Acme Slack", "--kind", "signin", "--query", "  pri ")
	if err != nil {
		t.Fatalf("people list: %v\n%s", err, out)
	}
	q := peopleQuery(t, script)
	if q.Get("channel") != channelID || q.Get("kind") != "signin" || q.Get("q") != "pri" {
		t.Errorf("asked with %v, want channel %s, kind signin and q pri", q, channelID)
	}
	if !strings.Contains(out, "nobody") {
		t.Errorf("an empty list does not say so:\n%s", out)
	}
}

// The next page is offered with the channel it was narrowed to.
func TestPeopleListOffersTheNextPageOnTheSameChannel(t *testing.T) {
	clitest.Routes(t, routes(clitest.Reply{Status: http.StatusOK, Body: twoPeople}))

	out, err := clitest.Execute(t, commands, "people", "list", "acme", "--channel", " Acme Slack ")
	if err != nil {
		t.Fatalf("people list: %v\n%s", err, out)
	}
	if want := `oa people list acme --channel "Acme Slack" --cursor`; !strings.Contains(out, want) {
		t.Errorf("the next page is not offered as %q:\n%s", want, out)
	}
}

// An empty --channel is refused, not taken as everyone, and nothing is asked.
func TestPeopleListRefusesAnEmptyChannel(t *testing.T) {
	script := clitest.Routes(t, routes(clitest.Reply{Status: http.StatusOK, Body: twoPeople}))

	_, err := clitest.Execute(t, commands, "people", "list", "acme", "--channel", "  ")
	if err == nil || !strings.Contains(err.Error(), "--channel names a channel") {
		t.Fatalf("err = %v, want the empty channel refused", err)
	}
	if n := len(script.All()); n != 0 {
		t.Errorf("%d requests sent, want none", n)
	}
}

// A channel the team does not have is said so, and the people are never asked.
func TestPeopleListOnAnUnknownChannelSaysSo(t *testing.T) {
	script := clitest.Routes(t, routes(clitest.Reply{Status: http.StatusOK, Body: twoPeople}))

	_, err := clitest.Execute(t, commands, "people", "list", "acme", "--channel", "Nope")
	if err == nil || !strings.Contains(err.Error(), "Nope") {
		t.Fatalf("err = %v, want it to name the channel it could not find", err)
	}
	for _, e := range script.All() {
		if strings.HasSuffix(e.Path, "/people") {
			t.Errorf("the people were asked for on a channel that does not exist")
		}
	}
}

// A kind the brain does not know is refused before it is asked anything.
func TestPeopleListRefusesAnUnknownKind(t *testing.T) {
	script := clitest.Routes(t, routes(clitest.Reply{Status: http.StatusOK, Body: twoPeople}))

	_, err := clitest.Execute(t, commands, "people", "list", "acme", "--kind", "guest")
	if err == nil || !strings.Contains(err.Error(), "--kind is signin or channel") {
		t.Fatalf("err = %v, want the kind refused", err)
	}
	if n := len(script.All()); n != 0 {
		t.Errorf("%d requests sent, want none", n)
	}
}

// Without channel:read the refusal names it.
func TestPeopleListWithoutChannelReadSaysSo(t *testing.T) {
	clitest.Routes(t, routes(clitest.Reply{Status: http.StatusForbidden, Body: "forbidden", ContentType: "text/plain"}))

	_, err := clitest.Execute(t, commands, "people", "list", "acme")
	if err == nil || !strings.Contains(err.Error(), "channel:read") {
		t.Errorf("err = %v, want it to name channel:read", err)
	}
}

// -o json is the brain's page, every field kept.
func TestPeopleListAsJSONKeepsTheAccounts(t *testing.T) {
	clitest.Routes(t, routes(clitest.Reply{Status: http.StatusOK, Body: twoPeople}))

	out, err := clitest.Execute(t, commands, "people", "list", "acme", "-o", "json")
	if err != nil {
		t.Fatalf("people list -o json: %v\n%s", err, out)
	}
	var page struct {
		Items []struct {
			Name     string `json:"name"`
			Accounts []struct {
				SenderRef string `json:"sender_ref"`
			} `json:"accounts"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(page.Items) != 2 || len(page.Items[0].Accounts) != 2 || page.Items[0].Accounts[1].SenderRef != "+919800000000" {
		t.Errorf("page = %+v, want both people and Priya's two accounts", page)
	}
}
