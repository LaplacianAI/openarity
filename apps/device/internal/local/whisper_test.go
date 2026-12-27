package local

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// The engine is asked in its own way, and says back what it was asked. Before it is there
// nobody waits for it.
func TestTheEarIsAsked(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sum := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of abc
	w := &Whisper{&Kept{Of: hub.File{Name: "w.bin", Sum: sum, Size: 3}, Folder: t.TempDir(), Engine: self, Guard: []string{self, "guard"}}}
	if err := os.WriteFile(filepath.Join(w.Folder, "ba7816bf8f01-w.bin"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := make([]byte, 2*speech.Rate)
	if got, _, err := w.Words(t.Context(), second, speech.How{Language: "en"}); err == nil || w.There() {
		t.Errorf("before it is there it hears %q", got)
	}
	ctx, end := context.WithCancel(t.Context())
	over := make(chan error, 1)
	go func() { over <- w.Run(ctx, func(int64, error) {}) }()
	defer func() {
		end()
		if err := <-over; err != nil {
			t.Error(err)
		}
	}()
	for began := time.Now(); !w.There() && time.Since(began) < 20*time.Second; {
		time.Sleep(5 * time.Millisecond)
	}
	for _, c := range []struct {
		language, want string
		names          []string
		careful        bool
	}{
		{"en", "in en at 0 and 0 as verbose_json over 300, told " + inEnglish + " Coder, Priya Nair.: 32044 bytes at 16000", []string{"Coder", "Priya Nair"}, false},
		{"ta", "in ta at 0 and 0 as verbose_json over 300, told Coder.: 32044 bytes at 16000", []string{"Coder"}, false},
		{"ta", "in ta at 0 and 0 as verbose_json over 1000, told : 32044 bytes at 16000", nil, true},
		{"ta", "in ta at 0 and 0 as verbose_json over 300, told : 32044 bytes at 16000", nil, false},
	} {
		if got, _, err := w.Words(t.Context(), second, speech.How{Language: c.language, Names: c.names, Careful: c.careful}); err != nil || got != c.want {
			t.Errorf("it is asked %q (%v), want %q", got, err, c.want)
		}
	}
	for language, want := range map[string]string{"busy": "the ear answered 503 Service Unavailable", "half": "the ear's answer makes no sense: unexpected EOF"} {
		if got, _, err := w.Words(t.Context(), second, speech.How{Language: language}); err == nil || err.Error() != want || got != "" {
			t.Errorf("where it is %s: %q, %v, want %q", language, got, err, want)
		}
	}
}

// It takes as long for a word as for half a minute, unless it is told less. With too little
// it leaves off the end.
func TestHowMuchTheEarGoesOver(t *testing.T) {
	t.Parallel()
	for sound, want := range map[time.Duration]int{0: 300, time.Second: 300, 5 * time.Second: 344, 10 * time.Second: 657, 24 * time.Second: 1500, time.Minute: 1500} {
		got := span(int(sound.Seconds()*2*speech.Rate), false)
		if got != want {
			t.Errorf("%s of sound: over %d, want %d", sound, got, want)
		}
		if has := int(sound.Seconds() * 50); has < 1500 && got < has {
			t.Errorf("%s of sound have %d pieces, and it goes over %d", sound, has, got)
		}
		if careful := span(int(sound.Seconds()*2*speech.Rate), true); careful != max(1000, got) {
			t.Errorf("%s of sound: with care over %d", sound, careful)
		}
	}
}

func TestWhatTheEarHeardAreWords(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		heard []segment
		want  string
	}{
		"in parts":                 {[]segment{{Text: " Reply to Priya\nthat"}, {Text: " Friday works. "}}, "Reply to Priya that Friday works."},
		"nothing":                  {nil, ""},
		"no words":                 {[]segment{{Text: " [BLANK_AUDIO]"}, {Text: "(water running)"}, {Text: "♪ la la ♪"}, {Text: " ..."}}, ""},
		"words beside":             {[]segment{{Text: "(coughs) open the mail [door shuts]"}}, "open the mail"},
		"the same again":           {[]segment{{Text: "Next tab."}, {Text: " next tab"}, {Text: " Next tab!"}}, "Next tab."},
		"as if in a story":         {[]segment{{Text: ` "Who wrote to me?"`}}, "Who wrote to me?"},
		"in two parts of one":      {[]segment{{Text: " “Who wrote"}, {Text: " to me?”"}}, "Who wrote to me?"},
		"a word in quotes":         {[]segment{{Text: `Rename it to "invoices"`}}, `Rename it to "invoices"`},
		"two words in quotes":      {[]segment{{Text: `"a" or "b"`}}, `"a" or "b"`},
		"said twice in one go":     {[]segment{{Text: "stop, stop"}}, "stop, stop"},
		"nobody spoke, it is sure": {[]segment{{Text: "Thank you.", NoSpeech: .9, Likely: -1.2}}, ""},
		"it is unsure of that":     {[]segment{{Text: "Mute.", NoSpeech: .9, Likely: -.4}, {Text: "Open Mail.", NoSpeech: .2, Likely: -1.4}}, "Mute. Open Mail."},
	} {
		if got, unsure := said(c.heard); got != c.want || unsure {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// One word that is not likely may be another one.
func TestWhatTheEarDoubts(t *testing.T) {
	t.Parallel()
	for likely, want := range map[float64]bool{.2: true, .49: true, .5: false, .99: false} {
		s := segment{Text: "Pooro to me."}
		for _, w := range []float64{.9, likely, .8} {
			s.Words = append(s.Words, struct {
				Likely float64 `json:"probability"`
			}{w})
		}
		if _, unsure := said([]segment{{Text: "Hello."}, s}); unsure != want {
			t.Errorf("with a word at %v it doubts that: %v", likely, unsure)
		}
		s.Text = "[BLANK_AUDIO]"
		if _, unsure := said([]segment{s}); unsure {
			t.Error("it doubts what is no word")
		}
	}
}

// Where there was only a noise it may say what it was told. So nothing of that may be a yes
// to anything that is asked before it is done.
func TestNoHintIsAYes(t *testing.T) {
	t.Parallel()
	for _, line := range strings.SplitAfter(inEnglish, ". ") {
		for _, button := range []string{"Send", "Send message", "Delete", "Remove", "Pay", "Buy now", "Publish", "Post", "Submit", "Reply", "Reply all", "Open", "Allow", "Yes", "OK", "Continue", "Confirm", "Merge"} {
			if act.Yes(line, button) {
				t.Errorf("%q is a yes to %q", line, button)
			}
		}
	}
}

func TestSoundIsAFile(t *testing.T) {
	t.Parallel()
	b := wav([]byte{1, 2, 3, 4})
	if len(b) != 48 || string(b[:4]) != "RIFF" || binary.LittleEndian.Uint32(b[4:]) != 40 || string(b[36:40]) != "data" || binary.LittleEndian.Uint32(b[40:]) != 4 || b[44] != 1 {
		t.Errorf("it is % x", b)
	}
}
