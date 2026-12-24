package slack

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

func TestSlackSaysWhoIsInAChannel(t *testing.T) {
	t.Parallel()
	p := provider{}
	if got := p.ChatOf("C0FINANCE:1797964172.104279"); got != "C0FINANCE" {
		t.Errorf("ChatOf = %q", got)
	}
	creds := gateway.Credentials{KeyBotToken: "xoxb-1"}
	req, err := p.PeopleRequest(creds, "C0FINANCE")
	if err != nil || !strings.HasSuffix(req.URL, "/conversations.members") || string(req.Body) != "channel=C0FINANCE&limit=200" {
		t.Errorf("request = %s %s, %v", req.URL, req.Body, err)
	}
	if req.Accepted != nil {
		t.Error("a refusal is read by the poster, which cannot tell what the app lacks")
	}
	if _, err := p.PeopleRequest(creds, "../x"); err == nil {
		t.Error("asked about no channel")
	}
	got, everyone, err := p.People([]byte(`{"ok":true,"members":["U01","<!channel>","W02"],"response_metadata":{"next_cursor":""}}`))
	if err != nil || !everyone || !slices.Equal(got, []gateway.ChatPerson{{Ref: "U01"}, {Ref: "W02"}}) {
		t.Errorf("People = %+v, %t, %v", got, everyone, err)
	}
	if _, everyone, _ := p.People([]byte(`{"ok":true,"members":["U01"],"response_metadata":{"next_cursor":"x"}}`)); everyone {
		t.Error("a first page of more was taken for everyone")
	}
}

// A refusal for want of a scope says every one the app still lacks, whichever
// Slack asked for. An app that has them all asked of a group message.
func TestSlackSaysWhatTheAppLacks(t *testing.T) {
	t.Parallel()
	p := provider{}
	for name, tc := range map[string]struct {
		body  string
		lacks []string
		group bool
	}{
		"has none of them":    {`"error":"missing_scope","needed":"channels:read","provided":"chat:write,app_mentions:read"`, []string{"channels:read", "groups:read", "users:read"}, false},
		"has some":            {`"error":"missing_scope","needed":"groups:read","provided":"chat:write,channels:read"`, []string{"groups:read", "users:read"}, false},
		"says only the need":  {`"error":"missing_scope","needed":"users:read"`, []string{"users:read"}, false},
		"has them all":        {`"error":"missing_scope","needed":"channels:read,groups:read,mpim:read,im:read","provided":"channels:read, groups:read, users:read"`, nil, true},
		"needs something new": {`"error":"missing_scope","needed":"team:read","provided":"channels:read,groups:read,users:read"`, nil, false},
		"another refusal":     {`"error":"channel_not_found","provided":"chat:write"`, nil, false},
	} {
		body := []byte(`{"ok":false,` + tc.body + `}`)
		_, _, listed := p.People(body)
		_, who := p.Person(body)
		for _, err := range []error{listed, who} {
			var lacks *gateway.MissingScopes
			if err == nil || errors.As(err, &lacks) != (tc.lacks != nil) || lacks != nil && !slices.Equal(lacks.Scopes, tc.lacks) {
				t.Errorf("%s: %v, want it to lack %v", name, err, tc.lacks)
			}
			if errors.Is(err, gateway.ErrGroupMessage) != tc.group {
				t.Errorf("%s: %v, want a group message: %t", name, err, tc.group)
			}
		}
	}
}

func TestSlackSaysWhatAChannelIsCalled(t *testing.T) {
	t.Parallel()
	p := provider{}
	req, err := p.ChatNameRequest(gateway.Credentials{KeyBotToken: "xoxb-1"}, "C0FINANCE")
	if err != nil || !strings.HasSuffix(req.URL, "/conversations.info") || string(req.Body) != "channel=C0FINANCE" || req.Accepted != nil {
		t.Errorf("request = %s %s, %v", req.URL, req.Body, err)
	}
	for body, want := range map[string]string{
		`{"ok":true,"channel":{"name":"finance","is_member":true}}`:                "#finance",
		`{"ok":true,"channel":{"name":"old","is_archived":true}}`:                  "#old",
		`{"ok":true,"channel":{"name":"mpdm-raj--priya--scout-1","is_mpim":true}}`: gateway.GroupMessage,
		`{"ok":true,"channel":{}}`:                                                 "",
		`{"ok":false,"error":"missing_scope","needed":"channels:read"}`:            "",
	} {
		if got, err := p.ChatName([]byte(body)); got != want || (err == nil) != (want != "") {
			t.Errorf("ChatName(%s) = %q, %v; want %q", body, got, err, want)
		}
	}
}

func TestSlackSaysWhoSomeoneIs(t *testing.T) {
	t.Parallel()
	p := provider{}
	req, err := p.PersonRequest(gateway.Credentials{KeyBotToken: "xoxb-1"}, "U01")
	if err != nil || !strings.HasSuffix(req.URL, "/users.info") || string(req.Body) != "user=U01" || req.Accepted != nil {
		t.Errorf("request = %s %s, %v", req.URL, req.Body, err)
	}
	if _, err := p.PersonRequest(gateway.Credentials{KeyBotToken: "xoxb-1"}, "x"); err == nil {
		t.Error("asked about no user")
	}
	for body, want := range map[string]gateway.ChatPerson{
		`{"ok":true,"user":{"id":"U01","name":"raj","profile":{"display_name":"Raj","real_name":"Raj Kumar","title":"Finance lead","email":"r@x.example"}}}`: {Ref: "U01", Name: "Raj", Title: "Finance lead", Named: true},
		`{"ok":true,"user":{"id":"U01","name":"raj","profile":{"real_name":"Raj Kumar"}}}`:                                                                   {Ref: "U01", Name: "Raj Kumar", Named: true},
		`{"ok":true,"user":{"id":"U02","name":"auditor","is_bot":true,"profile":{}}}`:                                                                        {Ref: "U02", Name: "auditor", Bot: true, Named: true},
		`{"ok":true,"user":{"id":"U03","name":"gone","deleted":true}}`:                                                                                       {Ref: "U03", Name: "gone", Named: true, Gone: true},
		`{"ok":false,"error":"user_not_found"}`:                                                                                                              {Named: true, Gone: true},
	} {
		if got, err := p.Person([]byte(body)); err != nil || got != want {
			t.Errorf("Person(%s) = %+v, %v; want %+v", body, got, err, want)
		}
	}
	// Asked too often, in either way Slack says so, is no word on the account.
	if _, err := p.Person([]byte(`{"ok":false,"error":"ratelimited"}`)); !errors.Is(err, gateway.ErrRateLimited) {
		t.Errorf("ratelimited reads %v", err)
	}
	if err := req.Refused(429, nil); !errors.Is(err, gateway.ErrRateLimited) {
		t.Errorf("a 429 reads %v", err)
	}
	if err := req.Refused(500, nil); err == nil || errors.Is(err, gateway.ErrRateLimited) {
		t.Errorf("a 500 reads %v", err)
	}
	if _, err := p.Person([]byte(`{"ok":false,"error":"missing_scope","needed":"users:read"}`)); err == nil || !strings.Contains(err.Error(), "users:read") {
		t.Errorf("a refusal reads %v, want the scope named", err)
	}
}
