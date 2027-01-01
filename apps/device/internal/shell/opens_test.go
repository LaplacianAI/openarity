package shell

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// withApps is a computer with some apps, the first of which is in front.
func withApps(names ...string) *pretend.Computer {
	var all []*pretend.Program
	for _, n := range names {
		all = append(all, &pretend.Program{App: act.App{Name: n}})
	}
	return pretend.New(all...)
}

// "Open Blender" is done here and no agent hears of it, typed or said aloud. Whoever goes on has
// all of it reach an agent, and the app is open by then.
//
//nolint:paralleltest // the key store is the process's
func TestAnAppOpensWithNoAgent(t *testing.T) {
	s, m := newTeam(t, func(r *run) { r.writes("a", "Here is a cube.") }), &mic{}
	on := withApps("Desk", "Blender 4.3", "Google Chrome", "Keychain Access")
	a := hearsOn(t, s, m, on)
	a.until("it knows the apps", func(Shows) bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.apps) == 4 })

	a.does(Does{Do: DoSay, Text: "open Chrome"})
	now := a.until("it is open", says("Opened Google Chrome"))
	equal(t, "it shows", lines(now), []string{"said open Chrome", "step This Mac: Opened Google Chrome"})

	a.until("a no would turn that round", func(Shows) bool { a.mu.Lock(); defer a.mu.Unlock(); return a.went.said == "open Chrome" })

	m.says("open Blender |2000")
	a.until("it is open", says("Opened Blender 4.3"))
	a.until("they are done", func(now Shows) bool { return !talks(now) })
	time.Sleep(100 * time.Millisecond)
	equal(t, "agents hear", s.heard(), nil)
	if got := on.Did(); !slices.Equal(got, []string{"launch Google Chrome", "launch Blender 4.3"}) {
		t.Errorf("it did %q", got)
	}

	m.says("open Chrome |300")
	a.until("it is open while they talk", says("Opened Google Chrome"))
	m.says("and make a cube |2000")
	s.until(t, "an agent has all of it", func() bool { return len(s.said) == 1 })
	equal(t, "agents hear", s.heard(), []string{"open Chrome and make a cube"})
}

// What an agent has to do goes to it as ever: what is no app here, what nobody works in, and what
// does not open. Nor does anything open where agents may not use this computer.
//
//nolint:paralleltest // the key store is the process's
func TestWhatDoesNotOpenGoesToAnAgent(t *testing.T) {
	s, m := newTeam(t, func(r *run) { r.writes("a", "I see.") }), &mic{}
	on := withApps("Desk", "Blender", "Keychain Access")
	a := hearsOn(t, s, m, on)
	a.until("it knows the apps", func(Shows) bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.apps) == 3 })
	want := []string{}
	for _, said := range []string{"open Figma", "open Keychain Access", "open the blender page"} {
		want = append(want, said)
		a.does(Does{Do: DoSay, Text: said})
		s.until(t, said, func() bool { return len(s.said) == len(want) })
	}
	a.mu.Lock()
	a.apps = append(a.apps, "Gone")
	a.mu.Unlock()
	m.says("open Gone |2000")
	want = append(want, "open Gone")
	s.until(t, "what does not open", func() bool { return len(s.said) == len(want) })
	a.does(Does{Do: DoMay})
	m.says("open Blender |300")
	m.says("|2000")
	want = append(want, "open Blender…")
	s.until(t, "what may not", func() bool { return len(s.said) == len(want) })
	a.until("why it is not opened is on show once", func(now Shows) bool {
		return slices.ContainsFunc(now.Talk, func(e Entry) bool { return e.Do == DoMay })
	})
	equal(t, "agents hear", s.heard(), want)
	if got := on.Did(); slices.ContainsFunc(got, func(d string) bool { return strings.Contains(d, "Blender") || strings.Contains(d, "Keychain") }) {
		t.Errorf("it did %q", got)
	}
}

// atFront is a computer that does something else as it is asked what is in front.
type atFront struct {
	act.Computer
	does func()
}

func (f *atFront) Front(ctx context.Context) (act.App, error) {
	f.does()
	return f.Computer.Front(ctx)
}

// They stop it as it opens. Then no agent opens it for them either.
//
//nolint:paralleltest // the key store is the process's
func TestAnAppThatIsStoppedGoesToNoAgent(t *testing.T) {
	s := newTeam(t, func(r *run) { r.writes("a", "I open it.") })
	apps := withApps("Desk", "Blender")
	on := &atFront{apps, func() {}}
	a := starts(t, s, func(o *Options) { o.Hands = on })
	knows := func() bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.apps) == 2 }
	for began := time.Now(); !knows(); time.Sleep(5 * time.Millisecond) { // nothing on show tells of it
		if time.Since(began) > 10*time.Second {
			t.Fatal("it does not know the apps")
		}
	}
	on.does = func() { a.stops(context.Background()) }
	a.says(t.Context(), "open Blender", false, nil)
	if heard := s.heard(); len(heard) != 0 || len(apps.Did()) != 0 {
		t.Errorf("agents hear %q, and it did %q", heard, apps.Did())
	}
}

// hearsOn is hears, at a computer.
func hearsOn(t *testing.T, s *team, m *mic, on act.Computer) *app {
	t.Helper()
	a := starts(t, s, func(o *Options) { o.Microphone, o.Ear, o.Hands = m, m, on })
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice != nil && now.Voice.On })
	m.says("|400")
	return a
}

// They talk, and the window in front of them goes along with their words, though nobody could tell
// whether it is about that. How long it all took is told, by names that say nothing of it.
//
//nolint:paralleltest // the key store is the process's
func TestTheirWindowGoesAlongAsTheyTalk(t *testing.T) {
	var mu sync.Mutex
	took := map[string]int{}
	s, m := newTeam(t, func(r *run) { r.writes("a", "I look."); r.writes("b", "Two new ones.") }), &mic{}
	a := starts(t, s, func(o *Options) {
		o.Microphone, o.Ear = m, m
		o.Took = func(what string, _ time.Duration) { mu.Lock(); defer mu.Unlock(); took[what]++ }
	})
	a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice != nil && now.Voice.On })
	m.says("|400")
	m.says("anything new |2000")
	a.until("they are answered", says("Two new ones."))
	if c := s.said[0].Computer; c == nil || !strings.Contains(c.Screen, "Priya Nair") {
		t.Errorf("an agent is shown %+v", c)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, what := range []string{"window ready", "a place to open", "its window goes along", "the first word"} {
		if took[what] != 1 {
			t.Errorf("it is told %d times how long %s took: %v", took[what], what, took)
		}
	}
}

// The window in front goes along with what they say aloud, whichever way that goes out: with its
// first words, once it was weighed, or where no app opens. What they type after that has none of it.
//
//nolint:paralleltest // the key store is the process's
func TestTheWindowGoesWithWhatTheySayAloud(t *testing.T) {
	for name, c := range map[string]struct {
		says  []string
		meant bool
	}{
		"its first words go out":    {says: []string{"|400 open the report |300", "|2000"}},
		"all of it goes out":        {says: []string{"|400 tell me what this says |2000"}},
		"it is weighed":             {says: []string{"|400 tell me what this says |2000"}, meant: true},
		"an app that does not open": {says: []string{"|400 open Gone |300", "|2000"}},
	} {
		t.Run(name, func(t *testing.T) {
			s, m := newTeam(t, func(r *run) { r.writes("1", "Yes.") }), &mic{}
			a := starts(t, s, func(o *Options) {
				o.Microphone, o.Ear = m, m
				o.Hands = pretend.New(&pretend.Program{App: act.App{Name: "Notes"}, Draw: func() []screen.Item {
					return []screen.Item{{Kind: screen.Window, Name: "Notes", Parent: -1, Enabled: true, W: 900, H: 600}, {Kind: screen.Button, Name: "Zibble", Enabled: true, X: 10, Y: 30, W: 200, H: 20}}
				}})
				if c.meant {
					o.Meant = func(context.Context, string, bool) bool { return true }
				}
			})
			a.does(Does{Do: DoApp, Text: "Notes", Yes: true})
			a.does(Does{Do: DoHear, Yes: true})
			a.until("it hears them", func(now Shows) bool { return now.Voice != nil && now.Voice.On })
			a.change(func() { a.apps, a.looked = []string{"Notes", "Gone"}, time.Now() })
			for _, say := range c.says {
				m.says(say)
			}
			shown := func(i int) bool {
				s.mu.Lock()
				defer s.mu.Unlock()
				return s.said[i].Computer != nil && strings.Contains(s.said[i].Computer.Screen, "Zibble")
			}
			s.until(t, "an agent hears it", func() bool { return len(s.said) == 1 })
			if !shown(0) {
				t.Errorf("the window did not go along: %+v", s.said[0].Computer)
			}
			a.does(Does{Do: DoSay, Text: "how are you"})
			s.until(t, "an agent hears what they type", func() bool { return len(s.said) == 2 })
			if shown(1) {
				t.Error("it goes along with what they type as well")
			}
		})
	}
}
