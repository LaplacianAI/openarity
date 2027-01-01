package shell

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
)

// A small model comes while they do other things. It begins once this computer is linked,
// and comes once, whatever becomes of the link.
//
//nolint:paralleltest // the key store is the process's
func TestASmallModelComes(t *testing.T) {
	type tells = func(at, of int64, waits error)
	began, next := make(chan tells), make(chan error)
	small := func(o *Options) {
		o.Models = []Model{{Without: "You are asked more often.", Run: func(ctx context.Context, told func(at, of int64, waits error)) error {
			began <- told
			select {
			case err := <-next:
				return err
			case <-ctx.Done(): // else what failed here would never be told
				return ctx.Err()
			}
		}}}
	}
	keyring.MockInit()
	a := starts(t, nil, small) // linked to nobody
	a.until("it waits to be linked", func(now Shows) bool { return now.Talk != nil })
	select {
	case <-began:
		t.Error("it comes to a computer that is linked to nobody")
	case <-time.After(50 * time.Millisecond):
	}

	s := newTeam(t, func(*run) {})
	a = starts(t, s, small)
	told := <-began
	is := func(want *Coming) func(Shows) bool {
		return func(now Shows) bool {
			return now.Coming == want || now.Coming != nil && want != nil && *now.Coming == *want
		}
	}
	told(412_300_000, 811_846_944, nil)
	a.until("they see how much of it is there", is(&Coming{Many: 1, Got: 412, Of: 812}))
	told(412_300_000, 811_846_944, errors.New("no such host"))
	a.until("they see that it waits", is(&Coming{Many: 1, Got: 412, Of: 812, Waits: true}))
	a.does(Does{Do: DoUnlink})
	a.until("it comes though this computer was signed out", func(now Shows) bool {
		return now.Linked == nil && is(&Coming{Many: 1, Got: 412, Of: 812, Waits: true})(now)
	})
	a.does(Does{Do: DoLink, Text: s.URL})
	a.until("it is linked again", func(now Shows) bool { return now.Linked != nil })
	told(811_846_944, 811_846_944, nil)
	a.until("it is there", is(nil))
	select {
	case <-began:
		t.Error("it comes once more")
	case <-time.After(50 * time.Millisecond):
	}
	next <- &fs.PathError{Op: "write", Path: "/Users/dana/Library/a.part", Err: errors.New("there is not\nenough room")}
	a.until("they see why it does not come", is(&Coming{Many: 1, Why: "there is not enough room", Without: "You are asked more often."}))
}

// There may be more room on the disk an hour later. Until then they see why it did not
// come.
func TestASmallModelIsTriedAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var at []time.Duration
		began := time.Now()
		s := New(Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}, Models: []Model{{Run: func(ctx context.Context, told func(at, of int64, waits error)) error {
			if at = append(at, time.Since(began)); len(at) < 3 {
				return errors.New("there is not enough room")
			}
			told(812e6, 812e6, nil)
			<-ctx.Done()
			return nil
		}}}})
		coming := func() *Coming {
			synctest.Wait()
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.now.Coming
		}
		ctx, quit := context.WithCancel(t.Context())
		go s.helps(ctx)
		time.Sleep(comesAgain + time.Minute)
		if got := coming(); got == nil || got.Why != "there is not enough room" {
			t.Errorf("while it waits they see %+v", got)
		}
		time.Sleep(5 * comesAgain)
		if got := coming(); !slices.Equal(at, []time.Duration{0, comesAgain, 2 * comesAgain}) || got != nil {
			t.Errorf("it is tried after %v, and they see %+v, want each hour until it is there", at, got)
		}
		quit()
	})
}

// Where the one that they chose does not run, another one they choose does at once, and nobody
// is told any more why the first did not.
func TestAnotherOneRunsAtOnce(t *testing.T) {
	t.Parallel()
	bad := providers.Choice{By: providers.Here, Model: "bad"}
	for name, c := range map[string]struct {
		now  providers.Choice
		want []string // which ran
	}{
		"the usual one":     {providers.Choice{By: providers.Here}, []string{"bad", "bad", ""}},
		"another of theirs": {providers.Choice{By: providers.Here, Model: "good"}, []string{"bad", "bad", "good"}},
		"the rules alone":   {providers.Choice{By: providers.Rules}, []string{"bad", "bad"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				who := providers.New(providers.Own{}, keys.Of)
				_ = who.Choose(providers.Chosen{Decides: bad})
				var ran []string
				s := New(Options{Who: who, System: &dana{}, Hands: desk(), Show: func(Shows) {}, Models: []Model{{Job: providers.Decides, Run: func(ctx context.Context, told func(at, of int64, waits error)) error {
					return who.While(ctx, providers.Decides, func(ctx context.Context, model string) error {
						if ran = append(ran, model); model == "bad" {
							return errors.New("it does not start")
						}
						told(1, 1, nil)
						<-ctx.Done()
						return nil
					})
				}}}})
				why := func() string {
					synctest.Wait()
					s.mu.Lock()
					defer s.mu.Unlock()
					if s.now.Coming == nil {
						return ""
					}
					return s.now.Coming.Why
				}
				ctx, quit := context.WithCancel(t.Context())
				over := make(chan struct{})
				go func() { defer close(over); s.helps(ctx) }()
				time.Sleep(time.Minute)
				s.takes(providers.Chosen{Decides: bad, Quiet: true}) // anything else they choose has it tried again
				if time.Sleep(time.Minute); why() != "it does not start" || len(ran) != 2 {
					t.Errorf("before that %q ran, and they are told %q", ran, why())
				}
				s.takes(providers.Chosen{Decides: c.now})
				if is := why(); is != "" || !slices.Equal(ran, c.want) {
					t.Errorf("%q ran, want %q, and they are told %q", ran, c.want, is)
				}
				quit()
				<-over
			})
		})
	}
}

// An engine keeps files of its own while it runs, and nobody else takes them away.
//
//nolint:paralleltest // the key store is the process's
func TestAnAppIsNotGoneBeforeItsEngine(t *testing.T) {
	keyring.MockInit()
	var gone atomic.Bool
	t.Cleanup(func() { // after the app's own, which waits for its end
		if !gone.Load() {
			t.Error("the app is gone, and its engine is not")
		}
	})
	runs := make(chan bool)
	starts(t, newTeam(t, func(*run) {}), func(o *Options) {
		o.Models = []Model{{Run: func(ctx context.Context, _ func(at, of int64, waits error)) error {
			close(runs)
			<-ctx.Done()
			time.Sleep(50 * time.Millisecond)
			gone.Store(true)
			return nil
		}}}
	})
	<-runs
}

// Two of them come at once, and are told of as one: nobody has to know which is which. One
// that does not come is told of once the other is there.
func TestTwoSmallModelsCome(t *testing.T) {
	t.Parallel()
	tells, ends := [2]chan func(at, of int64, waits error){}, [2]chan error{}
	o := Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}}
	for i, without := range []string{"You are asked more often.", "You can type."} {
		tells[i], ends[i] = make(chan func(at, of int64, waits error), 1), make(chan error)
		o.Models = append(o.Models, Model{Without: without, Run: func(ctx context.Context, told func(at, of int64, waits error)) error {
			tells[i] <- told
			select {
			case err := <-ends[i]:
				return err
			case <-ctx.Done():
				return nil
			}
		}})
	}
	s := New(o)
	is := func(what string, want *Coming) {
		t.Helper()
		var got *Coming
		for began := time.Now(); time.Since(began) < 5*time.Second; time.Sleep(time.Millisecond) {
			s.mu.Lock()
			got = s.now.Coming
			s.mu.Unlock()
			if got == want || got != nil && want != nil && *got == *want {
				return
			}
		}
		t.Fatalf("%s: they see %+v, want %+v", what, got, want)
	}
	ctx, quit := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() { defer close(over); s.helps(ctx) }()
	decides, hears := <-tells[0], <-tells[1]
	is("nothing is known", nil)
	decides(0, 811_846_944, nil)
	is("one began", &Coming{Many: 1, Got: 0, Of: 812})
	hears(100_000_000, 264_464_607, nil)
	is("both come", &Coming{Many: 2, Got: 100, Of: 1076})
	hears(100_000_000, 264_464_607, errors.New("no such host"))
	is("the network is away", &Coming{Many: 2, Got: 100, Of: 1076, Waits: true})
	hears(264_464_607, 264_464_607, nil)
	is("one is there", &Coming{Many: 2, Got: 264, Of: 1076})
	ends[0] <- errors.New("no room")
	is("the other does not come", &Coming{Many: 1, Why: "no room", Without: "You are asked more often."})
	ends[1] <- errors.New("it is broken")
	is("neither does", &Coming{Many: 1, Why: "no room", Without: "You are asked more often."})
	quit()
	select {
	case <-over:
	case <-time.After(5 * time.Second):
		t.Error("they go on without the app")
	}
}
