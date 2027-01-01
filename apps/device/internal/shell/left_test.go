package shell

import (
	"context"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/reel"
)

func left(l Left) func(Shows) bool { return func(now Shows) bool { return now.Left == l } }

func kept(r *reel.Reel) int {
	n, _ := r.Has()
	return n
}

// knows is that the lists were read.
func knows(now Shows) bool {
	return now.Alone != nil && len(now.Alone.Watches)+len(now.Alone.Times) > 0
}

// They quit while an agent is at work and it hears them. All of that ends, and what they wait for goes on. Once
// something begins the app is back, and muted.
//
//nolint:paralleltest // the key store is the process's
func TestTheyQuitAndItLooksOn(t *testing.T) {
	hour, err := reel.New(filepath.Join(t.TempDir(), "hour"))
	if err != nil {
		t.Fatal(err)
	}
	works := make(chan struct{})
	defer close(works)
	s, m := newTeam(t, func(r *run) {
		if r.id == "r1" {
			_ = r.sees()
			<-works
		}
	}), &mic{}
	s.looksFor = []agents.Watcher{{ID: "w", Name: "Mails", Source: "window", Place: "Mail", Every: 60}}
	d, drawing := &dana{}, pretend.NewDrawing()
	var hears, decides atomic.Int32 // how many of each run
	model := func(job providers.Job, n *atomic.Int32) Model {
		return Model{Job: job, Run: func(ctx context.Context, _ func(at, of int64, waits error)) error {
			n.Add(1)
			defer n.Add(-1)
			<-ctx.Done()
			return nil
		}}
	}
	a := starts(t, s, func(o *Options) {
		o.System, o.Hands, o.Microphone, o.Ear, o.Reel = d, pretend.New(&drawing.Program), m, m, hour
		o.Models = []Model{model(providers.Hears, &hears), model(providers.Decides, &decides)}
	})
	run := func(what string, h, dec int32) {
		t.Helper()
		for began := time.Now(); hears.Load() != h || decides.Load() != dec; time.Sleep(5 * time.Millisecond) {
			if time.Since(began) > 5*time.Second {
				t.Fatalf("%s: %d hear and %d decide, want %d and %d", what, hears.Load(), decides.Load(), h, dec)
			}
		}
	}
	a.does(Does{Do: DoApp, Text: "Blender", Yes: true})
	a.does(Does{Do: DoSees, Text: "Blender", Yes: true})
	a.does(Does{Do: DoHear, Yes: true})
	a.does(Does{Do: DoSay, Text: "wait for me"})
	a.until("all of it is on", func(now Shows) bool {
		return knows(now) && now.Alone.Stays && now.Alone.After && now.Busy && now.Voice.On
	})
	run("it is open", 1, 1)
	for began := time.Now(); kept(hour) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Since(began) > 10*time.Second {
			t.Fatal("nothing of the screen is kept")
		}
	}

	a.does(Does{Do: DoLeave})
	now := a.until("they quit it", left(LeftQuiet))
	if now.Voice.On || len(now.Talk) != 0 || now.Ask != nil {
		t.Errorf("it goes on with %+v", now)
	}
	s.until(t, "the agent is asked to end", func() bool { return slices.Contains(s.stopped, "r1") })
	run("they quit it", 0, 1)
	for began := time.Now(); kept(hour) != 0; time.Sleep(5 * time.Millisecond) {
		if time.Since(began) > 5*time.Second {
			t.Fatal("their screen is kept still")
		}
	}
	ons := m.ons.Load()
	a.does(Does{Do: DoHear, Yes: true})

	d.idle.Store(int64(pauses))
	s.change(func() { s.due = []agents.Scheduled{{ID: "s", Name: "Report", Agent: "Max", Next: time.Now()}} })
	a.times.Changed()
	now = a.until("it is back as something begins", left(""))
	if now.Voice.On || m.ons.Load() != ons {
		t.Error("it hears them, and nobody said so")
	}
	a.until("they see what began", says("“Report” began."))
	run("it is back", 1, 1)
}

// Where nothing is left to go on for it ends, and so it does once that is so.
//
//nolint:paralleltest // the key store is the process's
func TestNothingIsLeftToGoOnFor(t *testing.T) {
	watcher := func(paused bool) []agents.Watcher {
		return []agents.Watcher{{ID: "w", Name: "Mails", Source: "window", Place: "Mail", Every: 60, Paused: paused}}
	}
	for name, c := range map[string]struct {
		has    []agents.Watcher
		before *Does // what they do before they quit
		then   func(*team, *app)
		want   Left // as they quit
	}{
		"all is off":                       {has: watcher(true), want: LeftOver},
		"they want it to end with it":      {has: watcher(false), before: &Does{Do: DoAfter}, want: LeftOver},
		"agents may not use it":            {has: watcher(false), before: &Does{Do: DoMay}, want: LeftOver},
		"it is switched off elsewhere":     {watcher(false), nil, func(s *team, a *app) { s.change(func() { s.looksFor = watcher(true) }); a.looking.Changed() }, LeftQuiet},
		"this computer is signed out":      {watcher(false), nil, func(_ *team, a *app) { a.does(Does{Do: DoUnlink}) }, LeftQuiet},
		"they said so before, and not now": {watcher(false), &Does{Do: DoAfter, Yes: true}, func(_ *team, a *app) { a.does(Does{Do: DoAfter}) }, LeftQuiet},
	} {
		s := newTeam(t, func(*run) {})
		s.looksFor = c.has
		a := starts(t, s, nil)
		a.until(name+": it is known", knows)
		if c.before != nil {
			a.does(*c.before)
			a.until(name+": it is so", func(now Shows) bool { return now.Alone.Stays == (c.want == LeftQuiet) })
		}
		a.does(Does{Do: DoLeave})
		a.until(name+": they quit", left(c.want))
		if c.then != nil {
			c.then(s, a)
			a.until(name+": then it ends", left(LeftOver))
		}
	}
}

// It was started anew while they had quit it. It stays out of sight, and waits for the lists before it ends.
//
//nolint:paralleltest // the key store is the process's
func TestItBeginsOutOfSight(t *testing.T) {
	quietly := func(o *Options) { o.Quiet = true }
	s := newTeam(t, func(*run) {})
	s.looksFor = []agents.Watcher{{ID: "w", Name: "Mails", Source: "window", Place: "Mail", Every: 60}}
	a := starts(t, s, quietly)
	if now := a.until("it is known", knows); now.Left != LeftQuiet {
		t.Errorf("it stands as %q", now.Left)
	}
	a.seen.Lock()
	for _, now := range a.all {
		if now.Left == "" {
			t.Error("it was on show before they opened it")
		}
	}
	a.seen.Unlock()
	a.does(Does{Do: DoBack})
	a.until("they opened it", left(""))

	none := newTeam(t, func(*run) {})
	starts(t, none, quietly).until("there is nothing to look for", left(LeftOver))

	keyring.MockInit()
	starts(t, nil, quietly).until("it is linked to nobody", left(LeftOver))
}

// Whatever they have to see has the app back.
func TestWhatIsToBeSeenHasItBack(t *testing.T) {
	t.Parallel()
	for name, does := range map[string]func(context.Context, *Shell){
		"something is found": func(_ context.Context, s *Shell) {
			s.looksAt().Found(agents.Watcher{Name: "W"}, "New there: “a”", agents.Begun{Run: "r"}, nil)
		},
		"something is found, and nothing began": func(_ context.Context, s *Shell) {
			s.looksAt().Found(agents.Watcher{Name: "W"}, "New there: “a”", agents.Begun{Outcome: "skipped_cap"}, nil)
		},
		"something begins": func(_ context.Context, s *Shell) {
			atTime{s}.Began(agents.Scheduled{Name: "S"}, agents.Begun{Run: "r"}, nil)
		},
		"a question": func(ctx context.Context, s *Shell) { _, _ = s.puts(ctx, &Ask{Title: "Send it?"}, act.Question{}, nil) },
		"a watcher that cannot look": func(_ context.Context, s *Shell) {
			s.looksAt().tells(agents.Watcher{ID: "1", Name: "W"}, act.NotAllowedError("Mail"))
		},
	} {
		at, _ := atDesk()
		s := at.Shell
		s.mu.Lock()
		s.now.Left = LeftQuiet
		s.mu.Unlock()
		ctx, over := context.WithCancel(t.Context())
		over()
		does(ctx, s)
		want := Left("")
		if name == "a watcher that cannot look" { // it can wait until they are back
			want = LeftQuiet
		}
		if s.now.Left != want {
			t.Errorf("%s: it stands as %q, want %q", name, s.now.Left, want)
		}
	}
}

// It is muted in the same moment, whatever the microphone takes to go off: nothing of their screen is kept from
// then on, which goes by that.
func TestItIsMutedAsTheyQuit(t *testing.T) {
	t.Parallel()
	at, _ := atDesk()
	s := at.Shell
	s.now.Voice = &Voice{On: true, Talks: true, Words: "send it"}
	s.alone.watchers = []agents.Watcher{{ID: "w"}}
	if !s.listening() {
		t.Fatal("it does not hear them to begin with")
	}
	s.theyQuit(t.Context())
	if s.listening() || *s.now.Voice != (Voice{}) || s.now.Left != LeftQuiet {
		t.Errorf("they quit, and it stands as %+v, %q", *s.now.Voice, s.now.Left)
	}
}
