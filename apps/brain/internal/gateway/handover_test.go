package gateway

import (
	"io"
	"log/slog"
	"slices"
	"testing"

	"github.com/google/uuid"
)

// A message one of the channel's own bots wrote is its post come back
// through another bot's hook: dropped before it is stored. Another bot's,
// and a person's, are taken as before.
func TestAnEchoOfOneOfTheChannelsBotsIsDropped(t *testing.T) {
	t.Parallel()
	reg, err := NewRegistry(stubProvider{name: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	s, sink := newFakeSenders(), &fakeSink{}
	s.ours = map[string]bool{"scout_bot": true}
	r := NewReceiver(slog.New(slog.NewTextHandler(io.Discard, nil)), s, reg, sink, nil)
	p, _ := reg.Get("chat")
	tg := botTarget(AnswersEverywhere, nil)
	for _, ref := range []string{"scout_bot", "other_bot", "u-1"} {
		s.link(tg.Channel.ID, ref, uuid.New())
	}
	echo := message("scout_bot", "Scout")
	echo.Author.IsBot = true
	other := message("other_bot", "Someone else's bot")
	other.ExternalID, other.Author.IsBot = "m-2", true
	person := message("u-1", "Priya")
	person.ExternalID = "m-3"

	if err := r.Receive(t.Context(), p, tg, []Inbound{echo, other, person}, noFiles); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	var got []string
	for _, batch := range sink.batches {
		for _, d := range batch {
			got = append(got, d.Author.Ref)
		}
	}
	if !slices.Equal(got, []string{"other_bot", "u-1"}) {
		t.Errorf("delivered %v, want the other bot's and the person's, not our own bot's echo", got)
	}
}

// Every channel answers the one question the same way through its own
// rule: on a channel with bots, a group or thread where the agent's bot is;
// on custom and the dashboard, anywhere.
func TestEachChannelsRuleForAHandOver(t *testing.T) {
	t.Parallel()
	inChat := &HandOverBot{Ref: "U0LEDGER", InChat: true}
	absent := &HandOverBot{Ref: "U0LEDGER"}
	for _, c := range []struct {
		name string
		kind SessionKind
		bot  *HandOverBot
		ok   bool
	}{
		{"a group with the bot", SessionGroup, inChat, true},
		{"a thread with the bot", SessionThread, inChat, true},
		{"a direct chat", SessionDirect, inChat, false},
		{"a group without the bot", SessionGroup, absent, false},
		{"no bot here", SessionGroup, nil, false},
	} {
		if ok, why := HandsOverInChats(c.kind, c.bot); ok != c.ok || (!ok && why == "") {
			t.Errorf("%s: HandsOverInChats = %v %q, want %v with a reason when not", c.name, ok, why, c.ok)
		}
		if ok, _ := (DashboardHandOver{}).CanHandTo(c.kind, c.bot); !ok {
			t.Errorf("%s: the dashboard refused; any agent answers there", c.name)
		}
	}
	if m := (DashboardHandOver{}).Mention(OutMention{Kind: MentionBot, Ref: "U0LEDGER", Name: "Ledger"}); m != "@Ledger" {
		t.Errorf("the dashboard writes %q, want the plain name", m)
	}
	reg, err := NewRegistry(stubProvider{name: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.HandOver(DashboardProvider); !ok {
		t.Error("the registry has no hand-over rule for the dashboard")
	}
	if _, ok := reg.HandOver("chat"); ok {
		t.Error("a provider that says nothing about hand-overs was given a rule")
	}
}

// @Names: an email is no one, a trailing dot ends the name, a code span is
// text, and each name once whatever its case.
func TestAtNamesFindsWhoTextNames(t *testing.T) {
	t.Parallel()
	got := AtNames("@Ledger please. cc @priya, and @LEDGER again; mail a@b.example; `@notme`; @x-y.")
	if want := []string{"Ledger", "priya", "x-y"}; !slices.Equal(got, want) {
		t.Errorf("AtNames = %q, want %q", got, want)
	}
	out := WriteMentions("@Ledger and @ledger, not `@ledger` nor a@ledger", map[string]string{"ledger": "<@U0LEDGER>"})
	if want := "<@U0LEDGER> and <@U0LEDGER>, not `@ledger` nor a@ledger"; out != want {
		t.Errorf("WriteMentions = %q, want %q", out, want)
	}
}

// "stop" alone, past what addresses the bot, in any case; nothing else.
func TestStopIsTheWordAlone(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		"stop":               true,
		"@Ledger stop":       true,
		"<@U0LEDGER> Stop.":  true,
		"@bill stop":         true,
		"please stop":        false,
		"stop the reminders": false,
		"@Ledger don't stop": false,
		"":                   false,
	} {
		if got := isStop(text, "@bill"); got != want {
			t.Errorf("isStop(%q) = %v, want %v", text, got, want)
		}
	}
}
