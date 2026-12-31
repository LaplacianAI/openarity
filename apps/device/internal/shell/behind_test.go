package shell

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// behind is what the server says of one thing behind a run.
func behind(n int32, tool, state string, seconds float64) stream.Custom {
	b, _ := json.Marshal(agents.Behind{N: n, Tool: tool, State: state, Seconds: seconds})
	return stream.Custom{Name: "behind", Value: b}
}

func works(now Shows) (all []string) {
	for _, b := range now.Behind {
		all = append(all, b.Who+": "+b.Text)
	}
	return all
}

// A search of their mail goes on while they ask for something else and are answered. It is on
// show all that time, with when it began, and gone once it is over. The run's whole answer has
// the words of each turn, and none of it is shown or read out again.
//
//nolint:paralleltest // the key store is the process's
func TestWhatGoesOnBehindIsOnShow(t *testing.T) {
	m, v := &mic{}, &aloud{}
	steered, mail := make(chan struct{}), make(chan struct{})
	s := newTeam(t, func(r *run) {
		if r.asked != "what did she write" {
			return
		}
		r.writes("1", "I look.\n")
		r.put(behind(1, "gmail_search_messages", "on", 60))
		<-steered
		r.writes("2", "Yes, I see it.\n")
		<-mail
		r.put(behind(1, "gmail_search_messages", "done", 70))
		r.writes("3", "She wrote twice.")
		r.ends(stream.RunFinished{Status: stream.StatusSucceeded, Output: "I look.\n\nYes, I see it.\n\nShe wrote twice."})
	})
	a := readsOut(t, s, m, v, nil)
	m.says("what did she write |2000")
	now := a.until("it goes on", func(now Shows) bool { return len(now.Behind) == 1 })
	if since := time.Since(time.UnixMilli(now.Behind[0].Since)); !slices.Equal(works(now), []string{"Max: Gmail search messages"}) || since < 59*time.Second || since > 70*time.Second {
		t.Errorf("behind it: %+v, %s ago", now.Behind, since)
	}
	a.does(Does{Do: DoSay, Text: "can you see my screen"})
	a.until("that is on show", says("can you see my screen"))
	close(steered)
	if now = a.until("they are answered", says("Yes, I see it.")); len(now.Behind) != 1 || !now.Busy {
		t.Errorf("with an answer there is %+v behind it, and it is at work: %v", now.Behind, now.Busy)
	}
	close(mail)
	now = a.until("it is over", func(now Shows) bool { return !now.Busy && len(now.Behind) == 0 })
	equal(t, "it shows", lines(now), []string{"said can you see my screen", "agent Max: Yes, I see it.", "agent Max: She wrote twice."})
}

// The cross ends one thing alone. What the server does not end stays on show, and they are told.
//
//nolint:paralleltest // the key store is the process's
func TestOneThingBehindIsEndedAlone(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, s, nil)
	s.change(func() {
		s.put("r8", stream.RunStarted{Agent: "Max"})
		s.put("r8", behind(1, "mail", "on", 3))
		s.put("r8", behind(2, "logs", "on", 3))
	})
	now := a.until("two go on", func(now Shows) bool { return len(now.Behind) == 2 })
	a.does(Does{Do: DoStop, Text: now.Behind[0].ID})
	now = a.until("one is off", func(now Shows) bool { return len(now.Behind) == 1 })
	s.until(t, "the server is asked", func() bool { return slices.Equal(s.stopped, []string{"r8 1"}) })
	if !now.Busy || works(now)[0] != "Max: Logs" {
		t.Errorf("with one ended there is %+v, and it is at work: %v", now.Behind, now.Busy)
	}
	a.stopsBehind("no such thing")
	s.change(func() { s.key = "" }) // the server takes nothing from this computer any more
	a.stopsBehind(now.Behind[0].ID)
	if s.stopped[len(s.stopped)-1] != "r8 1" || len(s.stopped) != 1 {
		t.Errorf("the server was asked %q", s.stopped)
	}
}

// With its run nothing is left of it, however that ends: also where another worker of the
// server took it up. One that is over sets nobody to work who waits for them.
//
//nolint:paralleltest // the key store is the process's
func TestNothingIsBehindARunThatIsOver(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, s, nil)
	put := func(run string, e stream.Event) { s.change(func() { s.put(run, e) }) }
	put("r8", stream.RunStarted{Agent: "Max"})
	put("r80", stream.RunStarted{Agent: "Kim"})
	for _, ends := range []stream.Event{stream.Custom{Name: "resumed", Value: []byte(`{}`)}, stream.RunFinished{Status: stream.StatusSucceeded}} {
		name := fmt.Sprintf("%T", ends)
		put("r8", behind(1, "mail", "on", 3))
		put("r80", behind(1, "logs", "on", 3))
		a.until(name+": both go on", func(now Shows) bool { return len(now.Behind) == 2 })
		put("r8", ends)
		if now := a.until(name, func(now Shows) bool { return len(now.Behind) < 2 }); !slices.Equal(works(now), []string{"Kim: Logs"}) {
			t.Errorf("%s: behind them is %q", name, works(now))
		}
	}
	put("r8", behind(1, "mail", "on", 3)) // late
	put("r80", stream.RunWaiting{})
	a.until("nobody is at work", func(now Shows) bool { return !now.Busy })
	put("r80", behind(1, "logs", "done", 9))
	if now := a.until("that is over", func(now Shows) bool { return len(now.Behind) != 1 }); now.Busy || len(now.Behind) != 0 {
		t.Errorf("behind them is %q, and somebody is at work: %v", works(now), now.Busy)
	}
}

func TestAToolIsNamedInWords(t *testing.T) {
	t.Parallel()
	for tool, want := range map[string]string{
		"gmail_search_messages": "Gmail search messages", "searchMyFiles": "Search my files", "web-search": "Web search", "HTTP2 get": "HTTP2 get", "getPDFReport": "Get PDF report", "getURL": "Get URL", "getURLs": "Get URLs", "listIDsOfTeam": "List IDs of team", "getUserSettings": "Get user settings", "HTTPServer": "HTTP server", "getUserID": "Get user ID", "planB": "Plan b", "\u202e": "A tool", "": "A tool",
	} {
		if got := toolName(tool); got != want || strings.Contains(got, "  ") {
			t.Errorf("%q is named %q, want %q", tool, got, want)
		}
	}
}

// An answer that comes at once is on show and read out, also where another agent said its last
// words before.
//
//nolint:paralleltest // the key store is the process's
func TestAnAnswerIsNotTakenForAnothers(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, s, nil)
	s.change(func() {
		s.put("r8", stream.TextMessageChunk{MessageID: "1", Delta: "Done."})
		s.put("r9", stream.RunFinished{Status: stream.StatusSucceeded, Output: "I moved the meeting.\n\nDone."})
		s.put("r8", stream.RunFinished{Status: stream.StatusSucceeded, Output: "I look.\n\nDone."})
		s.put("r7", stream.Said{Agent: "Eve", Text: "That was all."})
	})
	now := a.until("all of it is there", says("That was all."))
	var texts []string
	for _, e := range now.Talk {
		texts = append(texts, e.Text)
	}
	equal(t, "it shows", texts, []string{"Done.", "I moved the meeting.\n\nDone.", "That was all."})
}
