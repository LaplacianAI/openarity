package shell

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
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
	a.until("it knows the apps", func(Shows) bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.apps) == 2 })
	on.does = func() { a.stops(context.Background()) }
	a.says(t.Context(), "open Blender", false)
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
