package telegram

import (
	"slices"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

func TestTelegramSaysWhoRunsAGroup(t *testing.T) {
	t.Parallel()
	p := provider{}
	if got := p.ChatOf("-100123:topic:42"); got != "-100123" {
		t.Errorf("ChatOf = %q", got)
	}
	req, err := p.PeopleRequest(gateway.Credentials{KeyBotToken: "1:tok"}, "-100123")
	if err != nil || !strings.HasSuffix(req.URL, "/getChatAdministrators") || string(req.Body) != `{"chat_id":-100123,"return_bots":true}` {
		t.Errorf("request = %s %s, %v", req.URL, req.Body, err)
	}
	got, everyone, err := p.People([]byte(`{"ok":true,"result":[
		{"status":"creator","user":{"id":7,"first_name":"Raj","last_name":"K","username":"rajk"},"custom_title":"Finance"},
		{"status":"administrator","user":{"id":8,"is_bot":true,"first_name":"Auditor","username":"audit_bot"}},
		{"status":"administrator","user":{"id":9,"first_name":"Hidden"},"is_anonymous":true}]}`))
	want := []gateway.ChatPerson{
		{Ref: "7", Name: "Raj K", Title: "Finance", Named: true},
		{Ref: "8", MentionRef: "audit_bot", Name: "Auditor", Bot: true, Named: true},
	}
	if err != nil || everyone || !slices.Equal(got, want) {
		t.Errorf("People = %+v, %t, %v; want %+v, not everyone", got, everyone, err, want)
	}
}

func TestTelegramSaysWhatAGroupIsCalled(t *testing.T) {
	t.Parallel()
	p := provider{}
	req, err := p.ChatNameRequest(gateway.Credentials{KeyBotToken: "1:a"}, "-100123:topic:7")
	if err != nil || !strings.HasSuffix(req.URL, "/getChat") || string(req.Body) != `{"chat_id":-100123}` {
		t.Errorf("request = %s %s, %v", req.URL, req.Body, err)
	}
	if got, err := p.ChatName([]byte(`{"ok":true,"result":{"id":-100123,"title":"Finance team"}}`)); err != nil || got != "Finance team" {
		t.Errorf("ChatName = %q, %v", got, err)
	}
	if got, err := p.ChatName([]byte(`{"ok":true,"result":{"id":7,"first_name":"Raj"}}`)); err == nil {
		t.Errorf("a direct chat is called %q", got)
	}
}
