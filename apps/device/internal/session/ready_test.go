package session

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// The window is read as they begin to talk, so it is there once they are done, and goes along with
// their words. Nobody asks whether it is about that, and it is not read twice.
func TestTheWindowIsReadyOnceTheySpoke(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		keepOut []string
		before  func(s *Session, on *pretend.Computer, other *pretend.Program)
		talks   time.Duration
		along   bool // the window that was read then
		waits   time.Duration
	}{
		"they talk for a moment":       {talks: 2 * time.Second, along: true, waits: 50 * time.Millisecond},
		"they are done before it is":   {talks: 10 * time.Millisecond, along: true, waits: 700 * time.Millisecond},
		"agents may not use the app":   {talks: 2 * time.Second, keepOut: []string{"Board"}},
		"they went to another app":     {talks: 2 * time.Second, before: func(_ *Session, on *pretend.Computer, other *pretend.Program) { on.Switch(other) }},
		"agents may use nothing":       {talks: 2 * time.Second, before: func(s *Session, _ *pretend.Computer, _ *pretend.Program) { s.Allow(false) }},
		"they talk for longer than it": {talks: 7 * time.Second},
	} {
		synctest.Test(t, func(t *testing.T) {
			other := board("Letters", "from Priya")
			on := pretend.New(board("Board", "one"), other)
			b := newBrain(func(*run) {})
			s := New(b, mac, takesTime{on}, &person{keepOut: c.keepOut}, nil, nothing{})
			s.Allow(true)
			var mu sync.Mutex
			var told []string
			s.Times(func(what string, _ time.Duration) { mu.Lock(); defer mu.Unlock(); told = append(told, what) })
			s.Readies(t.Context())
			time.Sleep(c.talks)
			if c.before != nil {
				c.before(s, on, other)
			}
			before, began := on.Reads("Board"), time.Now()
			if _, err := s.Heard(t.Context(), "what is on there", true); err != nil {
				t.Fatal(err)
			}
			last := b.said[len(b.said)-1].Computer
			if got := last != nil && strings.Contains(last.Screen, "one"); got != c.along {
				t.Errorf("%s: the window went along: %v, want %v", name, got, c.along)
			}
			if c.along && (time.Since(began) > c.waits || c.talks > time.Second && on.Reads("Board") != before) {
				t.Errorf("%s: they waited %s, and it was read %d times more", name, time.Since(began), on.Reads("Board")-before)
			}
			if name == "agents may not use the app" && on.Reads("Board") != 0 {
				t.Errorf("%s: it was read", name)
			}
			mu.Lock()
			defer mu.Unlock()
			if c.along && !slices.Contains(told, "window ready") {
				t.Errorf("%s: it is told how long %q took", name, told)
			}
		})
	}
}

// takesTime is a computer whose windows take a while to read.
type takesTime struct{ act.Computer }

func (s takesTime) Read(ctx context.Context, app act.App) (screen.View, error) {
	time.Sleep(200 * time.Millisecond)
	return s.Computer.Read(ctx, app)
}

// nothing is a mind to which nothing is about the window in front.
type nothing struct{}

func (nothing) About(context.Context, string, func(context.Context) (act.Sight, error)) bool {
	return false
}

// It is for the words that they began then, and not for those after.
func TestAReadyWindowIsForOneWish(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(*run) {})
		s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, nothing{})
		s.Allow(true)
		s.Readies(t.Context())
		time.Sleep(time.Second)
		for i, want := range []bool{true, false} {
			if _, err := s.Heard(t.Context(), "what is on there", true); err != nil {
				t.Fatal(err)
			}
			last := b.said[i].Computer
			if got := last != nil && strings.Contains(last.Screen, "one"); got != want {
				t.Errorf("wish %d has the window: %v", i, got)
			}
		}
	})
}

// Where agents may use nothing no window is read either. And an agent works by the numbers of the
// one that went along.
func TestWhatAReadyWindowIsFor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "one", "two"))
		number := ""
		b := newBrain(func(r *run) { r.does("press " + number) })
		s := New(b, mac, on, &person{}, nil, nothing{})
		s.Readies(t.Context())
		if time.Sleep(time.Second); on.Reads("Board") != 0 {
			t.Error("it is read, and agents may use nothing")
		}
		s.Allow(true)
		app, _ := on.Front(t.Context())
		sight, err := act.New(on, onlooker{&person{}}, nil, app, "").Look(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(sight.String()) {
			if strings.Contains(line, "two") {
				number = strings.Trim(strings.Fields(line)[0], ".:[]")
			}
		}
		s.Readies(t.Context())
		time.Sleep(time.Second)
		if _, err := s.Heard(t.Context(), "the second of these", true); err != nil {
			t.Fatal(err)
		}
		if got := on.Did(); !slices.Contains(got, `Board: press "two"`) {
			t.Errorf("by the number %q it did %q", number, got)
		}
	})
}
