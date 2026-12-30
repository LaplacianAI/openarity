package act_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// Whoever decides without them goes by what they said and have not had yet: one “send it” is for one
// mail to somebody, by whichever worker. A no takes back what was before it, and what an ear may have
// made up of the window counts for nothing.
func TestWhatTheySaidIsForOneDeed(t *testing.T) {
	t.Parallel()
	send := []string{`press "Priya Nair, Friday"`, `press "Reply"`, `type "Message" "Fine."`, `press "Send"`}
	yes := func(q act.Question) act.Answer { return act.Answer{Yes: true, Of: q} }
	no := func(q act.Question) act.Answer { return act.Answer{Of: q} }
	other := func(q act.Question) act.Answer { return act.Answer{Said: "not that one", Of: q} }
	for name, c := range map[string]struct {
		said    []string // each before the mail is sent, one more time
		answers func(act.Question) act.Answer
		want    []string
	}{
		"once":                    {[]string{"tell Priya fine"}, yes, []string{"tell Priya fine"}},
		"twice for one word":      {[]string{"tell Priya fine", ""}, yes, []string{"tell Priya fine", ""}},
		"once more":               {[]string{"tell Priya fine", "and again"}, yes, []string{"tell Priya fine", "and again"}},
		"the same words anew":     {[]string{"tell Priya fine", "tell Priya fine"}, yes, []string{"tell Priya fine", "tell Priya fine"}},
		"the whole of it by now":  {[]string{"tell Priya fine", "+Tell Priya fine and then open Files"}, yes, []string{"tell Priya fine", "and then open files"}},
		"heard otherwise at last": {[]string{"tell Priya fine", "+Tell Prya fine and then open Files"}, yes, []string{"tell Priya fine", ""}},
		"a no among their words":  {[]string{"tell Priya fine", "one more|wait, not yet"}, yes, []string{"tell Priya fine", "wait, not yet"}},
		"and what is on show":     {[]string{"write to Priya|=Send"}, yes, []string{"write to Priya"}},
		"they said no":            {[]string{"tell Priya fine", ""}, no, []string{"tell Priya fine", ""}},
		"they said another thing": {[]string{"tell Priya fine", ""}, other, []string{"tell Priya fine", ""}},
		"no, and then they did":   {[]string{"tell Priya fine", "now tell Priya"}, no, []string{"tell Priya fine", "now tell Priya"}},
	} {
		for _, another := range []bool{false, true} { // whether the next time is by another worker
			synctest.Test(t, func(t *testing.T) {
				mail := inbox()
				on := pretend.New(&mail.Program)
				var got []act.Question
				who := &person{answers: slices.Repeat([]func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, _ <-chan act.Question) act.Answer {
					got = append(got, q)
					return c.answers(q)
				}}, 9)}
				w := act.New(on, who, nil, mail.App, "")
				w.For(nil)
				var first *act.Said
				for i, all := range c.said {
					if i > 0 && another {
						next := act.New(on, who, nil, mail.App, "what this computer says")
						next.For(w.Said())
						w = next
					}
					for said := range strings.SplitSeq(all, "|") {
						whole, rest := strings.CutPrefix(said, "+")
						name, echo := strings.CutPrefix(whole, "=")
						one := act.NewSaid(name, echo, nil)
						if rest {
							one = act.NewSaid(name, echo, first)
						}
						if first = one; name != "" {
							w.Hears(one, one)
						}
					}
					w.Run(t.Context(), screen.List{}, steps(send...), nil)
				}
				var had []string
				for _, q := range got {
					had = append(had, q.Said)
					if !q.Sends || !slices.Equal(q.Whom, []string{"Priya Nair"}) {
						t.Errorf("%s: it goes to %q, and to someone: %v", name, q.Whom, q.Sends)
					}
				}
				equal(t, name, had, c.want)
			})
		}
	}
}

// What went out is one with all that goes to any of the same people, whatever its button is called,
// and with what shows nobody. Another button is another deed.
func TestWhatIsOneDeed(t *testing.T) {
	t.Parallel()
	to := func(who string) screen.Item { return field(screen.Field, "To", who) }
	for name, c := range map[string]struct {
		first, then  screen.Item // what the window shows beside the message, each time
		button, next string
		left         bool // what they said still stands
	}{
		"one of two":             {to("Priya, Dana"), to("Dana"), "Send", "Send", false},
		"in another order":       {to("Priya, Dana"), to("Dana, Priya"), "Send", "Send", false},
		"somebody else":          {to("Priya"), to("Dana"), "Send", "Send", true},
		"by another button":      {to("Priya"), to("Priya"), "Send", "Post", false},
		"where nobody is seen":   {item(0, screen.Text, "Hello"), item(0, screen.Text, "Hello"), "Post", "Publish", false},
		"nobody is seen by then": {to("Priya"), item(0, screen.Text, "Hello"), "Send", "Send", false},
		"nobody was seen":        {item(0, screen.Text, "Hello"), to("Priya"), "Send", "Send", false},
		"another button":         {item(0, screen.Text, "Hello"), item(0, screen.Text, "Hello"), "Archive", "Delete", true},
	} {
		synctest.Test(t, func(t *testing.T) {
			sent := 0
			app := window(act.App{Name: "Desk"}, "Desk", func() []screen.Item {
				beside := c.first
				if sent > 0 {
					beside = c.then
				}
				all := []screen.Item{beside, item(0, screen.Button, c.button), item(0, screen.Text, strings.Repeat("sent ", sent))}
				if c.next != c.button {
					all = append(all, item(0, screen.Button, c.next))
				}
				if c.button != "Archive" {
					all = append(all, field(screen.Document, "Message", "Fine."))
				}
				return all
			})
			app.Press = func(screen.Item) { sent++ }
			var got []act.Question
			run(t, pretend.New(app), asking(&got), nil, app.App, "tell Priya and Dana", `press "`+c.button+`"`, `press "`+c.next+`"`)
			if len(got) != 2 || got[0].Said == "" || (got[1].Said != "") != c.left {
				t.Errorf("%s: they are asked %+v", name, got)
			}
		})
	}
}

// What was heard wrong was never said: a deed for it may be the very one they put it right for.
func TestWhatWasHeardWrongIsForNoDeed(t *testing.T) {
	t.Parallel()
	for _, whole := range []bool{false, true} { // whether its first words went out before the rest
		synctest.Test(t, func(t *testing.T) {
			mail := inbox()
			var got []act.Question
			first := act.NewSaid("tell Priya fine", false, nil)
			said := first
			if whole {
				said = act.NewSaid("tell Priya fine and open Files", false, first)
			}
			said.TakeBack()
			w := act.New(pretend.New(&mail.Program), asking(&got), nil, mail.App, "")
			w.For([]*act.Said{first, said})
			w.Run(t.Context(), screen.List{}, steps(`press "Priya Nair, Friday"`, `press "Reply"`, `type "Message" "Fine."`, `press "Send"`), nil)
			if len(got) == 0 || got[len(got)-1].Said != "" {
				t.Errorf("whole: %v: they are asked %+v, and all as if they had said it", whole, got)
			}
		})
	}
}

// Full access may end while an agent works. An app that they were not asked about then is asked about
// as it would have been, and one that they said no to stays out.
func TestAnAppIsAskedAboutOnceThatIsOver(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		pressed := 0
		app := window(act.App{Name: "Desk"}, "Desk", func() []screen.Item {
			return []screen.Item{item(0, screen.Button, "Next"), item(0, screen.Text, strings.Repeat("on ", pressed))}
		})
		app.Press = func(screen.Item) { pressed++ }
		who := &ending{uses: true}
		w := act.New(pretend.New(app), who, nil, app.App, "go on")
		for i, c := range []struct {
			ends, says    bool
			asked, passes int
		}{{false, true, 1, 1}, {false, true, 1, 2}, {true, true, 2, 3}, {false, true, 2, 4}, {true, false, 3, 4}, {false, true, 3, 4}} {
			who.says, who.uses = c.says, who.uses && !c.ends
			w.Run(t.Context(), screen.List{}, steps(`press "Next"`), nil)
			if who.times != c.asked || pressed != c.passes {
				t.Errorf("the %d. time they were asked %d times by then, and it was pressed %d times; want %d and %d", i+1, who.times, pressed, c.asked, c.passes)
			}
		}
	})
}

// ending is somebody whose yes to every app may be over, and who then says yes or no to this one.
type ending struct {
	person
	uses, says bool
	times      int
}

func (e *ending) Uses(act.App) bool { return e.uses }
func (e *ending) MayUse(context.Context, act.App, bool) (bool, error) {
	e.times++
	e.uses = e.uses || e.says
	return e.uses, nil
}

// A misheard line opens no app and no address unasked.
func TestWhatWasHeardWrongOpensNothing(t *testing.T) {
	t.Parallel()
	for name, wrong := range map[string]bool{"said": false, "taken back": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				notes := window(act.App{Name: "Notes"}, "Notes", func() []screen.Item { return nil })
				browser := window(act.App{Name: "Chrome", Kind: act.Browser}, "Tab", func() []screen.Item { return nil })
				mail := inbox()
				for line, step := range map[string]string{"open Notes": `open "Notes"`, "open notion.so": `web "notion.so"`} {
					var got []act.Question
					on, who := pretend.New(&mail.Program, notes, browser), asking(&got)
					who.keepOut = []string{"Notes"}
					said := act.NewSaid(line, false, nil)
					if wrong {
						said.TakeBack()
					}
					w := act.New(on, who, nil, browser.App, "")
					w.For([]*act.Said{said})
					w.Run(t.Context(), screen.List{}, steps(step), nil)
					if line == "open Notes" && slices.Contains(on.Did(), "launch Notes") == wrong {
						t.Errorf("%q: did %q", line, on.Did())
					}
					if line == "open notion.so" && (len(got) > 0) != wrong {
						t.Errorf("%q: asked %+v", line, got)
					}
				}
			})
		})
	}
}

// Nobody may have said what an ear was told is on the screen. So it opens nothing unasked.
func TestAnEchoFreesNoStep(t *testing.T) {
	t.Parallel()
	for _, echo := range []bool{true, false} {
		board := window(act.App{Name: "Desk"}, "Desk", func() []screen.Item { return []screen.Item{item(0, screen.Text, "Hello")} })
		letters := window(act.App{Name: "Letters"}, "Letters", func() []screen.Item { return []screen.Item{item(0, screen.Text, "Hello")} })
		on, who := pretend.New(board, letters), &person{keepOut: []string{"Letters"}}
		w := act.New(on, who, nil, board.App, "")
		w.For([]*act.Said{act.NewSaid("Letters", echo, nil)})
		w.Run(t.Context(), screen.List{}, steps(`open "Letters"`), nil)
		if opens := slices.Contains(on.Did(), "launch Letters"); opens == echo {
			t.Errorf("echo %v: it was opened: %v", echo, opens)
		}
	}
}
