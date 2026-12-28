package providers

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
)

// One model of this computer runs for a job: the one they chose, or the one that comes with
// the app where somebody else does it, as that one steps in. While the rules decide alone none
// does, and none takes any room.
func TestWhichModelRunsHere(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := New(Own{}, func(string) (keys.Secret, error) { return "k", nil })
		var mu sync.Mutex
		var began, on []string
		ctx, end := context.WithCancel(t.Context())
		over := make(chan error, 1)
		go func() {
			over <- s.While(ctx, Decides, func(ctx context.Context, model string) error {
				mu.Lock()
				began, on = append(began, model), append(on, model)
				mu.Unlock()
				<-ctx.Done()
				mu.Lock()
				defer mu.Unlock()
				on = slices.DeleteFunc(on, func(is string) bool { return is == model })
				return errors.New("it was ended")
			})
		}()
		for i, c := range []struct {
			by    Choice
			on    []string
			began int
		}{
			{Choice{}, []string{""}, 1},
			{Choice{By: "typesafe", Model: "jev"}, []string{""}, 1},
			{Choice{By: Here, Model: "a/b/kev.gguf"}, []string{"a/b/kev.gguf"}, 2},
			{Choice{By: Here, Model: "a/b/kev.gguf"}, []string{"a/b/kev.gguf"}, 2},
			{Choice{By: Rules}, nil, 2},
			{Choice{By: Rules}, nil, 2},
			{Choice{By: Here}, []string{""}, 3},
			{Choice{By: Rules}, nil, 3},
		} {
			_ = s.Choose(Chosen{Decides: c.by, Hears: Choice{By: Here, Model: "an ear"}})
			synctest.Wait()
			mu.Lock()
			if !slices.Equal(on, c.on) || len(began) != c.began {
				t.Errorf("%d, with %+v: %q run, and %q ran, want %q and %d", i, c.by, on, began, c.on, c.began)
			}
			mu.Unlock()
		}
		end()
		if err := <-over; err != nil {
			t.Errorf("it ended with %v", err)
		}
		no := errors.New("no room")
		_ = s.Choose(Chosen{})
		if err := s.While(t.Context(), Hears, func(context.Context, string) error { return no }); !errors.Is(err, no) {
			t.Errorf("why it does not run is %v", err)
		}
	})
}

// What they got is known by its name, and is theirs: whoever reads it changes nothing.
func TestWhatTheyGot(t *testing.T) {
	t.Parallel()
	kev, turbo := hub.File{Repo: "a/kev", Name: "kev.gguf", Size: 3}, hub.File{Repo: "a/w", Name: "in/turbo.bin", Size: 1}
	c := Chosen{}.Gets(Decides, kev, true).Gets(Hears, turbo, true)
	again := kev
	again.Version = "newer"
	for _, one := range []Chosen{c, c.Gets(Decides, again, true), c.Gets(Hears, kev, false)} {
		if f, is := one.File(Decides, "a/kev/kev.gguf"); !is || f.Repo != "a/kev" || len(one.Got[Decides]) != 1 {
			t.Errorf("they got %+v", one.Got)
		}
	}
	if _, is := c.File(Hears, "a/kev/kev.gguf"); is {
		t.Error("one that decides hears")
	}
	if left := c.Gets(Hears, turbo, false); len(left.Got[Hears]) != 0 || len(c.Got[Hears]) != 1 {
		t.Errorf("without it there are %+v, and before %+v", left.Got, c.Got)
	}
	if all := c.Files(); len(all) != 2 || !slices.Contains(all, kev) || !slices.Contains(all, turbo) {
		t.Errorf("all that they got is %+v", all)
	}
	s := New(Own{}, func(string) (keys.Secret, error) { return "", nil })
	changed := s.Changed()
	_ = s.Choose(c)
	select {
	case <-changed:
	default:
		t.Error("nobody hears that they chose something")
	}
	s.Chosen().Got[Hears] = nil
	c.Got[Decides] = nil
	if now := s.Chosen(); len(now.Got[Hears]) != 1 || len(now.Got[Decides]) != 1 {
		t.Errorf("it is changed from outside: %+v", now.Got)
	}
}
