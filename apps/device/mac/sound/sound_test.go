//go:build darwin

package sound

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// A microphone is somebody's, so this listens only where it is told to:
// DEVICE_TEST_MICROPHONE is set on a Mac that hears what it says itself. There it says
// something, hears it, is muted, and hears again.
func TestItHearsWhatIsSaid(t *testing.T) {
	if os.Getenv("DEVICE_TEST_MICROPHONE") == "" {
		t.Skip("DEVICE_TEST_MICROPHONE is not set")
	}
	for round := range 2 {
		ctx, mute := context.WithCancel(t.Context())
		began := time.Now()
		sound, err := (&Microphone{}).Listen(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var first time.Duration
		loud, bytes, pieces := 0, 0, 0
		said := exec.CommandContext(t.Context(), "/usr/bin/say", "reply to Priya that Friday works")
		if err := said.Start(); err != nil {
			t.Fatal(err)
		}
		for over := time.After(6 * time.Second); over != nil; {
			select {
			case piece, more := <-sound:
				if !more {
					t.Fatal("it is gone")
				}
				if first == 0 {
					first = time.Since(began)
				}
				pieces, bytes = pieces+1, bytes+len(piece)
				for i := 0; i+1 < len(piece); i += 2 {
					if v := int16(binary.LittleEndian.Uint16(piece[i:])); v > 1000 || v < -1000 {
						loud++
					}
				}
			case <-over:
				over = nil
			}
		}
		_ = said.Wait()
		mute()
		for began := time.Now(); ; {
			if _, more := <-sound; !more {
				t.Logf("muted within %s", time.Since(began).Round(time.Millisecond))
				break
			}
		}
		lasts := time.Duration(bytes) * time.Second / (2 * speech.Rate)
		t.Logf("%d: the first after %s, %d pieces of %d bytes, %s of sound, %d loud samples", round, first.Round(time.Millisecond), pieces, bytes/max(1, pieces), lasts.Round(time.Millisecond), loud)
		if loud < 1000 {
			t.Error("it heard nothing")
		}
		if lasts < 5*time.Second || lasts > 6500*time.Millisecond {
			t.Errorf("it gave %s of sound in 6 s", lasts)
		}
	}
}

// listens has a microphone on, and gives how loud what it heard was, from one time to another.
func listens(t *testing.T, ctx context.Context, m *Microphone, alone bool) (loud func(from, to time.Time) float64, longest func() time.Duration) {
	t.Helper()
	sound, err := m.Listen(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if alone {
		m.LeaveOut()
	}
	type piece struct {
		at   time.Time
		loud float64
	}
	var mu sync.Mutex
	var all []piece
	go func() {
		for b := range sound {
			sum := 0.0
			for i := 0; i+1 < len(b); i += 2 {
				v := float64(int16(binary.LittleEndian.Uint16(b[i:]))) / (1 << 15) //nolint:gosec // it is one, by its bits
				sum += v * v
			}
			mu.Lock()
			all = append(all, piece{time.Now(), math.Sqrt(sum / float64(len(b)/2))})
			mu.Unlock()
		}
	}()
	return func(from, to time.Time) float64 {
			mu.Lock()
			defer mu.Unlock()
			sum, n := 0.0, 0
			for _, p := range all {
				if p.at.After(from) && p.at.Before(to) {
					sum, n = sum+p.loud, n+1
				}
			}
			return sum / float64(max(1, n))
		}, func() (most time.Duration) {
			mu.Lock()
			defer mu.Unlock()
			for i := 1; i < len(all); i++ {
				most = max(most, all[i].at.Sub(all[i-1].at))
			}
			return most
		}
}

// What this Mac says itself is left out from when it is told to, on a Mac that can. The first
// time that takes a second, and then none. Everybody else is as loud as before.
func TestItLeavesOutWhatItSays(t *testing.T) {
	if os.Getenv("DEVICE_TEST_MICROPHONE") == "" {
		t.Skip("DEVICE_TEST_MICROPHONE is not set")
	}
	const line = "Priya asks about Friday, and she waits until noon."
	by := &Speaker{}
	while := func(does func() error) (from, to time.Time) {
		from = time.Now()
		if err := does(); err != nil {
			t.Fatal(err)
		}
		return from, time.Now()
	}
	itself := func() error { return by.Play(t.Context(), Voice{}.Say(t.Context(), line, "en-US")) }
	other := func() error { return exec.CommandContext(t.Context(), "/usr/bin/say", "-v", "Samantha", line).Run() }

	heard, _ := listens(t, t.Context(), &Microphone{}, false)
	time.Sleep(time.Second)
	plain, before := heard(while(itself)), heard(while(other))
	m := &Microphone{}
	for round, in := range []time.Duration{2 * comesIn, time.Second} {
		ctx, mute := context.WithCancel(t.Context())
		began := time.Now()
		loud, longest := listens(t, ctx, m, true)
		for !m.Alone() {
			if time.Since(began) > in {
				t.Fatalf("time %d it is not alone after %s", round, in)
			}
			time.Sleep(time.Millisecond)
		}
		t.Logf("time %d it is alone after %s", round, time.Since(began).Round(time.Millisecond))
		time.Sleep(500 * time.Millisecond)
		from, to := while(itself)
		left, now := loud(from, to), heard(from, to)
		from, to = while(other)
		others, theirs := loud(from, to), heard(from, to)
		mute()
		t.Logf("its own voice: %.4f of %.4f is left, which was %.4f. Another program: %.4f of %.4f, which was %.4f. The longest gap was %s", left, now, plain, others, theirs, before, longest().Round(time.Millisecond))
		if left > plain/5 || others > before/5 {
			t.Error("it hears this Mac")
		}
		if now < plain/2 || theirs < before/2 {
			t.Error("this Mac is not as loud as it was")
		}
		for began := time.Now(); m.Alone(); time.Sleep(time.Millisecond) {
			if time.Since(began) > time.Second {
				t.Fatal("it goes on")
			}
		}
		if theirs = heard(while(other)); theirs < before/2 {
			t.Errorf("once it is muted another program is at %.4f, which was at %.4f", theirs, before)
		}
	}
}
