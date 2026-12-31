package shell

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// How much they are asked, by the way they chose. An app they said no to stays out in each of them.
func TestTheWaysOfAsking(t *testing.T) {
	t.Parallel()
	send := act.Question{Text: "“Friday works.” Send it to Dana?", Yes: "Send", To: "Cc Dana", Whom: []string{"Dana"}, Sends: true, Holds: "Friday works.", Files: []string{"plan.pdf"}, Set: []string{"Everyone: on"}, Said: "tell Dana Friday works"}
	pay, seen, nobody, button := send, send, send, send
	pay.Grave, seen.Spot, nobody.Whom = true, []byte("a picture"), nil
	button.Whom, button.Sends = nil, false
	site := act.Question{Yes: "Open", Holds: "quux.example/board", Opens: true}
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
		"auto, and a site is opened":            {WayAuto, true, site, false},
		"auto, and nobody sees who gets it":     {WayAuto, true, nobody, false},
		"auto, and it goes to nobody":           {WayAuto, true, button, true},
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
		if said != "" && (said != send.Said || deed.Text != send.Text || !slices.Equal(deed.To, c.q.Whom) || deed.Holds != send.Holds || len(deed.Files) != 1 || len(deed.Set) != 1) {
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
	set(WayAuto, time.Time{})
	set(WayFull, now.Add(time.Hour))
	if err := c.asksAgain(); err != nil {
		t.Fatal(err)
	}
	is("linked to nobody", now, WayAsk)
	c.goFor("one")
	set(WayFull, time.Time{})
	if c.goFor("one"); true {
		is("the same team", now, WayFull)
	}
	c.goFor("another")
	if got, _ := c.way(now); got != WayAsk {
		t.Errorf("another team's agents have %s", got)
	}
}

// A computer that slept has a clock that stood still. It is the one on the wall that counts.
func TestFullAccessEndsThoughItSlept(t *testing.T) {
	t.Parallel()
	c, now := loadChoices(""), time.Now()
	if err := c.setWay(WayFull, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if c.Until != c.Until.Round(0) {
		t.Error("it is kept by the clock that stands still")
	}
}

// Where it ends by itself that is on show, also if this app was started anew meanwhile.
func TestItShowsThatFullAccessEnded(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		folder := t.TempDir()
		s := New(Options{System: &dana{}, Hands: desk(), Folder: folder, Show: func(Shows) {}})
		s.asksBy("full", false)
		time.Sleep(30 * time.Minute)
		next := New(Options{System: &dana{}, Hands: desk(), Folder: folder, Show: func(Shows) {}})
		way := func(s *Shell) Way { s.mu.Lock(); defer s.mu.Unlock(); return s.now.Asks.Way }
		if way(s) != WayFull || way(next) != WayFull {
			t.Errorf("after half an hour it is %s, and %s", way(s), way(next))
		}
		time.Sleep(31 * time.Minute)
		if way(s) != WayAsk || way(next) != WayAsk {
			t.Errorf("after an hour it is %s, and %s", way(s), way(next))
		}
	})
}

// They choose it in the window. What is no way changes nothing.
func TestTheyChooseHowMuchTheyAreAsked(t *testing.T) {
	t.Parallel()
	s := New(Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}})
	if s.now.Asks != (Asks{Way: WayAsk}) {
		t.Errorf("it begins with %+v", s.now.Asks)
	}
	s.Do(t.Context(), Does{Do: DoAsks, Text: "auto"})
	if s.now.Asks != (Asks{Way: WayAuto}) {
		t.Errorf("it is %+v", s.now.Asks)
	}
	s.Do(t.Context(), Does{Do: DoAsks, Text: "full"})
	if in := time.Until(time.UnixMilli(s.now.Asks.Until)); s.now.Asks.Way != WayFull || in < 59*time.Minute || in > time.Hour {
		t.Errorf("it is %+v, for %s", s.now.Asks, in)
	}
	s.Do(t.Context(), Does{Do: DoAsks, Text: "anything"})
	if s.now.Asks.Way != WayFull {
		t.Errorf("then it is %+v", s.now.Asks)
	}
	s.Do(t.Context(), Does{Do: DoAsks, Text: "full", Yes: true})
	if s.now.Asks != (Asks{Way: WayFull}) {
		t.Errorf("for good it is %+v", s.now.Asks)
	}
}

// That one team's agents ask nothing is nothing to another's: once this computer is linked to that,
// they are asked as at first, and see so.
//
//nolint:paralleltest // the key store is the process's
func TestAnotherTeamAsksAsAtFirst(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "choices.json"), []byte(`{"apps":{},"for":"https://other.example Other","way":"full"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := starts(t, newTeam(t, func(*run) {}), func(o *Options) { o.Folder = folder })
	a.until("they are asked", func(now Shows) bool { return now.Linked != nil && now.Asks.Way == WayAsk })
}
