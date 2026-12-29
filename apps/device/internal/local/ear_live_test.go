package local

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// With a real engine and its model, how well and how soon they are heard: DEVICE_TEST_EAR is
// where whisper.cpp's server lies, and DEVICE_TEST_EAR_MODEL the model. With a GGUF file it is
// llama.cpp's, and DEVICE_TEST_EAR_PART the part for sound. A voice of macOS says the lines, into
// files. Nobody hears it.
func TestTheEarItself(t *testing.T) {
	engine, model := os.Getenv("DEVICE_TEST_EAR"), os.Getenv("DEVICE_TEST_EAR_MODEL")
	if engine == "" || model == "" || runtime.GOOS != "darwin" {
		t.Skip("DEVICE_TEST_EAR and DEVICE_TEST_EAR_MODEL are not set, or this is no Mac")
	}
	began := time.Now()
	w := itself(t, engine, model)
	t.Logf("ready after %s", time.Since(began).Round(time.Millisecond))
	b, err := os.ReadFile("testdata/said.txt")
	if err != nil {
		t.Fatal(err)
	}
	plain := func(s string) string { return strings.ToLower(strings.Join(words.Of(s), " ")) }
	lines, right := strings.Split(strings.TrimSpace(string(b)), "\n"), 0
	var sounds [][]byte
	var took []time.Duration
	for _, line := range lines {
		sound := spoken(t, line)
		sounds = append(sounds, sound)
		began := time.Now()
		got, unsure, err := w.Words(t.Context(), sound, speech.How{Languages: []string{"en-IN"}})
		if unsure && err == nil {
			got, _, err = w.Words(t.Context(), sound, speech.How{Languages: []string{"en-IN"}, Careful: true})
		}
		if err != nil {
			t.Fatal(err)
		}
		if took = append(took, time.Since(began)); plain(got) == plain(line) {
			right++
		} else {
			t.Logf("%q was heard as %q", line, got)
		}
	}
	slices.Sort(took)
	t.Logf("%d of %d right, half of them within %s, and all within %s", right, len(lines), took[len(took)/2].Round(time.Millisecond), took[len(took)-1].Round(time.Millisecond))
	if right < len(lines)-3 {
		t.Errorf("%d of %d are right; it was 23", right, len(lines))
	}

	quiet := func(d time.Duration) []byte { return make([]byte, int(d*2*speech.Rate/time.Second)) }
	for i, line := range lines { // as they come from a microphone
		if i%4 != 0 && i != 12 {
			continue
		}
		said := slices.Concat(quiet(500*time.Millisecond), sounds[i], quiet(1800*time.Millisecond))
		ends := time.Duration(len(quiet(500*time.Millisecond))+len(sounds[i])) * time.Second / (2 * speech.Rate)
		began := time.Now()
		var first, done time.Duration
		var got string
		h := speech.Hearing{Ear: w, Voices: speech.Voices, Say: func(is speech.Heard) {
			if is.Words != "" && first == 0 {
				first = time.Since(began)
			}
			if is.Done {
				got, done = is.Words, time.Since(began)
			}
		}}
		from := make(chan []byte)
		go func() {
			defer close(from)
			next := began
			for piece := range slices.Chunk(said, 640) { // 20 ms
				next = next.Add(20 * time.Millisecond)
				time.Sleep(time.Until(next))
				from <- piece
			}
		}()
		h.Hear(t.Context(), from)
		t.Logf("%-55q first words after %s, all of it %s after the last: %q", line, first.Round(10*time.Millisecond), (done - ends).Round(10*time.Millisecond), got)
	}
}

// itself is a real ear, once it heard something: the first is slow.
func itself(t *testing.T, engine, model string) speech.Ear {
	t.Helper()
	self, _ := os.Executable()
	kept, command := &Kept{}, listens(engine, model)
	var ear speech.Ear = &Whisper{Kept: kept}
	if strings.HasSuffix(model, ".gguf") {
		command = hears(engine, model, os.Getenv("DEVICE_TEST_EAR_PART"))
		ear = &Listener{Kept: kept}
	}
	kept.by.Store(Start(t.Context(), []string{self, "guard"}, command, "/health"))
	client(t, kept.by.Load())
	if l, is := ear.(*Listener); is && !l.warms(t.Context()) {
		t.Fatal("it does not hear")
	}
	if _, _, err := ear.Words(t.Context(), make([]byte, 2*speech.Rate), speech.How{Languages: []string{"en-IN"}}); err != nil {
		t.Fatal(err)
	}
	return ear
}

// With a real engine and its model (TestTheEarItself), nobody is heard where nobody talks. The
// noises are made here.
func TestTheEarItselfInARoomWhereNobodyTalks(t *testing.T) {
	engine, model := os.Getenv("DEVICE_TEST_EAR"), os.Getenv("DEVICE_TEST_EAR_MODEL")
	if engine == "" || model == "" {
		t.Skip("DEVICE_TEST_EAR and DEVICE_TEST_EAR_MODEL are not set")
	}
	w := itself(t, engine, model)
	how := speech.How{Languages: []string{"en-IN"}, Names: []string{"Priya Raman", "Invoices", "Blender"}}
	some := rand.New(rand.NewPCG(7, 7)) //nolint:gosec // only a noise
	for name, loud := range map[string]func(at float64) float64{
		"a room":        func(float64) float64 { return 0 },
		"a breath":      func(at float64) float64 { return .03 * math.Exp(-(at-.9)*(at-.9)/.04) },
		"a bump":        func(at float64) float64 { return .2 * math.Exp(-8*math.Abs(at-.7)) },
		"typing":        func(at float64) float64 { return .1 * math.Exp(-60*math.Mod(at, .14)) },
		"two coughs":    func(at float64) float64 { return .15 * math.Exp(-12*math.Mod(at+.3, 1)) },
		"a fan goes on": func(at float64) float64 { return .02 * min(1, max(0, at-.5)) },
	} {
		for _, soft := range []float64{.2, .7, .95} { // how dull it is
			var b []byte
			last := 0.
			for i := range 2 * speech.Rate {
				last = soft*last + (1-soft)*some.NormFloat64()
				v := last * math.Sqrt((1+soft)/(1-soft)) * (.0015 + loud(float64(i)/speech.Rate))
				b = binary.LittleEndian.AppendUint16(b, uint16(int16(32767*max(-1, min(1, v))))) //nolint:gosec // its bits
			}
			if got, _, err := w.Words(t.Context(), b, how); err != nil || got != "" {
				t.Errorf("%s, as dull as %v: %q, %v", name, soft, got, err)
			}
		}
	}
}

// spoken is a line in a voice of macOS.
func spoken(t *testing.T, line string) []byte {
	t.Helper()
	at := filepath.Join(t.TempDir(), "a.wav")
	voice := []string{"-v", "Rishi"}
	if out, _ := exec.CommandContext(t.Context(), "/usr/bin/say", "-v", "?").Output(); !bytes.Contains(out, []byte("Rishi")) {
		voice = nil
	}
	if out, err := exec.CommandContext(t.Context(), "/usr/bin/say", append(voice, "-o", at, "--data-format=LEI16@16000", line)...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	for at := 12; at+8 <= len(b); { // its parts, one after the other
		size := int(binary.LittleEndian.Uint32(b[at+4:]))
		if string(b[at:at+4]) == "data" {
			return b[at+8 : min(len(b), at+8+size)]
		}
		at += 8 + size
	}
	t.Fatal("no sound in it")
	return nil
}
