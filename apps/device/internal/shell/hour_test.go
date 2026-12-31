package shell

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/reel"
)

// While it hears them it keeps what is on the screen, and an agent gets of it what they speak of.
// Muted it keeps nothing more. They choose how much, or have it forgotten.
//
//nolint:paralleltest // the key store is the process's
func TestTheySpeakOfWhatTheySaw(t *testing.T) {
	folder := t.TempDir()
	hour, err := reel.New(filepath.Join(folder, "hour"))
	if err != nil {
		t.Fatal(err)
	}
	d := pretend.NewDrawing()
	d.Title = "The red ball"
	s, m := newTeam(t, func(r *run) { r.writes("a", "It was red.") }), &mic{}
	var told []string
	a := starts(t, s, func(o *Options) {
		o.Microphone, o.Ear, o.Hands, o.Folder, o.Reel = m, m, pretend.New(&d.Program), folder, hour
		o.Which = func(_ context.Context, _ string, all []string) (int, bool) { told = all; return 0, true }
	})
	a.until("it begins with ten minutes", func(now Shows) bool { return now.Hour != nil && now.Hour.Minutes == usually })
	kept := func(what string, is func(n int) bool) {
		t.Helper()
		for began := time.Now(); ; time.Sleep(20 * time.Millisecond) {
			n, _ := hour.Has()
			if is(n) {
				return
			}
			if time.Since(began) > 10*time.Second {
				t.Fatalf("%s: there are %d", what, n)
			}
		}
	}
	a.does(Does{Do: DoApp, Text: "Blender", Yes: true})
	a.does(Does{Do: DoSees, Text: "Blender", Yes: true})
	time.Sleep(1200 * time.Millisecond)
	if n, _ := hour.Has(); n != 0 {
		t.Errorf("it is muted, and keeps %d", n)
	}
	a.does(Does{Do: DoSees, Text: "Blender"})
	a.does(Does{Do: DoHear, Yes: true})
	time.Sleep(1200 * time.Millisecond)
	if n, _ := hour.Has(); n != 0 {
		t.Errorf("agents may use it and not see it, and it keeps %d", n)
	}
	a.does(Does{Do: DoSees, Text: "Blender", Yes: true})
	kept("it hears them", func(n int) bool { return n == 1 })
	a.does(Does{Do: DoSay, Text: "what was that a moment ago"})
	a.until("they are answered", says("It was red."))
	c := s.said[0].Computer
	if c == nil || len(c.Picture) == 0 || !strings.Contains(c.Screen, "The red ball, in Blender, as it was") {
		t.Errorf("an agent is shown %+v", c)
	}
	if len(told) != 1 || !strings.HasPrefix(told[0], "Blender: The red ball, ") {
		t.Errorf("it is asked about %q", told)
	}
	if n, title := 0, "What is on your screen is kept"; true {
		a.change(func() {
			for _, e := range a.now.Talk {
				if e.Title == title {
					n++
				}
			}
		})
		if n != 1 || !a.choices.tellsKeeps() {
			t.Errorf("it is said %d times after they spoke again, and before they put it away", n)
		}
	}
	a.does(Does{Do: DoTold})
	a.until("it is put away", func(now Shows) bool { return !slices.ContainsFunc(now.Talk, onceNote) })
	kept("that is kept", func(int) bool { return !loadChoices(folder).tellsKeeps() })
	for i, sees := range []bool{false, true} { // agents may not see that app any more, and then they may
		a.does(Does{Do: DoSees, Text: "Blender", Yes: sees})
		a.does(Does{Do: DoSay, Text: "what was that a moment ago"})
		s.until(t, "it is said", func() bool { return len(s.said) == 2+i })
		s.mu.Lock()
		c := s.said[1+i].Computer
		s.mu.Unlock()
		if got := c != nil && strings.Contains(c.Screen, "as it was"); got != sees {
			t.Errorf("agents may see it: %v, and are shown %+v", sees, c)
		}
	}
	a.does(Does{Do: DoSay, Text: "what is this"})
	s.until(t, "it is said", func() bool { return len(s.said) == 4 })
	if c := s.said[3].Computer; c != nil && strings.Contains(c.Screen, "before") {
		t.Errorf("what is there now goes with %+v", c)
	}
	a.does(Does{Do: DoForgets})
	kept("it is forgotten", func(n int) bool { return n == 0 })
	kept("it goes on from there", func(n int) bool { return n == 1 })
	a.does(Does{Do: DoUnlink})
	a.until("it is signed out", func(now Shows) bool { return now.Linked == nil })
	kept("the next team has none of it", func(n int) bool { return n == 0 })
	a.does(Does{Do: DoKeeps, Text: "0"})
	a.until("nothing is kept", func(now Shows) bool { return now.Hour.Minutes == 0 })
	for _, wrong := range []string{"-1", "61", "all"} {
		a.keepsFor(wrong)
	}
	if hour.On() || loadChoices(folder).keeps() != 0 {
		t.Errorf("it is on: %v, and the next time %d minutes are kept", hour.On(), loadChoices(folder).keeps())
	}
}

// What they are told once stays, though it cannot be kept that they were, and then they hear why.
func TestTheyAreToldThoughItCannotBeKept(t *testing.T) {
	t.Parallel()
	block := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(block, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		path   string
		failed bool
	}{
		"it is kept":   {filepath.Join(t.TempDir(), "choices.json"), false},
		"it cannot be": {filepath.Join(block, "choices.json"), true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &Shell{early: true, off: true, choices: &choices{path: c.path}} // early: there is no window to show it in
			s.tellsOfHour()
			s.tellsOfHour()
			s.begins("hello", true)
			if n := len(s.now.Talk); n != 2 || !onceNote(s.now.Talk[0]) {
				t.Fatalf("there is %+v", s.now.Talk)
			}
			for range talkMost {
				s.enter(Entry{Kind: Step})
			}
			if len(s.now.Talk) != talkMost || !onceNote(s.now.Talk[0]) {
				t.Fatalf("after much was done there is %+v", s.now.Talk[0])
			}
			s.putsAway()
			failed := slices.ContainsFunc(s.now.Talk, func(e Entry) bool { return strings.HasPrefix(e.Text, "That holds only until") })
			if failed != c.failed || slices.ContainsFunc(s.now.Talk, onceNote) {
				t.Errorf("there is %+v", s.now.Talk)
			}
		})
	}
}

func TestHowLongAgo(t *testing.T) {
	t.Parallel()
	for d, want := range map[time.Duration]string{40 * time.Second: "40 seconds ago", 3 * time.Minute: "3 minutes ago", 2 * time.Hour: "2 hours ago"} {
		if got := since(d); got != want {
			t.Errorf("%s is %q", d, got)
		}
	}
	if got := cutTo("ääää", 3); got != "äää…" {
		t.Errorf("it is cut to %q", got)
	}
}

// An agent works, and a window pops up. It is told of that, and they see that it was.
//
//nolint:paralleltest // the key store is the process's
func TestAnAgentHearsOfWhatPopsUp(t *testing.T) {
	folder := t.TempDir()
	hour, err := reel.New(filepath.Join(folder, "hour"))
	if err != nil {
		t.Fatal(err)
	}
	d := pretend.NewDrawing()
	goes := make(chan struct{})
	s, m := newTeam(t, func(r *run) {
		if r.asked != "render it" {
			return
		}
		r.does("scroll down")
		r.sees()
		<-goes
		r.writes("a", "Rendered.")
	}), &mic{}
	on := pretend.New(&d.Program)
	asked := make(chan [3]string, 9)
	var muted atomic.Bool
	mutes := func() {}
	a := starts(t, s, func(o *Options) {
		o.Microphone, o.Ear, o.Hands, o.Reel = m, m, on, hour
		o.Matters = func(_ context.Context, asks, was, is string) bool {
			if muted.Load() {
				mutes()
			}
			asked <- [3]string{asks, was, is}
			return true
		}
	})
	a.does(Does{Do: DoApp, Text: "Blender", Yes: true})
	a.does(Does{Do: DoSees, Text: "Blender", Yes: true})
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice != nil && now.Voice.On })
	mutes = func() { a.change(func() { a.now.Voice.On = false }) }
	a.does(Does{Do: DoSay, Text: "render it"})
	a.until("it scrolled", func(now Shows) bool {
		return slices.ContainsFunc(now.Talk, func(e Entry) bool { return e.Kind == Step })
	})
	time.Sleep(3500 * time.Millisecond) // that is not of the step any more
	on.Change(func() { d.Title, d.Shapes[0].X = "Error", 200 })
	a.until("they see that it is told", func(now Shows) bool {
		return slices.ContainsFunc(now.Talk, func(e Entry) bool { return e.Text == "Told your agent that something is new on the screen" })
	})
	if got := <-asked; got[0] != "render it" || !strings.Contains(got[1], "Untitled") || !strings.Contains(got[2], "Error") {
		t.Errorf("it is asked about %q", got)
	}
	last := s.said[len(s.said)-1]
	if !last.OnlyAtWork || last.Computer == nil || last.Computer.Screen != "" || strings.Contains(last.Text, "Error") {
		t.Errorf("its agent is told %+v", last)
	}
	// Muted as it is weighed, nobody is told.
	muted.Store(true)
	time.Sleep(5500 * time.Millisecond)
	n := len(s.heard())
	on.Change(func() { d.Title, d.Shapes[0].X = "Another", 40 })
	<-asked
	time.Sleep(300 * time.Millisecond)
	if got := s.heard(); len(got) != n {
		t.Errorf("muted, they are told %q", got[n:])
	}
	close(goes)
	a.until("it goes on", says("Rendered."))
}
