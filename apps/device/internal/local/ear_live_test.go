package local

import (
	"bytes"
	"encoding/binary"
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
// where whisper.cpp's server lies, and DEVICE_TEST_EAR_MODEL the model. A voice of macOS
// says the lines, into files. Nobody hears it.
func TestTheEarItself(t *testing.T) {
	engine, model := os.Getenv("DEVICE_TEST_EAR"), os.Getenv("DEVICE_TEST_EAR_MODEL")
	if engine == "" || model == "" || runtime.GOOS != "darwin" {
		t.Skip("DEVICE_TEST_EAR and DEVICE_TEST_EAR_MODEL are not set, or this is no Mac")
	}
	self, _ := os.Executable()
	w := &Whisper{Kept: &Kept{}}
	e := Start(t.Context(), []string{self, "guard"}, listens(engine, model), "/health")
	w.by.Store(e)
	began := time.Now()
	client(t, e)
	if _, _, err := w.Words(t.Context(), make([]byte, 2*speech.Rate), speech.How{Languages: []string{"en-IN"}}); err != nil { // the first is slow
		t.Fatal(err)
	}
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
		h := speech.Hearing{Ear: w, Say: func(is speech.Heard) {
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
