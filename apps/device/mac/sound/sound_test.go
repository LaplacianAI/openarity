//go:build darwin

package sound

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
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
		sound, err := Microphone{}.Listen(ctx)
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
