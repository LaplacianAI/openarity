//go:build darwin

package sound

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// tone is a hum of so long, a tenth of a second at a time.
func tone(lasts time.Duration) func(yield func([]byte, error) bool) {
	return func(yield func([]byte, error) bool) {
		for i := range int(lasts / (100 * time.Millisecond)) {
			b := make([]byte, 0, speech.Says/5)
			for j := range speech.Says / 10 {
				at := float64(i*speech.Says/10+j) / speech.Says
				b = binary.LittleEndian.AppendUint16(b, uint16(int16(9000*math.Sin(2*math.Pi*440*at)))) //nolint:gosec // it is one, by its bits
			}
			if !yield(b, nil) {
				return
			}
		}
	}
}

// What is played is heard, to its end, and is over at once where nobody wants more. This makes
// a sound, so it is for a Mac that hears what it says itself (TestItHearsWhatIsSaid).
func TestWhatIsPlayedIsHeard(t *testing.T) {
	if os.Getenv("DEVICE_TEST_MICROPHONE") == "" {
		t.Skip("DEVICE_TEST_MICROPHONE is not set")
	}
	ctx, mute := context.WithCancel(t.Context())
	defer mute()
	hears, err := (&Microphone{}).Listen(ctx)
	if err != nil {
		t.Fatal(err)
	}
	type piece struct { // of 20 ms that has some sound
		at time.Time // when it came, which may be late where the Mac is busy
		n  int       // and its place in all that the microphone heard, which is right then too
	}
	loud := make(chan piece, 1<<12)
	var some atomic.Bool // some came
	go func() {
		n := 0
		for heard := range hears {
			n++
			for i := 0; i+1 < len(heard); i += 2 {
				if v := int16(binary.LittleEndian.Uint16(heard[i:])); v > 2000 || v < -2000 { //nolint:gosec // it is one, by its bits
					loud <- piece{time.Now(), n}
					some.Store(true)
					break
				}
			}
		}
	}()
	when := func() (all []piece) {
		time.Sleep(700 * time.Millisecond) // what is on its way
		for {
			select {
			case is := <-loud:
				all = append(all, is)
			default:
				some.Store(false)
				return all
			}
		}
	}
	time.Sleep(time.Second)
	when()
	began := time.Now()
	if err := (&Speaker{}).Play(t.Context(), tone(1500*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	took := time.Since(began)
	all := when()
	n := len(all)
	if n == 0 {
		t.Fatal("nothing of it is heard")
	}
	first, last := all[0].at, all[n-1].at
	t.Logf("played in %s; heard from %s to %s after it began, in %d pieces of 20 ms", took, first.Sub(began), last.Sub(began), n)
	if took < 1400*time.Millisecond || took > 2500*time.Millisecond || n < 65 || first.Sub(began) > 500*time.Millisecond {
		t.Error("that is not all of it, or late")
	}
	by := &Speaker{} // which is held in the middle, at its end, and before it begins
	for name, c := range map[string]struct{ lasts, from time.Duration }{
		"in the middle": {2 * time.Second, 700 * time.Millisecond},
		"at its end":    {time.Second, 500 * time.Millisecond},
		"before it":     {500 * time.Millisecond, 0},
	} {
		const holds = time.Second
		var goes time.Time
		over := make(chan struct{})
		by.Holds(c.from == 0)
		began := time.Now()
		go func() {
			defer close(over)
			for c.from > 0 && !some.Load() { // it is heard a while after it began
				time.Sleep(time.Millisecond)
			}
			time.Sleep(c.from)
			by.Holds(true)
			time.Sleep(holds)
			goes = time.Now()
			by.Holds(false)
		}()
		if err := by.Play(t.Context(), tone(c.lasts)); err != nil {
			t.Fatal(err)
		}
		took := time.Since(began)
		<-over
		all, gap := when(), 0
		for i := range all[1:] {
			gap = max(gap, all[i+1].n-all[i].n)
		}
		quiet := time.Duration(gap) * 20 * time.Millisecond
		if c.from == 0 {
			quiet = holds + min(0, all[0].at.Sub(goes))
		}
		t.Logf("held %s: played in %s, %d pieces of 20 ms, and it was silent for %s", name, took, len(all), quiet)
		if want := int(c.lasts / (20 * time.Millisecond)); len(all) < want-10 || len(all) > want+10 || took < c.lasts+holds-100*time.Millisecond {
			t.Errorf("held %s: that is not all of it, or it does not wait", name)
		}
		if quiet < holds-200*time.Millisecond {
			t.Errorf("held %s: it is not silent", name)
		}
	}
	short, stop := context.WithCancel(t.Context())
	time.AfterFunc(time.Second, stop)
	if err := (&Speaker{}).Play(short, tone(5*time.Second)); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped it ends with %v", err)
	}
	stopped := time.Now()
	all = when()
	last = all[len(all)-1].at
	t.Logf("it was heard for %s after it was to be silent", last.Sub(stopped))
	if last.Sub(stopped) > 150*time.Millisecond {
		t.Error("it is not silent at once")
	}
}

// Nothing to play is over at once, and what cannot be made is told.
func TestNothingIsPlayed(t *testing.T) {
	if err := (&Speaker{}).Play(t.Context(), func(func([]byte, error) bool) {}); err != nil {
		t.Error(err)
	}
	no := errors.New("no voice")
	if err := (&Speaker{}).Play(t.Context(), func(yield func([]byte, error) bool) { yield(nil, no) }); !errors.Is(err, no) {
		t.Errorf("it ends with %v", err)
	}
}
