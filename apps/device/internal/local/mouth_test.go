package local

import (
	"context"
	"encoding/binary"
	"errors"
	"iter"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// voices is a system that has a voice for each language but Tamil.
type voices struct{}

func (voices) For(language string) string {
	if language == "ta-IN" {
		return ""
	}
	return "Rishi"
}

func (voices) Say(_ context.Context, words, _ string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		yield([]byte(("the system: " + words + " ")[:(len(words)+13)&^1]), nil)
	}
}

// readsOut is all of what somebody says, in how many pieces, and what went wrong.
func readsOut(ctx context.Context, v speech.Voice, words, language string) (all string, err error) {
	for sound, why := range v.Say(ctx, words, language) {
		if len(sound)%2 != 0 {
			return all, errors.New("half a sample came")
		}
		all, err = all+string(sound), errors.Join(err, why)
	}
	return strings.TrimSpace(all), err
}

// speaksUp is a mouth whose model and voice are there, once it speaks.
func speaksUp(t *testing.T, m *Mouth) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m.Kept = &Kept{Folder: t.TempDir(), Engine: self, Guard: []string{self, "guard"}}
	sum := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of abc
	of := hub.File{Repo: "a/b", Name: "m.gguf", Sum: sum, Size: 3, Part: &hub.File{Repo: "a/c", Name: "somebody.wav", Sum: sum, Size: 3}}
	for _, f := range []hub.File{of, *of.Part} {
		if err := os.WriteFile(f.In(m.Folder), []byte("abc"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, end := context.WithCancel(t.Context())
	over := make(chan error, 1)
	go func() { over <- m.Run(ctx, of, func(int64, error) {}) }()
	t.Cleanup(func() {
		end()
		if err := <-over; err != nil {
			t.Error(err)
		}
		if m.There() || m.voice.Load() != nil {
			t.Error("it is over, and there")
		}
	})
	for began := time.Now(); !m.There(); time.Sleep(10 * time.Millisecond) {
		if time.Since(began) > 20*time.Second {
			t.Fatal("it never speaks")
		}
	}
}

// An answer that is not read out is lost on whoever does not look, so whatever is wrong with the
// model the voice of the system says it, and says it whole.
//
//nolint:paralleltest // it changes how long it waits
func TestWhoReadsOutHere(t *testing.T) {
	was := silentMost
	defer func() { silentMost = was }()
	silentMost = 500 * time.Millisecond
	m := &Mouth{Kept: &Kept{}, System: voices{}}
	if got, err := readsOut(t.Context(), m, "hello", "en-IN"); got != "the system: hello" || err != nil {
		t.Errorf("before its model is there it says %q, %v", got, err)
	}
	speaksUp(t, m)
	for name, c := range map[string]struct{ words, language, want string }{
		"English":             {"hello", "en-IN", "abcdefgh"},
		"other English":       {"hello", "en-US", "abcdefgh"},
		"another language":    {"vanakkam", "hi-IN", "the system: vanakkam"},
		"its engine fails":    {"broken", "en-IN", "the system: broken"},
		"it makes no sound":   {"nothing", "en-IN", "the system: nothing"},
		"it takes too long":   {"late", "en-IN", "the system: late"},
		"what nobody can say": {"vanakkam", "ta-IN", ""},
	} {
		got, err := readsOut(t.Context(), m, c.words, c.language)
		if got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%s: it says %q, %v, want %q", name, got, err, c.want)
		}
	}
	// Some of it was heard: said once more by somebody else it would be heard twice.
	if got, err := readsOut(t.Context(), m, "half", "en-IN"); got != "abcdefgh" || err == nil {
		t.Errorf("one that breaks off says %q, %v", got, err)
	}
	ctx, end := context.WithCancel(t.Context())
	end()
	if got, err := readsOut(ctx, m, "hello", "en-IN"); got != "" || !errors.Is(err, context.Canceled) {
		t.Errorf("once nobody listens it says %q, %v", got, err)
	}
}

//nolint:paralleltest // engines of their own
func TestWhichVoiceItHas(t *testing.T) {
	alone := &Mouth{Kept: &Kept{}}
	if got := alone.For("en-IN"); got != "" {
		t.Errorf("with nobody there it is %q", got)
	}
	if err := alone.Run(t.Context(), hub.File{Name: "m.gguf"}, func(int64, error) {}); err == nil {
		t.Error("it runs a model with no voice")
	}
	speaksUp(t, alone) // as in a try
	if en, hi := alone.For("en-IN"), alone.For("hi-IN"); en != "Pocket TTS" || hi != "" {
		t.Errorf("alone it has %q for English, %q for Hindi", en, hi)
	}
	if got, err := readsOut(t.Context(), alone, "broken", "en-IN"); got != "" || err == nil {
		t.Errorf("alone it says %q, %v", got, err)
	}
	if alone.Plain() != alone {
		t.Error("alone it is not who speaks with no model")
	}
	if system := (&Mouth{Kept: &Kept{}, System: voices{}}).Plain(); system != (voices{}) {
		t.Errorf("with no model it is %v", system)
	}
	if got := (&Mouth{Kept: &Kept{}, System: voices{}}).For("en-IN"); got != "Rishi" {
		t.Errorf("beside the system it is %q", got)
	}
}

// Nobody steps in at a try, so there it has all its time, and they are told how much it took.
//
//nolint:paralleltest // it changes how long it waits
func TestAloneItMayTakeItsTime(t *testing.T) {
	was := silentMost
	defer func() { silentMost = was }()
	silentMost = 300 * time.Millisecond
	m := &Mouth{Kept: &Kept{}}
	speaksUp(t, m)
	if got, err := readsOut(t.Context(), m, "late", "en-IN"); got != "too late" || err != nil {
		t.Errorf("it says %q, %v", got, err)
	}
}

// What is said next waits for it, so it may not stop for good.
//
//nolint:paralleltest // it changes how long it waits
func TestOneThatStallsIsLeft(t *testing.T) {
	was := stallsMost
	defer func() { stallsMost = was }()
	stallsMost = 300 * time.Millisecond
	m := &Mouth{Kept: &Kept{}, System: voices{}}
	speaksUp(t, m)
	began := time.Now()
	if got, err := readsOut(t.Context(), m, "stalls", "en-IN"); got != "abcd" || err == nil || time.Since(began) > 2*time.Second {
		t.Errorf("after %s it says %q, %v", time.Since(began), got, err)
	}
}

// listener is a loudspeaker that takes all at once.
type listener struct {
	mu  sync.Mutex
	all []string
}

func (*listener) Holds(bool) {}

func (l *listener) Play(_ context.Context, sound iter.Seq2[[]byte, error]) error {
	var is strings.Builder
	for b, err := range sound {
		if err != nil {
			return err
		}
		is.Write(b)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.all = append(l.all, is.String())
	return nil
}

// Its engine makes one after the other, and an answer is written faster than that. The voice may
// not change in the middle of it.
//
//nolint:paralleltest // it changes how long it waits
func TestOneVoiceReadsAWholeAnswer(t *testing.T) {
	was := silentMost
	defer func() { silentMost = was }()
	silentMost = 500 * time.Millisecond
	m, l := &Mouth{Kept: &Kept{}, System: voices{}}, &listener{}
	speaksUp(t, m)
	s := &speech.Speaking{Voice: m, Speaker: l, Speaks: func() []string { return []string{"en-IN"} }, Failed: func(err error) { t.Error(err) }}
	s.Writes("a", "One. Two. Three.\n")
	for began := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		l.mu.Lock()
		all := slices.Clone(l.all)
		l.mu.Unlock()
		if len(all) == 3 || time.Since(began) > 10*time.Second {
			if want := []string{"abcdefgh", "abcdefgh", "abcdefgh"}; !slices.Equal(all, want) {
				t.Errorf("they hear %q, want %q", all, want)
			}
			return
		}
	}
}

// Else it seems to be in use while macOS reads, and nobody knows why.
//
//nolint:paralleltest // engines of their own
func TestAVoiceThatSaysNothingIsToldOf(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := &Mouth{Kept: &Kept{Folder: t.TempDir(), Engine: self, Guard: []string{self, "guard"}}, System: voices{}}
	sum := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of abc
	of := hub.File{Repo: "a/b", Name: "m.gguf", Sum: sum, Size: 3, Part: &hub.File{Repo: "a/c", Name: "somebody.wav", Sum: sum, Size: 3}}
	mute := of.Part.In(m.Folder) + ".mute"
	for _, f := range []string{of.In(m.Folder), of.Part.In(m.Folder), mute} {
		if err := os.WriteFile(f, []byte("abc"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, end := context.WithCancel(t.Context())
	told, over := make(chan error, 100), make(chan error, 1)
	go func() { over <- m.Run(ctx, of, func(_ int64, waits error) { told <- waits }) }()
	is := func(what string, right func(error) bool) {
		t.Helper()
		for late := time.After(20 * time.Second); ; {
			select {
			case err := <-told:
				if right(err) {
					return
				}
			case <-late:
				t.Fatal(what)
			}
		}
	}
	is("nobody is told", func(err error) bool { return err != nil && strings.Contains(err.Error(), "500") })
	if m.There() {
		t.Error("it is there, and says nothing")
	}
	if err := os.Remove(mute); err != nil {
		t.Fatal(err)
	}
	is("it is not told that it speaks", func(err error) bool { return err == nil && m.There() })
	end()
	if err := <-over; err != nil {
		t.Error(err)
	}
}

// With the real engine and its model, how soon it speaks: DEVICE_TEST_MOUTH is where audio.cpp's
// server lies, and DEVICE_TEST_MOUTH_MODELS the folder with the model and its voice. What it says is
// written into that folder. Nobody hears it.
func TestTheMouthItself(t *testing.T) {
	engine, folder := os.Getenv("DEVICE_TEST_MOUTH"), os.Getenv("DEVICE_TEST_MOUTH_MODELS")
	if engine == "" || folder == "" || runtime.GOOS != "darwin" {
		t.Skip("DEVICE_TEST_MOUTH and DEVICE_TEST_MOUTH_MODELS are not set, or this is no Mac")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := &Mouth{Kept: &Kept{Folder: folder, Engine: engine, Guard: []string{self, "guard"}, By: []string{"--backend", "metal"}}}
	ctx, end := context.WithCancel(t.Context())
	over := make(chan error, 1)
	began := time.Now()
	go func() { over <- m.Run(ctx, Pocket, func(int64, error) {}) }()
	defer func() {
		end()
		if err := <-over; err != nil {
			t.Error(err)
		}
	}()
	for !m.There() {
		if time.Sleep(20 * time.Millisecond); time.Since(began) > time.Minute {
			t.Fatal("it never speaks")
		}
	}
	t.Logf("ready after %s", time.Since(began).Round(time.Millisecond))
	for i, line := range []string{"Done.", "You have three meetings today. The first one is at ten, with the design team.", "I sent the note to Priya, and the build is green."} {
		began, first, all := time.Now(), time.Duration(0), []byte(nil)
		for sound, err := range m.Say(t.Context(), line, "en-IN") {
			if err != nil {
				t.Fatal(err)
			}
			if first == 0 {
				first = time.Since(began)
			}
			all = append(all, sound...)
		}
		took, speaks := time.Since(began), time.Duration(len(all))*time.Second/(2*speech.Says)
		t.Logf("%q: begins after %s, all of it after %s, and speaks for %s", line, first.Round(time.Millisecond), took.Round(time.Millisecond), speaks.Round(10*time.Millisecond))
		if first > silentMost || took > speaks+silentMost || speaks < 300*time.Millisecond || speaks > 20*time.Second {
			t.Error("that is too slow, or too short or long")
		}
		head := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00")
		binary.LittleEndian.PutUint32(head[4:], uint32(36+len(all))) //nolint:gosec // a few seconds
		binary.LittleEndian.PutUint32(head[24:], speech.Says)        // samples
		binary.LittleEndian.PutUint32(head[28:], 2*speech.Says)      // and bytes a second
		binary.LittleEndian.PutUint32(head[40:], uint32(len(all)))   //nolint:gosec // as above
		if err := os.WriteFile(filepath.Join(folder, "said-"+strings.Repeat("i", i+1)+".wav"), append(head, all...), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
