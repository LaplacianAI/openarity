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

// goings is what came of each kept question.
type goings struct {
	mu  sync.Mutex
	all []string
}

func (w *goings) GoesOn(_ context.Context, k session.Kept) error {
	w.is("goes on: " + k.Agent)
	return nil
}
func (w *goings) Drops(k session.Kept) { w.is("drops: " + k.Agent) }

func (w *goings) is(what string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.all = append(w.all, what)
}

func (w *goings) so() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(w.all, ", ")
}

// What nobody answered is asked again once they are back, with when that was. It gives way to any other question,
// and comes back after it. What they say to it is told, and all of it is gone once they stop everything, quit, or
// a day went by.
func TestWhatIsKeptIsAskedOnceTheyAreBack(t *testing.T) {
	t.Parallel()
	press := func(d Does) func(*testing.T, atTime, *dana) {
		return func(t *testing.T, at atTime, _ *dana) {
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
		then func(t *testing.T, at atTime, d *dana) // once they are back
		want string
	}{
		"they say yes": {press(Does{Yes: true}), "goes on: Max"},
		"they say no":  {press(Does{}), "drops: Max"},
		"they leave it open": {func(t *testing.T, at atTime, d *dana) {
			d.idle.Store(int64(time.Hour)) // it stays on show, as long as it is not locked
			time.Sleep(time.Hour)
			press(Does{Yes: true})(t, at, d)
		}, "goes on: Max"},
		"they lock it once more": {func(t *testing.T, at atTime, d *dana) {
			d.locked.Store(true)
			time.Sleep(time.Minute)
			if at.ask() != nil {
				t.Error("they are asked at a locked screen")
			}
			d.locked.Store(false)
			time.Sleep(time.Minute)
			press(Does{Yes: true})(t, at, d)
		}, "goes on: Max"},
		"another agent asks something": {func(t *testing.T, at atTime, d *dana) {
			got := make(chan act.Answer, 1)
			go func() {
				a, _ := person{at.Shell, t.Context()}.Ask(t.Context(), act.Question{Text: "Archive it?", Yes: "Archive"}, nil)
				got <- a
			}()
			time.Sleep(3 * time.Second)
			if is := at.ask(); is == nil || is.Title != "Archive it?" {
				t.Errorf("they are asked %+v", is)
			}
			press(Does{Yes: true})(t, at, d)
			if a := <-got; !a.Yes {
				t.Errorf("that was answered %+v", a)
			}
			time.Sleep(5 * time.Second)
			press(Does{Yes: true})(t, at, d)
		}, "goes on: Max"},
		"they talk as it is asked": {func(t *testing.T, at atTime, d *dana) {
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
			press(Does{Yes: true})(t, at, d)
		}, "goes on: Max"},
		"they stop everything": {func(_ *testing.T, at atTime, _ *dana) { at.stops(t.Context()) }, ""},
		"they quit":            {func(_ *testing.T, at atTime, _ *dana) { at.theyQuit(t.Context()) }, ""},
		"agents may not use it any more": {func(t *testing.T, at atTime, _ *dana) {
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
				w := &goings{}
				ctx, stop := context.WithCancel(t.Context())
				defer func() { stop(); synctest.Wait() }()
				p := person{at.Shell, ctx}
				if p.There() {
					t.Error("somebody is there, at a locked screen")
				}
				asked := time.Now()
				keep := func(of string) {
					if !p.Keeps(session.Kept{Agent: "Max", Ask: func(ctx context.Context) (act.Answer, error) {
						return p.Ask(ctx, act.Question{Text: of, Yes: "Send", Asked: asked}, nil)
					}}) {
						t.Error("it is not kept")
					}
				}
				keep("An older one?")
				keep("Send it?")
				go at.asksLater(ctx, w)
				time.Sleep(3 * time.Hour)
				if at.ask() != nil {
					t.Error("they are asked while they are away")
				}
				d.locked.Store(false)
				time.Sleep(3 * time.Second)
				if is := at.ask(); is == nil || is.Title != "Send it?" || !strings.HasPrefix(is.Small, "Asked today at ") {
					t.Fatalf("they are back, and are asked %+v", is)
				}
				c.then(t, at, d)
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
	synctest.Test(t, func(t *testing.T) {
		at, d := atDesk()
		d.locked.Store(true)
		w := &goings{}
		ctx, stop := context.WithCancel(t.Context())
		defer func() { stop(); synctest.Wait() }()
		person{at.Shell, ctx}.Keeps(session.Kept{Agent: "Max", Ask: func(context.Context) (act.Answer, error) {
			t.Error("they are asked after a day")
			return act.Answer{}, nil
		}})
		go at.asksLater(ctx, w)
		time.Sleep(stale + time.Hour)
		d.locked.Store(false)
		time.Sleep(time.Minute)
		if got := w.so(); got != "drops: Max" {
			t.Errorf("after a day its agent is told %q", got)
		}
	})
}

// Another wish is no yes. What they asked for instead goes to their agents as all that they say does.
func TestAnotherWishInPlaceOfAYes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		at, _ := atDesk()
		w := &goings{}
		ctx, stop := context.WithCancel(t.Context())
		defer func() { stop(); synctest.Wait() }()
		person{at.Shell, ctx}.Keeps(session.Kept{Agent: "Max", Ask: func(context.Context) (act.Answer, error) {
			return act.Answer{Said: "Archive it instead"}, nil
		}})
		go at.asksLater(ctx, w)
		time.Sleep(3 * time.Second)
		synctest.Wait()
		if got := w.so(); got != "drops: Max" {
			t.Errorf("its agent is told %q", got)
		}
		at.mu.Lock()
		defer at.mu.Unlock()
		if at.now.Kept != "Archive it instead" { // no agent is there to hear it, so it is kept for them
			t.Errorf("what they said is lost: %+v", at.now)
		}
	})
}

// Once the app ends there is nobody left to ask.
func TestNothingIsKeptAsTheAppEnds(t *testing.T) {
	t.Parallel()
	at, _ := atDesk()
	p := person{at.Shell, t.Context()}
	if !p.Keeps(session.Kept{Agent: "Max"}) {
		t.Error("it is not kept")
	}
	if at.change(func() { at.now.Left = LeftOver }); p.Keeps(session.Kept{Agent: "Max"}) {
		t.Error("it is kept, and the app ends")
	}
}

// Somebody who paused is taken to be away, and nobody is asked for work that no agent may do.
func TestWhoIsThereToBeAsked(t *testing.T) {
	t.Parallel()
	at, d := atDesk()
	p := person{at.Shell, t.Context()}
	p.Keeps(session.Kept{Agent: "Max"})
	if _, is := at.nextLater(); !is || !p.There() {
		t.Error("they are there, and are not asked")
	}
	if d.idle.Store(int64(pauses)); p.There() {
		t.Error("they paused, and are taken to be there")
	}
	at.change(func() { at.now.May = false })
	if _, is := at.nextLater(); is {
		t.Error("they are asked, and no agent may use it")
	}
}
