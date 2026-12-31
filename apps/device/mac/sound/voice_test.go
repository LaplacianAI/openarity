//go:build darwin

package sound

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// Each voice of macOS says its line into memory, and nothing is heard of that here.
func TestAVoiceOfMacOS(t *testing.T) {
	v := Voice{}
	for language, line := range map[string]string{"en-US": "Priya asks about Friday.", "en-GB": "She needs to know by noon.", "ta-IN": "ப்ரியா காத்திருக்கிறார்.", "hi-IN": "उसे दोपहर तक जानना है।"} {
		name := v.For(language)
		if name == "" {
			t.Logf("this Mac has no voice for %s", language)
			continue
		}
		began, first, loud, bytes := time.Now(), time.Duration(0), 0.0, 0
		for sound, err := range v.Say(t.Context(), line, language) {
			if err != nil {
				t.Fatalf("%s: %v", language, err)
			}
			if first == 0 {
				first = time.Since(began)
			}
			bytes += len(sound)
			for i := 0; i+1 < len(sound); i += 2 {
				loud = max(loud, math.Abs(float64(int16(binary.LittleEndian.Uint16(sound[i:]))))) //nolint:gosec // it is one, by its bits
			}
		}
		lasts := time.Duration(bytes) * time.Second / (2 * speech.Says)
		if lasts < 700*time.Millisecond || lasts > 6*time.Second || loud < 1000 {
			t.Errorf("%s says %q in %s, as loud as %v", name, line, lasts, loud)
		}
		t.Logf("%s, %s: the first after %s, %s in all, made in %s", language, name, first.Round(time.Millisecond), lasts.Round(10*time.Millisecond), time.Since(began).Round(time.Millisecond))
	}
	if name := v.For("xx-XX"); name != "" {
		t.Errorf("%s speaks what nobody does", name)
	}
	for _, err := range v.Say(t.Context(), "Hello", "xx-XX") {
		if !errors.Is(err, errNoVoice) {
			t.Errorf("with no voice for it: %v", err)
		}
	}
}

// Nobody waits for the rest of a sentence, and several are made at once.
func TestAVoiceEndsAtOnce(t *testing.T) {
	v := Voice{}
	if v.For("en-US") == "" {
		t.Skip("this Mac has no English voice")
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	n := 0
	for _, err := range v.Say(ctx, "One two three four five six seven eight nine ten.", "en-US") {
		if n++; n == 1 {
			stop()
			time.Sleep(20 * time.Millisecond)
		} else if err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}
	// Two are, as the next sentence is made while one is read out. macOS makes them one after the
	// other, so many more at once wait longer than anybody waits for a voice.
	over := make(chan int, 3)
	for range cap(over) {
		go func() {
			bytes := 0
			for sound, err := range v.Say(t.Context(), "One two three.", "en-US") {
				if bytes += len(sound); err != nil {
					t.Error(err)
				}
			}
			over <- bytes
		}()
	}
	for range cap(over) {
		if bytes := <-over; bytes < speech.Says {
			t.Errorf("one of several has %d bytes", bytes)
		}
	}
	for _, err := range v.Say(t.Context(), "One two three.", "en-US") {
		if err != nil {
			t.Error(err)
		}
		break // whoever has enough
	}
}
