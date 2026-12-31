package session

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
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
			ready := s.Readies(t.Context())
			time.Sleep(c.talks)
			if c.before != nil {
				c.before(s, on, other)
			}
			before, began := on.Reads("Board"), time.Now()
			if _, err := s.Heard(t.Context(), "what is on there", true, ready); err != nil {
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

// It is for the words that they began then, and for no others: not where those were never sent,
// not for what they type, and not once they have taken their leave back.
func TestAReadyWindowIsForItsOwnWords(t *testing.T) {
	t.Parallel()
	heard := func(text string, aloud bool) func(*testing.T, *Session, *Ready) {
		return func(t *testing.T, s *Session, r *Ready) {
			if _, err := s.Heard(t.Context(), text, aloud, r); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, c := range map[string]struct {
		before func(*testing.T, *Session, *Ready) // what became of the words it was read for
		then   string
		aloud  bool
		own    bool // the words are those it was read for
		along  bool
	}{
		"its own words":           {then: "what is on there", aloud: true, own: true, along: true},
		"after stop":              {before: heard("stop", true), then: "what is on there"},
		"after mute":              {before: heard("mute", true), then: "what is on there"},
		"they were never sent":    {then: "what is on there"},
		"other words aloud":       {then: "what is on there", aloud: true},
		"leave was taken between": {before: func(_ *testing.T, s *Session, _ *Ready) { s.Allow(false); s.Allow(true) }, then: "what is on there", aloud: true, own: true},
	} {
		synctest.Test(t, func(t *testing.T) {
			b := newBrain(func(*run) {})
			s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, nothing{})
			s.Allow(true)
			ready := s.Readies(t.Context())
			time.Sleep(time.Second)
			if c.before != nil {
				c.before(t, s, ready)
			}
			var with []With
			if c.own {
				with = []With{ready}
			}
			if _, err := s.Heard(t.Context(), c.then, c.aloud, with...); err != nil {
				t.Fatal(err)
			}
			last := b.said[len(b.said)-1].Computer
			if got := last != nil && strings.Contains(last.Screen, "one"); got != c.along {
				t.Errorf("%s: the window went along: %v, want %v", name, got, c.along)
			}
		})
	}
}

// Whoever talks again before the first words went out has a window for each.
func TestASecondTalkTakesNothingFromTheFirst(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(*run) {})
		s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, nothing{})
		s.Allow(true)
		first, second := s.Readies(t.Context()), s.Readies(t.Context())
		time.Sleep(time.Second)
		for i, ready := range []*Ready{first, second} {
			if _, err := s.Heard(t.Context(), "what is on there", true, ready); err != nil {
				t.Fatal(err)
			}
			last := b.said[len(b.said)-1].Computer
			if last == nil || !strings.Contains(last.Screen, "one") {
				t.Errorf("talk %d: the window did not go along", i+1)
			}
		}
	})
}

// A window that is slow to read holds up no words said in another app, and leaves those said
// in its own the time to read it again.
func TestASlowReadyWindow(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		switches bool
		mind     Mind
		want     string // of the window that goes along, or none
		waits    time.Duration
	}{
		"they went to another app":        {switches: true, mind: everything{}, want: "from Priya", waits: 500 * time.Millisecond},
		"and say nothing about it":        {switches: true, mind: nothing{}, waits: 500 * time.Millisecond},
		"they stayed, so it is read anew": {mind: everything{}, want: "one", waits: 1500 * time.Millisecond},
	} {
		synctest.Test(t, func(t *testing.T) {
			other := board("Letters", "from Priya")
			on := pretend.New(board("Board", "one"), other)
			b := newBrain(func(*run) {})
			s := New(b, mac, &slowOnce{Computer: on}, &person{}, nil, c.mind)
			s.Allow(true)
			ready := s.Readies(t.Context())
			time.Sleep(100 * time.Millisecond)
			if c.switches {
				on.Switch(other)
			}
			began := time.Now()
			if _, err := s.Heard(t.Context(), "reply to this", true, ready); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(began); took > c.waits {
				t.Errorf("%s: they waited %s", name, took)
			}
			var got string
			if last := b.said[len(b.said)-1].Computer; last != nil {
				got = last.Screen
			}
			if c.want == "" && got != "" || !strings.Contains(got, c.want) || strings.Contains(got, "not sent along") {
				t.Errorf("%s: it went out with %q", name, got)
			}
			<-ready.over // the read that nobody waits for was called off
			if time.Since(began) > c.waits {
				t.Errorf("%s: the read went on", name)
			}
		})
	}
}

// slowOnce is a computer whose first read of a window hangs until it is called off.
type slowOnce struct {
	act.Computer
	read atomic.Bool
}

func (s *slowOnce) Read(ctx context.Context, app act.App) (screen.View, error) {
	if s.read.CompareAndSwap(false, true) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return s.Computer.Read(ctx, app)
}

// everything is a mind to which all is about the window in front.
type everything struct{}

func (everything) About(context.Context, string, func(context.Context) (act.Sight, error)) bool {
	return true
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
		ready := s.Readies(t.Context())
		time.Sleep(time.Second)
		if _, err := s.Heard(t.Context(), "the second of these", true, ready); err != nil {
			t.Fatal(err)
		}
		if got := on.Did(); !slices.Contains(got, `Board: press "two"`) {
			t.Errorf("by the number %q it did %q", number, got)
		}
	})
}

// What they say while an agent works in one app is not taken to be about the window of another, as
// that agent would go by its numbers. Unless they point at it.
func TestAReadyWindowIsNotForWorkElsewhere(t *testing.T) {
	t.Parallel()
	for said, along := range map[string]bool{"also add Bob": false, "add this one too": true} {
		synctest.Test(t, func(t *testing.T) {
			b := newBrain(func(*run) {})
			s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, nothing{})
			s.Allow(true)
			s.jobs["r0"] = &job{s: s, run: "r0", app: act.App{Name: "Letters"}}
			ready := s.Readies(t.Context())
			time.Sleep(time.Second)
			window, _ := s.shows(t.Context(), &words{key: "k", theirs: said, first: true, here: understand.Here(said), ready: ready})
			if got := strings.Contains(window, "one"); got != along {
				t.Errorf("%q has the window: %v", said, got)
			}
		})
	}
}

// The first words may reach nobody. Then all of it goes out with the window that was read for these.
func TestTheRestHasTheWindowOfTheFirstWords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(*run) {})
		s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, nothing{})
		s.Allow(true)
		ready := s.Readies(t.Context())
		time.Sleep(time.Second)
		first := &words{key: "a", theirs: "open", ready: ready, lost: true}
		if err := s.sends(t.Context(), &words{key: "b", text: "that", theirs: "open that", on: first}); err != nil {
			t.Fatal(err)
		}
		if last := b.said[0]; last.Text != "open that" || last.Computer == nil || !strings.Contains(last.Computer.Screen, "one") {
			t.Errorf("it goes out as %+v", last)
		}
	})
}

// A picture that was taken as they began does not go along once agents may not see that app.
func TestAReadyPictureIsTakenBack(t *testing.T) {
	t.Parallel()
	app := act.App{Name: "Blender"}
	over := make(chan struct{})
	close(over)
	for sees := range map[bool]bool{true: true, false: true} {
		who := &person{}
		if sees {
			who.sees = []string{"Blender"}
		}
		s := New(newBrain(func(*run) {}), mac, pretend.New(board("Board")), who, nil, nothing{})
		r := &Ready{at: time.Now(), front: over, over: over, stop: func() {}, app: app, by: act.New(pretend.New(board("Board")), onlooker{who}, nil, app, "")}
		r.sight.Picture = &act.Picture{}
		if sight, by := s.takesReady(t.Context(), r, app, "what is that"); by == nil || (sight.Picture != nil) != sees {
			t.Errorf("they see it: %v, and there is %+v", sees, sight.Picture)
		}
	}
}

// They take an app back in the moment that its window is waited for. Then nothing of it goes along.
func TestAReadyWindowIsTakenBackAsItIsRead(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		after time.Duration // that they take it back, since they began to say it
		waits time.Duration // that they are done
	}{
		"before they are done":   {after: 300 * time.Millisecond, waits: time.Second},
		"while it is waited for": {after: 100 * time.Millisecond, waits: 10 * time.Millisecond},
	} {
		synctest.Test(t, func(t *testing.T) {
			who := &person{}
			b := newBrain(func(*run) {})
			s := New(b, mac, takesTime{pretend.New(board("Board", "one"))}, who, nil, nothing{})
			s.Allow(true)
			ready := s.Readies(t.Context())
			time.AfterFunc(c.after, func() { who.mu.Lock(); defer who.mu.Unlock(); who.keepOut = []string{"Board"} })
			time.Sleep(c.waits)
			if _, err := s.Heard(t.Context(), "what is on there", true, ready); err != nil {
				t.Fatal(err)
			}
			if last := b.said[0].Computer; last != nil && last.Screen != "" {
				t.Errorf("%s: %q goes along", name, last.Screen)
			}
		})
	}
}

// Asked with no time to wait, a window that was read is known each time, and not now and then.
func TestWhatAWindowSaysIsKnownOnceItIsRead(t *testing.T) {
	t.Parallel()
	read := make(chan struct{})
	r := &Ready{read: read, over: make(chan struct{})} // its picture is not there yet
	if _, known := r.Says(0); known {
		t.Error("it is known before it is read")
	}
	r.says = "App: Board."
	close(read)
	for range 100 {
		if says, known := r.Says(0); !known || says != "App: Board." {
			t.Fatal("it was read, and is not known")
		}
	}
}

// A picture may take longer than they talk. The words of the window are known by then, for the names in
// it, and what they said waits a moment for the picture: to read all of it anew takes longer.
func TestAPictureThatComesLater(t *testing.T) {
	t.Parallel()
	for paints, seen := range map[time.Duration]bool{300 * time.Millisecond: true, 5 * time.Second: false} {
		synctest.Test(t, func(t *testing.T) {
			d := pretend.NewDrawing()
			d.Items = []screen.Item{{Kind: screen.Button, Name: "Back"}, {Kind: screen.Link, Name: "Images"}, {Kind: screen.Link, Name: "Visit"}, {Kind: screen.Text, Value: "A photo"}}
			on := pretend.New(&d.Program)
			on.Paints(paints)
			b := newBrain(func(r *run) { r.told(t) })
			s := New(b, mac, on, &person{sees: []string{"Blender"}}, calm{}, &minds{})
			s.Allow(true)
			ready := s.Readies(t.Context())
			if says, known := ready.Says(50 * time.Millisecond); !known || !strings.Contains(says, "A photo") {
				t.Errorf("with a picture after %s the window says %q, known: %v", paints, says, known)
			}
			began := time.Now()
			if _, err := s.Heard(t.Context(), "what is on this photo", true, ready); err != nil {
				t.Fatal(err)
			}
			got := b.said[0].Computer
			if got == nil || !strings.Contains(got.Screen, "A photo") || (len(got.Picture) > 0) != seen {
				t.Errorf("with a picture after %s the brain gets %+v", paints, got)
			}
			if took := time.Since(began); took > 2*time.Second {
				t.Errorf("with a picture after %s it took %s", paints, took)
			}
		})
	}
}

// Where the time is over and the picture alone is missing, it is waited for a moment: the window would
// have to be read anew. One that is not read is not waited for, and nobody waits long.
func TestTheLastOfAReadyWindowIsWaitedFor(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		read  bool
		after time.Duration
		got   bool
		took  time.Duration
	}{
		"the picture is missing":  {true, 1300 * time.Millisecond, true, 1300 * time.Millisecond},
		"and it does not come":    {true, time.Minute, false, time.Second + picturedIn},
		"it is not read at all":   {false, 1300 * time.Millisecond, false, time.Second},
		"all of it is there soon": {true, 200 * time.Millisecond, true, 200 * time.Millisecond},
	} {
		synctest.Test(t, func(t *testing.T) {
			who, app := &person{}, act.App{Name: "Board", PID: 1}
			front, read, over := make(chan struct{}), make(chan struct{}), make(chan struct{})
			close(front)
			if c.read {
				close(read)
			}
			r := &Ready{at: time.Now(), front: front, read: read, over: over, stop: func() {}, app: app, by: act.New(pretend.New(board("Board")), onlooker{who}, nil, app, "")}
			time.AfterFunc(c.after, func() { close(over) })
			s := New(newBrain(nil), mac, pretend.New(board("Board")), who, calm{}, &minds{})
			ctx, done := context.WithTimeout(t.Context(), time.Second)
			defer done()
			began := time.Now()
			_, by := s.takesReady(ctx, r, app, "what is that")
			if took := time.Since(began); (by != nil) != c.got || took != c.took {
				t.Errorf("%s: it is there: %v, after %s, want %v after %s", name, by != nil, took, c.got, c.took)
			}
			time.Sleep(time.Minute) // until all of it is over
		})
	}
}
