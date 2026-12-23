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
	if err := req.Accepted(200, []byte(`{"ok":false,"error":"missing_scope","needed":"mpim:read"}`)); err == nil || !strings.Contains(err.Error(), "mpim:read") {
		t.Errorf("a refusal reads %v, want the scope named", err)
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
