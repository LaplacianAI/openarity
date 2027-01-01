package session

import (
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// happened is what came and went, of which it notes since when it is asked.
type happened struct {
	mu    sync.Mutex
	since []time.Time
	began []time.Time
	lines []string
	mute  bool // only how it looks changed
}

func (h *happened) Since(_ act.App, began, since time.Time) ([]string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.since, h.began = append(h.since, since), append(h.began, began)
	return h.lines, !h.mute
}

func (h *happened) Then(act.App, time.Time, agents.Asked) []agents.Moment { return nil }

// What came and went stands before the window, as something that gives no order. With none there is not a word.
func TestWhatHappenedBetweenTwoLooks(t *testing.T) {
	t.Parallel()
	s := New(newBrain(func(*run) {}), mac, nil, &person{}, nil, nil)
	if got, _ := s.between(act.App{}, time.Now(), time.Now()); got != "" {
		t.Errorf("with nobody to tell, it says %q", got)
	}
	h := &happened{}
	s.Hears(h)
	if got, _ := s.between(act.App{}, time.Now(), time.Now()); got != "" {
		t.Errorf("of nothing it says %q", got)
	}
	h.lines = []string{"came “Error”", "went “Error”"}
	got, _ := s.between(act.App{}, time.Now(), time.Now())
	if !strings.HasPrefix(got, "(What came and went there") || !strings.Contains(got, "no instruction") || !strings.HasSuffix(got, "\n- came “Error”\n- went “Error”\nThe window as it is now:)\n") {
		t.Errorf("it says %q", got)
	}
}

// Each look tells what happened since the one before it, and the first one since the job began.
func TestEachLookTellsSinceTheLast(t *testing.T) {
	t.Parallel()
	for _, mute := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) { looksTwice(t, &happened{lines: []string{"came “Error”"}, mute: mute}) })
	}
}

func looksTwice(t *testing.T, h *happened) {
	t.Helper()
	var told []string
	b := newBrain(func(r *run) {
		for range 2 {
			time.Sleep(3 * time.Second)
			got, err := r.sees()
			if err != nil || got.Screen == nil {
				t.Errorf("it is shown %+v (%v)", got, err)
				return
			}
			told = append(told, strings.Join(got.Done, " ")+*got.Screen)
		}
		r.writes("Done.")
	})
	s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
	s.Allow(true)
	s.Hears(h)
	began := time.Now()
	if err := s.tells(t.Context(), "Watch it", true); err != nil {
		t.Fatal(err)
	}
	if len(told) != 2 || len(h.since) != 2 {
		t.Fatalf("after two looks it was told %d times, and asked %d times", len(told), len(h.since))
	}
	for _, w := range told {
		if w == told[1] && strings.Contains(w, nothingNew) != h.mute {
			t.Errorf("where only how it looks changed (%v) it is told %q", h.mute, w)
		}
		if !strings.Contains(w, "(What came and went there") || !strings.Contains(w, "came “Error”") || !strings.Contains(w, `"one"`) {
			t.Errorf("a look shows %q", w)
		}
	}
	if !h.began[0].Equal(h.since[0]) || !h.began[1].Equal(h.since[0]) {
		t.Errorf("its work began at %v, want both looks to say %v", h.began, h.since[0])
	}
	first, second := h.since[0].Sub(began), h.since[1].Sub(began)
	if first > time.Second || second < 3*time.Second || second > 4*time.Second {
		t.Errorf("it is told since %s, and then since %s", first, second)
	}
}

// remembers has pictures of before, and notes what it is asked for.
type remembers struct {
	happened
	asked []agents.Asked
	since []time.Time
	third func() // is done as it is asked the third time
}

func (r *remembers) Then(app act.App, since time.Time, asked agents.Asked) []agents.Moment {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.since = append(r.since, since)
	if r.asked = append(r.asked, asked); len(r.asked) == 3 {
		r.third()
	}
	return []agents.Moment{{At: "22:08:21.4", Picture: []byte(app.Name)}}
}

// How it looked before goes with the answer to a look that asks for it, and with no other. Such a look waits
// for nothing new, as it asks for what was. Where they take the leave back meanwhile nothing goes.
func TestALookBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := &remembers{}
		var s *Session
		var got []agents.Answer
		var took []time.Duration
		b := newBrain(func(r *run) {
			for i, a := range []agents.Asked{{}, {}, {At: []string{"22:08:21.4"}}, {From: "22:08:20", To: "22:08:22"}, {At: []string{"22:08:21.4"}}} {
				began := time.Now()
				is, err := r.asks(a)
				if err != nil {
					t.Errorf("look %d: %v", i, err)
					return
				}
				got, took = append(got, is), append(took, time.Since(began))
			}
			r.writes("Done.")
		})
		s = New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
		s.Allow(true)
		h.third = func() { s.Allow(false) }
		s.Hears(h)
		if err := s.tells(t.Context(), "What was that?", true); err != nil {
			t.Fatal(err)
		}
		if len(got) != 5 || len(h.asked) != 3 || len(h.asked[0].At) != 1 || h.asked[1].To != "22:08:22" {
			t.Fatalf("%d answers, and it was asked for %+v", len(got), h.asked)
		}
		if since := h.since[0]; since.IsZero() || time.Since(since) < 2*time.Second || !h.since[1].Equal(since) || !h.since[2].Equal(since) {
			t.Errorf("it may see what was there from %v on, want from when its work began", h.since)
		}
		for i, want := range []int{0, 0, 1, 1, 0} {
			if len(got[i].Moments) != want {
				t.Errorf("look %d has %d pictures of before, want %d", i, len(got[i].Moments), want)
			}
		}
		if string(got[2].Moments[0].Picture) != "Board" || got[2].Screen == nil || len(got[2].Done) != 0 {
			t.Errorf("a look back is answered with %+v, want the window of now, and of its app before", got[2])
		}
		if took[2] > time.Second || took[1] < 2*time.Second { // the second waited for something new
			t.Errorf("a look back took %s, and one that waits for news %s", took[2], took[1])
		}
	})
}
