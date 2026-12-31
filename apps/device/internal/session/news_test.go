package session

import (
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
)

// happened is what came and went, of which it notes since when it is asked.
type happened struct {
	mu    sync.Mutex
	since []time.Time
	lines []string
	mute  bool // only how it looks changed
}

func (h *happened) Since(_ act.App, since time.Time) ([]string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.since = append(h.since, since)
	return h.lines, !h.mute
}

// What came and went stands before the window, as something that gives no order. With none there is not a word.
func TestWhatHappenedBetweenTwoLooks(t *testing.T) {
	t.Parallel()
	s := New(newBrain(func(*run) {}), mac, nil, &person{}, nil, nil)
	if got, _ := s.between(act.App{}, time.Now()); got != "" {
		t.Errorf("with nobody to tell, it says %q", got)
	}
	h := &happened{}
	s.Hears(h)
	if got, _ := s.between(act.App{}, time.Now()); got != "" {
		t.Errorf("of nothing it says %q", got)
	}
	h.lines = []string{"came “Error”", "went “Error”"}
	got, _ := s.between(act.App{}, time.Now())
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
	first, second := h.since[0].Sub(began), h.since[1].Sub(began)
	if first > time.Second || second < 3*time.Second || second > 4*time.Second {
		t.Errorf("it is told since %s, and then since %s", first, second)
	}
}
