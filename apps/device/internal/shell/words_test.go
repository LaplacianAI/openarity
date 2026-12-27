package shell

import (
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

func TestWhenIsSaidAsAPersonSaysIt(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	if got := on(now, now.Add(-55*time.Minute)); got != "today at 14:05" {
		t.Errorf("got %q", got)
	}
	if got := on(now, now.Add(-24*time.Hour)); got != "on 23 December at 15:00" {
		t.Errorf("got %q", got)
	}
}

func TestWhoAnswersIsSaidInASentence(t *testing.T) {
	t.Parallel()

	bot := func(agent, word string) agents.Bot { return agents.Bot{Agent: agent, Word: word} }
	for _, c := range []struct {
		bots []agents.Bot
		want string
	}{
		{nil, "Nobody answers there yet: an admin adds agents to the app's channel."},
		{[]agents.Bot{bot("Helper", "")}, "Just talk, and Helper answers."},
		{[]agents.Bot{bot("coder", "Coder")}, "Say “Coder” first to turn to them."},
		{[]agents.Bot{bot("coder", "Coder"), bot("Helper", ""), bot("r", "Research"), bot("o", "Ops")}, "Just talk, and Helper answers. Say “Coder”, “Research” or “Ops” first to turn to them, and “Helper” to come back."},
	} {
		if got := WhoAnswers(c.bots); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}
