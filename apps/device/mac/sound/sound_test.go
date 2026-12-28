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
		sound, err := (&Microphone{}).Listen(ctx, false)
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
func listens(t *testing.T, m *Microphone, alone bool) (loud func(from, to time.Time) float64, longest func() time.Duration) {
	t.Helper()
	sound, err := m.Listen(t.Context(), alone)
	if err != nil {
		t.Fatal(err)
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

// What this Mac says itself is left out, on a Mac that can. It is heard from the first moment
// all the same, as it is, and is silent for no moment as the other one takes its place.
func TestItLeavesOutWhatItSays(t *testing.T) {
	if os.Getenv("DEVICE_TEST_MICROPHONE") == "" {
		t.Skip("DEVICE_TEST_MICROPHONE is not set")
	}
	const line = "Priya asks about Friday, and she waits until noon."
	m, by := &Microphone{}, &Speaker{}
	says := func() (from, to time.Time) {
		from = time.Now()
		if err := by.Play(t.Context(), Voice{}.Say(t.Context(), line, "en-US")); err != nil {
			t.Fatal(err)
		}
		return from, time.Now()
	}
	began := time.Now()
	loud, longest := listens(t, m, true)
	for !m.Alone() {
		if time.Since(began) > 2*comesIn {
			t.Skip("this Mac cannot")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Logf("alone after %s", time.Since(began).Round(time.Millisecond))
	time.Sleep(time.Second)
	left := loud(says())
	heard, _ := listens(t, &Microphone{}, false)
	time.Sleep(time.Second)
	plain := heard(says())
	by.Soft(true)
	soft := heard(says())
	t.Logf("its own voice: %.4f of it is left, plain it is %.4f, and softly %.4f. The longest gap was %s", left, plain, soft, longest().Round(time.Millisecond))
	if left > plain/5 {
		t.Error("it hears itself")
	}
	if soft > plain/3 {
		t.Error("it is not soft")
	}
	if longest() > 300*time.Millisecond {
		t.Error("it was deaf for a while")
	}
}
