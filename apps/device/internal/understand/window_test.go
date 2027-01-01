package understand

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// sentence is one that was said, whether the window has to go along, and, for those
// written by an agent that did not know the rules, the window in front and what
// qev-0.8b said of the two.
type sentence struct {
	Said       string
	Window     bool
	App, Title string
	Names      []string
	Likely     float64
}

func sentences(t *testing.T) (all []sentence) {
	t.Helper()
	f, err := os.Open("testdata/window.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	for lines := bufio.NewScanner(f); lines.Scan(); {
		var s sentence
		if err := json.Unmarshal(lines.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		all = append(all, s)
	}
	if len(all) != 240 {
		t.Fatalf("%d sentences, want 240", len(all))
	}
	return all
}

// model says of each window what it is told to.
type model struct {
	likely float64
	err    error
	takes  time.Duration
	away   bool // it is on its way
	asked  []Facts
	q      Question
}

func (m *model) There() bool { return !m.away }

func (m *model) Ask(ctx context.Context, state Facts, q Question) (map[string]float64, error) {
	m.asked, m.q = append(m.asked, state), q
	select {
	case <-time.After(m.takes):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return map[string]float64{inWindow: m.likely, "the team's agents": 1 - m.likely, Yes: m.likely, No: 1 - m.likely}, m.err
}

// How well it is told, as it was measured. A change that makes it worse is seen
// here: more windows that were needed and stay, or more that go along for nothing.
func TestTheWindowGoesAlong(t *testing.T) {
	t.Parallel()
	var needed, forNothing, byRules, byRulesForNothing int
	for _, s := range sentences(t) {
		if s.App == "" { // the rules were written with these in sight
			continue
		}
		m := &model{likely: s.Likely}
		about := Window{Model: m}.About(t.Context(), s.Said, func(context.Context) (act.Sight, error) {
			return act.Sight{App: act.App{Name: s.App}, Title: s.Title, Names: s.Names}, nil
		})
		switch {
		case about && s.Window:
			needed++
		case about:
			forNothing++
		}
		switch ruled := Points(s.Said); {
		case ruled && s.Window:
			byRules++
		case ruled:
			byRulesForNothing++
		}
	}
	t.Logf("both: %d of 60 needed, %d of 60 for nothing; rules alone: %d and %d", needed, forNothing, byRules, byRulesForNothing)
	if needed < 55 || forNothing > 19 {
		t.Errorf("%d of 60 that were needed went along, and %d of 60 for nothing; it was 55 and 19", needed, forNothing)
	}
	if byRules < 26 || byRulesForNothing > 4 {
		t.Errorf("by rules alone %d of 60 that were needed went along, and %d of 60 for nothing; it was 26 and 4", byRules, byRulesForNothing)
	}
}

// The rules were written with these in sight, so they say less. They keep what was
// right from getting lost.
func TestTheRulesStillKnowWhatTheyKnew(t *testing.T) {
	t.Parallel()
	var right, all int
	for _, s := range sentences(t) {
		if s.App == "" {
			if all++; Points(s.Said) == s.Window {
				right++
			}
		}
	}
	t.Logf("%d of %d", right, all)
	if right < 107 {
		t.Errorf("%d of %d are right, it was 107", right, all)
	}
}

// What a rule is sure of waits for no model. The rest is asked, with the window's
// title and some names in it, and a model that says nothing in time, or cannot be
// reached, is a no: the agent looks for itself then.
func TestWhenTheModelIsAsked(t *testing.T) {
	t.Parallel()
	mail := act.Sight{App: act.App{Name: "Mail"}, Title: "Friday? - Dana Kim", Names: []string{"Reply", "Archive"}}
	for name, c := range map[string]struct {
		said  string
		model *model
		off   bool
		no    error         // why the window is not to be looked at
		reads time.Duration // how long that takes
		want  bool
		asked int
		takes time.Duration
	}{
		"a rule is sure":        {said: "reply that Friday works", model: &model{takes: time.Minute}, want: true},
		"the model is":          {said: "what does she want from me", model: &model{likely: .85}, want: true, asked: 1},
		"it is not":             {said: "why is the build red", model: &model{likely: .79}, asked: 1},
		"it cannot be reached":  {said: "what does she want from me", model: &model{likely: .85, err: errors.New("no way")}, asked: 1},
		"it takes too long":     {said: "what does she want from me", model: &model{likely: .85, takes: time.Second}, asked: 1, takes: guessIn},
		"the window takes long": {said: "what does she want from me", model: &model{likely: .85, takes: 300 * time.Millisecond}, reads: 300 * time.Millisecond, want: true, asked: 1, takes: 600 * time.Millisecond},
		"there is none":         {said: "what does she want from me"},
		"it is on its way":      {said: "what does she want from me", model: &model{likely: 1, away: true}},
		"an app is kept out":    {said: "what does she want from me", model: &model{likely: 1}, no: errors.New("they do not want it used")},
		"off, and a rule is":    {said: "reply that Friday works", model: &model{likely: 1}, off: true},
		"off, and the model is": {said: "what does she want from me", model: &model{likely: 1}, off: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := Window{Off: c.off}
				if c.model != nil {
					w.Model = c.model
				}
				began, looked := time.Now(), 0
				front := func(context.Context) (act.Sight, error) {
					looked++
					time.Sleep(c.reads)
					return mail, c.no
				}
				if got := w.About(t.Context(), c.said, front); got != c.want || time.Since(began) != c.takes {
					t.Errorf("%v after %s, want %v after %s", got, time.Since(began), c.want, c.takes)
				}
				if want := c.asked == 1 || c.no != nil; looked > 0 != want {
					t.Errorf("the window was looked at %d times, want that for the model alone", looked)
				}
				if c.model == nil {
					return
				}
				if len(c.model.asked) != c.asked {
					t.Fatalf("asked %d times, want %d", len(c.model.asked), c.asked)
				}
				if c.asked == 1 {
					if got, _ := json.Marshal(c.model.asked[0]); string(got) != `{"heard":"`+c.said+`","window in front":"Mail: Friday? - Dana Kim","in it":["Reply","Archive"]}` {
						t.Errorf("asked with %s", got)
					}
					// In the order it was measured in.
					if got := c.model.q.Answers; len(got) != 2 || got[0].Name != "the window in front" || got[1].Name != "the team's agents" {
						t.Errorf("asked for %+v", got)
					}
				}
			})
		})
	}
}

// Words that point at a time point at no window.
func TestWhatPointsAtTheWindow(t *testing.T) {
	t.Parallel()
	for said, want := range map[string]bool{
		"what is this": true, "what is on this week": false, "is this for this week": true, "for this week, is this enough": true, "those here": true, "who works this evening": false,
		"the second one": true, "open the other": true, "what is that error": true, "what is that about": false,
		"um can you click Buy": true, "please, reply yes": true, "I'd like to undo": true, "the agent should reply": false,
		"read the last paragraph": true, "all rows": true, "what did the team do": false, "": false,
		"Mark said he'd be late": false, "mark it as read": true, "mark all as read": true, "next week is Sam free": false, "next slide": true,
		"play some jazz": false, "play the third song": true, "what did we say about this last week": false, "answer Priya": false, "answer him": true,
		"make it this Friday": false, "book it for this Saturday": false, "what is due this December": false, "thanks for this": true, "I'm looking at flights": true,
		"zoom in": true, "click the zoom link": true, "close zoom meeting": true, "please, zoom call with Sam": false, "zoom call with Sam tomorrow": false, "press Reply": true, "press release draft for Monday": false, "find all the files about Acme in memory": false,
	} {
		if got := Points(said); got != want {
			t.Errorf("%q: %v, want %v", said, got, want)
		}
	}
	// And whether they surely do so with a word for it, by which work goes on there.
	for said, want := range map[string]bool{
		"and here": true, "no, here": true, "reply to this one": true, "what is on my screen": true, "the thing in front of me": true, "what is this for this week": true,
		"summarise this": true, "Translate this, please": true, "send this to Mark": true, "what does this mean?": true, "this long mail": true, "these three files": true,
		"put it here": true, "click here, please": true, "those here": true, "what's here": true, "answer this": true, "can you fix this now": true,
		"reply that Friday works": false, "open the second one": false, "that mail": false, "the last paragraph": false, "on this day last week": false, "this week": false,
		"make it this Friday": false, "book it for this Saturday": false, "check this Friday's numbers": false, "thanks for this": false, "this is Mark, call me": false,
		"what about this": true, "is this enough": true, "help me with this": true, "ask Dana about this": true, "reply with this": true,
		"sorry about this": false, "happy with this": false, "the thing is this": false,
		"after this, call Priya": false, "I'm here": false, "thanks, I'm here": false, "I'm here with Bob": false, "is Sam here": false, "here is the number": false,
	} {
		if got := Here(said); got != want {
			t.Errorf("%q points there: %v, want %v", said, got, want)
		}
	}
}

// What was asked of a Mac, and got no window.
func TestAskedWhetherItSeesTheirScreen(t *testing.T) {
	t.Parallel()
	for said, want := range map[string]bool{
		"Can you see my screen?": true, "Can you see my browser?": true, "Drag the menu.": true, "What is on my desktop?": true,
		"Can you see my mail from last week in memory?": false, "Can you see her on Friday?": false, "Yeah, hi.": false,
	} {
		if got := Points(said); got != want {
			t.Errorf("%q points at the window: %v", said, got)
		}
	}
}
