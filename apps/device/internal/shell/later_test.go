package shell

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
)

// keeps is a session with one kept question, and what came of it.
type keeps struct {
	*Shell
	mu   sync.Mutex
	k    *session.Kept
	puts func(ctx context.Context) (act.Answer, error)
	all  []string
}

func (w *keeps) Next() *session.Kept {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.k
}

func (w *keeps) Keeps(k *session.Kept) bool { return w.Next() == k }

func (w *keeps) AsksAgain(ctx context.Context, _ *session.Kept) (act.Answer, error) {
	a, err := w.puts(ctx)
	if err == nil {
		w.ends()
	}
	if err == nil && !a.Yes {
		w.is("no")
	}
	return a, err
}

func (w *keeps) GoesOn(context.Context, *session.Kept) error {
	w.is("goes on")
	return nil
}

// ends is that it is kept no more.
func (w *keeps) ends() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.k = nil
}

func (w *keeps) is(what string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.all = append(w.all, what)
}

func (w *keeps) so() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(w.all, ", ")
}

// What nobody answered is asked again once they are back, with whose it is and when that was. It gives way to any other
// question, and comes back after it. It goes with what it was kept for, and no way to be asked less answers it.
func TestWhatIsKeptIsAskedOnceTheyAreBack(t *testing.T) {
	t.Parallel()
	press := func(d Does) func(*testing.T, atTime, *dana, *keeps) {
		return func(t *testing.T, at atTime, _ *dana, _ *keeps) {
			t.Helper()
			is := at.ask()
			if is == nil {
				t.Fatal("they are back, and not asked")
			}
			time.Sleep(time.Second)
			d.Ask, d.MS = is.ID, 1000
			at.presses(d)
		}
	}
	for name, c := range map[string]struct {
		then func(t *testing.T, at atTime, d *dana, w *keeps) // once they are back
		want string
	}{
		"they say yes": {press(Does{Yes: true}), "goes on"},
		"they say no":  {press(Does{}), "no"},
		"they leave it open": {func(t *testing.T, at atTime, d *dana, w *keeps) {
			d.idle.Store(int64(time.Hour)) // it stays on show, as long as it is not locked
			time.Sleep(time.Hour)
			press(Does{Yes: true})(t, at, d, w)
		}, "goes on"},
		"they lock it once more": {func(t *testing.T, at atTime, d *dana, w *keeps) {
			d.locked.Store(true)
			time.Sleep(time.Minute)
			if at.ask() != nil {
				t.Error("they are asked at a locked screen")
			}
			d.locked.Store(false)
			time.Sleep(time.Minute)
			press(Does{Yes: true})(t, at, d, w)
		}, "goes on"},
		"another agent asks something": {func(t *testing.T, at atTime, d *dana, w *keeps) {
			got := make(chan act.Answer, 1)
			go func() {
				a, _ := person{at.Shell, t.Context()}.Ask(t.Context(), act.Question{Text: "Archive it?", Yes: "Archive"}, nil)
				got <- a
			}()
			time.Sleep(3 * time.Second)
			if is := at.ask(); is == nil || is.Title != "Archive it?" {
				t.Errorf("they are asked %+v", is)
			}
			press(Does{Yes: true})(t, at, d, w)
			if a := <-got; !a.Yes {
				t.Errorf("that was answered %+v", a)
			}
			time.Sleep(5 * time.Second)
			press(Does{Yes: true})(t, at, d, w)
		}, "goes on"},
		"they talk as it is asked": {func(t *testing.T, at atTime, d *dana, w *keeps) {
			d.locked.Store(true)
			time.Sleep(time.Minute)
			at.change(func() { at.talking = make(chan struct{}) })
			d.locked.Store(false)
			time.Sleep(time.Minute)
			if at.ask() != nil {
				t.Error("they are asked in the middle of what they say")
			}
			at.change(func() { at.talking = nil })
			time.Sleep(time.Minute)
			press(Does{Yes: true})(t, at, d, w)
		}, "goes on"},
		"it is kept no more": {func(t *testing.T, at atTime, _ *dana, w *keeps) {
			w.ends()
			time.Sleep(2 * time.Second)
			if at.ask() != nil {
				t.Error("they are asked still")
			}
		}, ""},
		"they want to be asked nothing since": {func(t *testing.T, at atTime, d *dana, w *keeps) {
			d.locked.Store(true)
			time.Sleep(time.Minute)
			if err := at.choices.setWay(WayFull, time.Time{}, time.Now()); err != nil {
				t.Fatal(err)
			}
			d.locked.Store(false)
			time.Sleep(time.Minute)
			press(Does{Yes: true})(t, at, d, w) // it is as old as before
		}, "goes on"},
		"agents may not use it any more": {func(t *testing.T, at atTime, _ *dana, _ *keeps) {
			at.change(func() { at.now.May = false })
			time.Sleep(5 * time.Second)
			if at.ask() != nil {
				t.Error("they are asked, though no agent could do it")
			}
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				at, d := atDesk()
				d.locked.Store(true)
				asked := time.Now()
				w := &keeps{k: &session.Kept{Agent: "Max"}}
				ctx, stop := context.WithCancel(t.Context())
				defer func() { stop(); synctest.Wait() }()
				p := person{at.Shell, ctx}
				w.puts = func(ctx context.Context) (act.Answer, error) {
					return p.Ask(ctx, act.Question{Text: "Send it?", Yes: "Send", Asked: asked, Agent: "Max"}, nil)
				}
				if p.There() {
					t.Error("somebody is there, at a locked screen")
				}
				go at.asksLater(ctx, w)
				time.Sleep(3 * time.Hour)
				if at.ask() != nil {
					t.Error("they are asked while they are away")
				}
				d.locked.Store(false)
				time.Sleep(3 * time.Second)
				if is := at.ask(); is == nil || is.Title != "Send it?" || !strings.HasPrefix(is.Small, "Max asked this today at ") {
					t.Fatalf("they are back, and are asked %+v", is)
				}
				c.then(t, at, d, w)
				time.Sleep(time.Minute)
				if got := w.so(); got != c.want {
					t.Errorf("its agent is told %q, want %q", got, c.want)
				}
				if is := at.ask(); is != nil {
					t.Errorf("they are asked still: %+v", is)
				}
			})
		})
	}
}

// Another wish is no yes. What they asked for instead goes to their agents as all that they say does.
func TestAnotherWishInPlaceOfAYes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		at, _ := atDesk()
		w := &keeps{k: &session.Kept{Agent: "Max"}, puts: func(context.Context) (act.Answer, error) {
			return act.Answer{Said: "Archive it instead"}, nil
		}}
		ctx, stop := context.WithCancel(t.Context())
		defer func() { stop(); synctest.Wait() }()
		go at.asksLater(ctx, w)
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if got := w.so(); got != "no" {
			t.Errorf("its agent is told %q", got)
		}
		at.mu.Lock()
		defer at.mu.Unlock()
		if at.now.Kept != "Archive it instead" { // no agent is there to hear it, so it is kept for them
			t.Errorf("what they said is lost: %+v", at.now)
		}
	})
}

// Somebody who paused is taken to be away, and is asked once they are back. What is on show by then stays. Nobody is
// asked for work that no agent may do.
func TestWhoIsThereToBeAsked(t *testing.T) {
	t.Parallel()
	at, d := atDesk()
	if p := (person{Shell: at.Shell}); !p.There() || !at.canAsk() {
		t.Error("they are there, and are not asked")
	}
	if d.idle.Store(int64(pauses)); at.canAsk() || !at.mayStand() {
		t.Error("they paused, and are asked, or what they were asked is gone")
	}
	d.idle.Store(0)
	if at.change(func() { at.now.May = false }); at.canAsk() {
		t.Error("they are asked, and no agent may use it")
	}
}

// To "may your agents use this?" they say something else. That is neither, and whoever asked can tell.
func TestSomethingElseToLeave(t *testing.T) {
	t.Parallel()
	for name, ask := range map[string]func(person, context.Context) (bool, error){
		"to use": func(p person, ctx context.Context) (bool, error) {
			return p.MayUse(ctx, "Max", act.App{Name: "Notes"}, false)
		},
		"to see": func(p person, ctx context.Context) (bool, error) {
			return p.MaySee(ctx, "Max", act.App{Name: "Notes"}, false)
		},
	} {
		for said, want := range map[string]bool{"open the calendar": true, "no": false} {
			synctest.Test(t, func(t *testing.T) {
				at, _ := atDesk()
				ctx, other := session.Asking(t.Context())
				over := make(chan struct{})
				go func() {
					defer close(over)
					if may, err := ask(person{at.Shell, t.Context()}, ctx); may || err != nil {
						t.Errorf("%s, %q: %v, %v", name, said, may, err)
					}
				}()
				is := at.ask()
				if is == nil {
					t.Fatalf("%s: they are not asked", name)
				}
				time.Sleep(time.Second)
				at.answers(said, Does{Ask: is.ID, MS: 1000}, false)
				if <-over; other() != want {
					t.Errorf("%s, %q: something else %v, want %v", name, said, other(), want)
				}
			})
		}
	}
}
