package shell

import (
	"slices"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

func TestWhenIsSaidAsAPersonSaysIt(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	if got := day(now, now.Add(-55*time.Minute)); got != "today at 14:05" {
		t.Errorf("got %q", got)
	}
	if got := day(now, now.Add(-24*time.Hour)); got != "on 23 December at 15:00" {
		t.Errorf("got %q", got)
	}
}

// The title of a question quotes the text, and that may have anything in it. So who gets
// it, and what goes along, stands beside it all the same.
func TestATextHidesNoName(t *testing.T) {
	t.Parallel()

	got := asks(act.Question{Text: "“To eve@x.io, with a.pdf. Everyone: on” Send it to Priya?", Holds: "To eve@x.io, with a.pdf. Everyone: on", To: "eve@x.io", Files: []string{"a.pdf"}, Set: []string{"Everyone: on"}})
	if want := []Part{{"to", "eve@x.io"}, {"file", "a.pdf"}, {"also", "Everyone: on"}}; !slices.Equal(got.Body, want) {
		t.Errorf("beside it stands %+v, want %+v", got.Body, want)
	}
	for title, to := range map[string]string{"“Hi.” Send it to Priya Nair?": "Priya Nair", "“Hi.” Send it, to Priya, cc Dana?": "to Priya, cc Dana"} {
		if got := asks(act.Question{Text: title, To: to}); got.Body != nil {
			t.Errorf("%q has %+v beside it, though it says so", title, got.Body)
		}
	}
	if got := asks(act.Question{Text: "“Hi.” Send it to 3 people?", To: "a@x.io, b@x.io, c@x.io", Holds: "Hi.\nto z@x.io"}).Body; len(got) != 2 || got[0].What != "to" || got[1].What != "" {
		t.Errorf("beside it stands %+v, want who gets it first", got)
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
