package shell

import (
	"context"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// How much they are asked, by the way they chose. An app they said no to stays out in each of them.
func TestTheWaysOfAsking(t *testing.T) {
	t.Parallel()
	send := act.Question{Text: "“Friday works.” Send it to Dana?", Yes: "Send", To: "Dana", Holds: "Friday works.", Files: []string{"plan.pdf"}, Said: "tell Dana Friday works"}
	pay, seen := send, send
	pay.Grave, seen.Spot = true, []byte("a picture")
	site := act.Question{Yes: "Open", Holds: "quux.example/board", Opens: true}
	leaks := act.Question{Yes: "Open", Holds: "quux.example/?said=the+rent+is+due", Opens: true}
	for name, c := range map[string]struct {
		way  Way
		told bool // they said so
		q    act.Question
		want bool
	}{
		"asked first, and they said so":         {WayAsk, true, send, false},
		"auto, and they said so":                {WayAuto, true, send, true},
		"auto, and they did not":                {WayAuto, false, send, false},
		"auto, and it pays":                     {WayAuto, true, pay, false},
		"auto, and it is known by its picture":  {WayAuto, true, seen, false},
		"auto, and a site is opened":            {WayAuto, false, site, true},
		"auto, and a site is told something":    {WayAuto, false, leaks, false},
		"full, and nobody said so":              {WayFull, false, send, true},
		"full, and it pays":                     {WayFull, false, pay, true},
		"asked first, and a site is opened too": {WayAsk, true, site, false},
	} {
		var said string
		var deed understand.Deed
		s := New(Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}, Told: func(_ context.Context, is string, d understand.Deed) bool { said, deed = is, d; return c.told }})
		s.asksBy(string(c.way), true)
		p := person{s, t.Context()}
		if got := p.goesAhead(t.Context(), c.q); got != c.want {
			t.Errorf("%s: it goes ahead: %v", name, got)
		}
		if said != "" && (said != send.Said || deed.Text != send.Text || deed.To != "Dana" || deed.Holds != send.Holds || len(deed.Files) != 1) {
			t.Errorf("%s: it is asked whether %q asks for %+v", name, said, deed)
		}
		new, no := act.App{Name: "Blorp"}, act.App{Name: "Diary"}
		s.lends("Diary", false)
		s.showsIt("Diary", true)
		free := c.way != WayAsk
		if p.Uses(new) != free || p.Sees(new) != free || p.Uses(no) || p.Sees(no) {
			t.Errorf("%s: a new app is used %v and seen %v, and one they said no to %v and %v", name, p.Uses(new), p.Sees(new), p.Uses(no), p.Sees(no))
		}
		if free {
			may, err := p.MayUse(t.Context(), "Max", new, true)
			sees, err2 := p.MaySee(t.Context(), "Max", new, true)
			never, err3 := p.MayUse(t.Context(), "Max", no, false)
			if !may || !sees || never || err != nil || err2 != nil || err3 != nil {
				t.Errorf("%s: may %v, sees %v, never %v (%v, %v, %v)", name, may, sees, never, err, err2, err3)
			}
		}
		if !c.want {
			continue // they are asked, and it waits for them
		}
		if a, err := p.Ask(t.Context(), c.q, nil); err != nil || !a.Yes || a.Of.Text != c.q.Text {
			t.Errorf("%s: the answer is %+v, %v", name, a, err)
		}
	}
	if s := New(Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}}); true {
		s.asksBy("auto", false)
		if (person{s, t.Context()}).goesAhead(t.Context(), send) {
			t.Error("nobody can tell whether they said so, and it goes ahead")
		}
	}
}

// Full access ends after an hour, and it is as before then. For good it stays, also the next time.
func TestFullAccessEnds(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	c := loadChoices(folder)
	now := time.Date(2026, 12, 29, 18, 0, 0, 0, time.UTC)
	is := func(what string, at time.Time, want Way) {
		t.Helper()
		for _, c := range []*choices{c, loadChoices(folder)} {
			if got, _ := c.way(at); got != want {
				t.Errorf("%s: it is %s, want %s", what, got, want)
			}
		}
	}
	set := func(to Way, until time.Time) {
		t.Helper()
		if err := c.setWay(to, until, now); err != nil {
			t.Fatal(err)
		}
	}
	is("at first", now, WayAsk)
	set(WayFull, now.Add(time.Hour))
	is("within the hour", now.Add(59*time.Minute), WayFull)
	is("after it", now.Add(61*time.Minute), WayAsk)
	set(WayAuto, time.Time{})
	set(WayFull, now.Add(time.Hour))
	set(WayFull, now.Add(2*time.Hour)) // they want another hour
	is("within two", now.Add(90*time.Minute), WayFull)
	is("after these", now.Add(3*time.Hour), WayAuto)
	set(WayFull, time.Time{})
	is("for good", now.Add(1000*time.Hour), WayFull)
	set(WayAsk, time.Time{})
	is("asked again", now, WayAsk)
}

// They choose it in the window. What is no way changes nothing.
func TestTheyChooseHowMuchTheyAreAsked(t *testing.T) {
	t.Parallel()
	var last Shows
	s := New(Options{System: &dana{}, Hands: desk(), Show: func(now Shows) { last = now }})
	s.early = false
	if s.now.Asks != (Asks{Way: WayAsk}) {
		t.Errorf("it begins with %+v", s.now.Asks)
	}
	s.Do(t.Context(), Does{Do: DoAsks, Text: "auto"})
	if last.Asks != (Asks{Way: WayAuto}) {
		t.Errorf("it is %+v", last.Asks)
	}
	s.Do(t.Context(), Does{Do: DoAsks, Text: "full"})
	if in := time.Until(time.UnixMilli(last.Asks.Until)); last.Asks.Way != WayFull || in < 59*time.Minute || in > time.Hour {
		t.Errorf("it is %+v, for %s", last.Asks, in)
	}
	s.Do(t.Context(), Does{Do: DoAsks, Text: "anything"})
	if last.Asks.Way != WayFull {
		t.Errorf("then it is %+v", last.Asks)
	}
	s.Do(t.Context(), Does{Do: DoAsks, Text: "full", Yes: true})
	if last.Asks != (Asks{Way: WayFull}) {
		t.Errorf("for good it is %+v", last.Asks)
	}
}
