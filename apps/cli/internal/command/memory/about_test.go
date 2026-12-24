package memory

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

const (
	rajFinance = "11111111-1a2b-4c3d-8e4f-5a6b7c8d9e01"
	rajSales   = "11111111-1a2b-4c3d-8e4f-5a6b7c8d9e02"
	financeID  = "22222222-1a2b-4c3d-8e4f-5a6b7c8d9e01"
	salesID    = "22222222-1a2b-4c3d-8e4f-5a6b7c8d9e02"
	rajUser    = "33333333-1a2b-4c3d-8e4f-5a6b7c8d9e01"
	peoplePath = "/teams/" + teamID + "/chats/people"
)

// entry is someone in one chat, as the brain lists them; chat "" is one whose
// name is not read yet, and more changes the rest of it.
func entry(person, account, name, chatID, chat string, more map[string]any) map[string]any {
	e := map[string]any{
		"person_id": person, "account_id": account, "user_id": nil, "name": name, "title": "", "bot": false, "last_wrote_at": nil, "left": false,
		"chat_id": chatID, "chat": nil, "channel_id": agentID, "channel": "Acme Slack", "provider": "slack",
	}
	if chat != "" {
		e["chat"] = chat
	}
	for k, v := range more {
		e[k] = v
	}
	return e
}

// inChats answers as the brain does: those called name, or whose name holds q,
// in any case, or who are the one person is of, else everyone.
func inChats(entries ...map[string]any) map[string]clitest.Reply {
	return map[string]clitest.Reply{"GET /teams/{id}/chats/people": {Status: http.StatusOK, ByQuery: func(ask url.Values) string {
		found := []map[string]any{}
		who := slices.IndexFunc(entries, func(e map[string]any) bool { return e["person_id"] == ask.Get("person") })
		for _, e := range entries {
			name, _ := e["name"].(string)
			if ask.Has("name") && !strings.EqualFold(name, ask.Get("name")) || !strings.Contains(strings.ToLower(name), strings.ToLower(ask.Get("q"))) {
				continue
			}
			if ask.Has("person") && (who < 0 || e["account_id"] != entries[who]["account_id"] &&
				(e["user_id"] == nil || e["user_id"] != entries[who]["user_id"])) {
				continue
			}
			found = append(found, e)
		}
		body, _ := json.Marshal(map[string]any{"items": found})
		return string(body)
	}}}
}

func inFinance(more map[string]any) map[string]any {
	return entry(rajFinance, rajFinance, "Raj", financeID, "#finance", more)
}

func inSales(more map[string]any) map[string]any {
	return entry(rajSales, rajFinance, "Raj", salesID, "#sales", more)
}

// What is known of someone is listed with where it is used and whose word it
// is, by a name in any case.
func TestListAboutSomeone(t *testing.T) {
	r := inChats(inFinance(nil), inSales(nil), entry(sessionID, sessionID, "Raju", salesID, "#sales", nil))
	about := func(more string) string {
		return `{"id":"` + memoryID + `","scope":"about","text":"approves payouts","always":false,"ended":false,"status":"active","source":"run",
			"created_at":"2026-12-05T10:00:00Z","changed_at":"2026-12-05T10:00:00Z","about":{"person":"Raj","bot":false,"chat_id":"` + financeID + `",
			"channel_id":"` + agentID + `","channel":"Acme\u001b[2J Slack","provider":"slack",` + more + `}}`
	}
	r["GET /teams/{id}/memories"] = clitest.Reply{Status: http.StatusOK, Body: `{"items":[` + strings.Join([]string{
		about(`"chat":"#finance","said_by":"Priya","learned_by":"scout"`),
		about(`"chat":"#finance","said_by":"","learned_by":"scout"`),
		about(`"chat":null,"said_by":"Priya","learned_by":null`),
	}, ",") + `],"next_cursor":"abc"}`}
	script := clitest.Routes(t, routes(r))
	out, err := clitest.Execute(t, commands, "memory", "list", "acme", "--about", "@raj")
	if err != nil {
		t.Fatal(err)
	}
	if q := query(t, script, http.MethodGet, peoplePath); q.Get("name") != "@raj" || q.Has("person") || q.Has("q") {
		t.Errorf("looked up %v first, want the name as it was given", q)
	}
	if q := query(t, script, http.MethodGet, teamPath); q.Get("scope") != "about" || q.Get("about") != rajFinance {
		t.Errorf("list asked %v, want what is known of Raj", q)
	}
	for _, w := range []string{"approves payouts", "#finance", "learned by scout from Priya", "learned by scout  ", "a chat in Acme Slack", "written by Priya", "--about @raj"} {
		if !strings.Contains(out, w) {
			t.Errorf("the list has no %q:\n%s", w, out)
		}
	}
	if strings.Contains(out, "\x1b[2J") {
		t.Errorf("a channel's name cleared the screen:\n%q", out)
	}
}

// A line is written for one chat: the only one they are in, or the one named.
func TestAddAboutSomeoneIsForOneChat(t *testing.T) {
	left := map[string]any{"left": true}
	for name, c := range map[string]struct {
		in     []map[string]any
		args   []string
		person string
		where  string
	}{
		"the only one":              {[]map[string]any{inFinance(nil)}, nil, rajFinance, "#finance"},
		"by its name":               {[]map[string]any{inFinance(nil), inSales(nil)}, []string{"--chat", "#SALES"}, rajSales, "#sales"},
		"without the hash":          {[]map[string]any{inFinance(nil), inSales(nil)}, []string{"--chat", "sales"}, rajSales, "#sales"},
		"by its id":                 {[]map[string]any{inFinance(nil), inSales(map[string]any{"chat": nil})}, []string{"--chat", salesID}, rajSales, "a chat in Acme Slack"},
		"the one not left":          {[]map[string]any{inFinance(left), inSales(nil)}, nil, rajSales, "#sales"},
		"let in on two sides":       {[]map[string]any{inFinance(map[string]any{"user_id": rajUser}), entry(rajSales, rajSales, "Raj", salesID, "Family", map[string]any{"user_id": rajUser})}, []string{"--chat", "family"}, rajSales, "Family"},
		"let in under another name": {[]map[string]any{inFinance(map[string]any{"user_id": rajUser}), entry(rajSales, rajSales, "raj.k", salesID, "#sales", map[string]any{"user_id": rajUser})}, []string{"--chat", "sales"}, rajSales, "#sales"},
	} {
		t.Run(name, func(t *testing.T) {
			script := clitest.Routes(t, routes(inChats(c.in...)))
			out, err := clitest.Execute(t, commands, append([]string{"memory", "add", "acme", "--about", "Raj", "back on 4 January", "--until", "2027-01-04"}, c.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			body := sent(t, script, http.MethodPost, teamPath)
			if body["scope"] != "about" || body["person_id"] != c.person || body["text"] != "back on 4 January" || body["valid_until"] != "2027-01-04" {
				t.Errorf("sent %v, want it of %s", body, c.person)
			}
			if !strings.Contains(out, "Raj, for "+c.where+" alone; agents do not change it") {
				t.Errorf("it does not say where it is used:\n%s", out)
			}
		})
	}
}

// Whom or which chat a line is for is asked, never picked; nothing is written.
func TestAboutAsksRatherThanPicks(t *testing.T) {
	wrote := map[string]any{"last_wrote_at": "2026-12-17T09:00:00Z"}
	two := []map[string]any{inFinance(wrote), inSales(nil)}
	sam := entry(sessionID, sessionID, "sam", salesID, "", map[string]any{"title": "Support"})
	for name, c := range map[string]struct {
		in   []map[string]any
		args []string
		want []string
	}{
		"in two chats": {
			two,
			[]string{"add", "acme", "--about", "Raj", "x"},
			[]string{"Raj is in 2 chats", "--chat '#finance'   last wrote 2026-12-17", "--chat '#sales'"},
		},
		"in two, by another name in one": {
			[]map[string]any{
				entry(rajFinance, rajFinance, "raj.k", financeID, "#finance", map[string]any{"user_id": rajUser}),
				entry(rajSales, rajSales, "Raj", salesID, "#sales", map[string]any{"user_id": rajUser}),
			},
			[]string{"add", "acme", "--about", "Raj", "x"},
			[]string{"Raj is in 2 chats", "--chat '#finance'", "--chat '#sales'"},
		},
		"in no such chat": {
			two,
			[]string{"add", "acme", "--about", "Raj", "--chat", "#ops", "x"},
			[]string{`no chat called "#ops"`, "--chat '#finance'"},
		},
		"in two of one name": {
			[]map[string]any{inFinance(nil), inSales(map[string]any{"chat": "#Finance", "channel": "Beta Slack"})},
			[]string{"add", "acme", "--about", "Raj", "--chat", "finance", "x"},
			[]string{"2 chats called", "--chat " + financeID + "   #finance in Acme Slack", "--chat " + salesID + "   #Finance in Beta Slack"},
		},
		"in two, one name with a hash": {
			[]map[string]any{inFinance(nil), inSales(map[string]any{"chat": "Finance", "channel": "Beta Slack"})},
			[]string{"add", "acme", "--about", "Raj", "x"},
			[]string{"--chat " + financeID + "   #finance in Acme Slack", "--chat " + salesID + "   Finance in Beta Slack"},
		},
		"in one with no name": {
			[]map[string]any{inFinance(nil), inSales(map[string]any{"chat": nil})},
			[]string{"add", "acme", "--about", "Raj", "x"},
			[]string{"--chat " + salesID + "   a chat in Acme Slack"},
		},
		"gone from all": {
			[]map[string]any{inFinance(map[string]any{"left": true})},
			[]string{"add", "acme", "--about", "Raj", "x"},
			[]string{"has left every chat"},
		},
		"two people": {
			[]map[string]any{sam, entry(rajFinance, rajFinance, "Sam", financeID, "#finance", nil), entry(rajSales, rajFinance, "Sam", salesID, "#sales", nil)},
			[]string{"list", "acme", "--about", "Sam"},
			[]string{"2 people are called sam", "--about " + sessionID + "   sam (Support)   a chat in Acme Slack", "--about " + rajFinance + "   Sam   #finance, #sales"},
		},
		"someone like it": {
			[]map[string]any{inFinance(map[string]any{"name": "Raj Kumar"})},
			[]string{"list", "acme", "--about", "Raj"},
			[]string{`called "Raj"`, "--about " + rajFinance + "   Raj Kumar   #finance"},
		},
		"nobody":      {nil, []string{"list", "acme", "--about", "Zed"}, []string{`called "Zed"`, "once they write"}},
		"nobody's id": {nil, []string{"list", "acme", "--about", rajUser}, []string{"has that id"}},
	} {
		t.Run(name, func(t *testing.T) {
			script := clitest.Routes(t, routes(inChats(c.in...)))
			_, err := clitest.Execute(t, commands, append([]string{"memory"}, c.args...)...)
			for _, w := range c.want {
				if err == nil || !strings.Contains(err.Error(), w) {
					t.Errorf("err = %v\nwant it to say %q", err, w)
				}
			}
			nothingWritten(t, script)
			if slices.ContainsFunc(script.All(), func(e clitest.Exchange) bool { return e.Path == teamPath }) {
				t.Error("memories were read of someone not settled on")
			}
		})
	}
}

// An id is looked up as one, so a name that asked for ids can be answered.
func TestAboutTakesAnID(t *testing.T) {
	script := clitest.Routes(t, routes(inChats(inFinance(nil))))
	if _, err := clitest.Execute(t, commands, "memory", "list", "acme", "--about", rajFinance); err != nil {
		t.Fatal(err)
	}
	if q := query(t, script, http.MethodGet, peoplePath); q.Get("person") != rajFinance || q.Get("q") != "" {
		t.Errorf("looked up %v, want the one person", q)
	}
}

// A name that begins with an "@" is found by it, before one without; and the
// whole of a name is asked for, so a short one many names hold is found.
func TestAboutTakesANameAsItIsWritten(t *testing.T) {
	at := entry(rajSales, rajSales, "@raj", salesID, "#sales", nil)
	for ref, want := range map[string]string{"@raj": rajSales, "raj": rajFinance, "@RAJ": rajSales, "RAJ": rajFinance} {
		script := clitest.Routes(t, routes(inChats(inFinance(nil), at, entry(sessionID, sessionID, "Rajesh", salesID, "#sales", nil))))
		if _, err := clitest.Execute(t, commands, "memory", "list", "acme", "--about", ref); err != nil {
			t.Fatal(err)
		}
		if q := query(t, script, http.MethodGet, teamPath); q.Get("about") != want {
			t.Errorf("--about %q lists what is known of %s, want %s", ref, q.Get("about"), want)
		}
	}
}

func TestAboutIsRefusedBeforeAnythingIsAsked(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no one, in a list":  {[]string{"list", "acme", "--about", " "}, "--about names someone"},
		"no one, in an add":  {[]string{"add", "acme", "--about", "", "x"}, "--about names someone"},
		"a chat of nobody's": {[]string{"add", "acme", "--chat", "#finance", "x"}, "goes with --about"},
		"a chat of no name":  {[]string{"add", "acme", "--about", "Raj", "--chat", " ", "x"}, "--chat names one"},
		"always":             {[]string{"add", "acme", "--about", "Raj", "x", "--always"}, "takes no --always"},
		"with an agent":      {[]string{"list", "acme", "--about", "Raj", "--agent", "deployer"}, "none of the others can be"},
	} {
		t.Run(name, func(t *testing.T) {
			script := clitest.Routes(t, routes(inChats(inFinance(nil))))
			_, err := clitest.Execute(t, commands, append([]string{"memory"}, c.args...)...)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
			if n := len(script.All()); n != 0 {
				t.Errorf("%d requests were sent", n)
			}
		})
	}
	clitest.Routes(t, routes(map[string]clitest.Reply{"GET /teams/{id}/chats/people": {Status: http.StatusForbidden, Body: `{"error":"forbidden"}`}}))
	if _, err := clitest.Execute(t, commands, "memory", "list", "acme", "--about", "Raj"); err == nil || !strings.Contains(err.Error(), "session:read_all") {
		t.Errorf("err = %v, want the permission named", err)
	}
}
