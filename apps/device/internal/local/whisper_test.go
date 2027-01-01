package local

import (
	"context"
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
	of := hub.File{Name: "w.bin", Sum: sum, Size: 3}
	w := &Whisper{Kept: &Kept{Folder: t.TempDir(), Engine: self, Guard: []string{self, "guard"}}}
	if err := os.WriteFile(filepath.Join(w.Folder, "ba7816bf8f01-w.bin"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := make([]byte, 2*speech.Rate)
	if got, _, err := w.Words(t.Context(), second, speech.How{Languages: []string{"en-IN"}}); err == nil || w.There() {
		t.Errorf("before it is there it hears %q", got)
	}
	ctx, end := context.WithCancel(t.Context())
	over := make(chan error, 1)
	go func() { over <- w.Run(ctx, of, func(int64, error) {}) }()
	defer func() {
		end()
		if err := <-over; err != nil {
			t.Error(err)
		}
	}()
	for began := time.Now(); !w.There(); time.Sleep(5 * time.Millisecond) {
		if time.Since(began) > 20*time.Second {
			t.Fatal("it is never there")
		}
	}
	for _, c := range []struct {
		language, want string
		names          []string
		careful        bool
	}{
		{"en", "in en at 0 and 0 as verbose_json over 300, told Open a new tab + Next tab + Coder + Priya Nair: 32044 bytes at 16000", []string{"Coder", "Priya Nair"}, false},
		{"en", "", []string{"Echo", "Priya Nair"}, false},
		{"ta", "in ta at 0 and 0 as verbose_json over 300, told Coder: 32044 bytes at 16000", []string{"Coder"}, false},
		{"ta", "in ta at 0 and 0 as verbose_json over 1000, told : 32044 bytes at 16000", nil, true},
		{"ta", "in ta at 0 and 0 as verbose_json over 300, told : 32044 bytes at 16000", nil, false},
		{"or-IN", "in auto at 0 and 0 as verbose_json over 300, told : 32044 bytes at 16000", nil, false},
	} {
		if got, _, err := w.Words(t.Context(), second, speech.How{Languages: []string{c.language}, Names: c.names, Careful: c.careful}); err != nil || got != c.want {
			t.Errorf("it is asked %q (%v), want %q", got, err, c.want)
		}
	}
	for language, want := range map[string]string{"busy": "the ear answered 503 Service Unavailable", "half": "the ear's answer makes no sense: unexpected EOF"} {
		if got, _, err := w.Words(t.Context(), second, speech.How{Languages: []string{language}}); err == nil || err.Error() != want || got != "" {
			t.Errorf("where it is %s: %q, %v, want %q", language, got, err, want)
		}
	}
}

// Until its engine answers nobody is told that a model is there, and an ear has to have
// heard something first: what they say before that would be lost.
func TestAnEngineThatIsNotUpIsNotThere(t *testing.T) {
	t.Parallel()
	ctx, end := context.WithCancel(t.Context())
	slow, ready := &Kept{}, &Kept{}
	slow.by.Store(start(ctx, "slow"))
	ready.by.Store(start(ctx, "ready"))
	defer func() {
		end()
		<-slow.by.Load().Over()
		<-ready.by.Load().Over()
	}()
	if ready.There() {
		t.Error("it is there before it is up")
	}
	for began := time.Now(); !ready.There(); time.Sleep(5 * time.Millisecond) {
		if time.Since(began) > 20*time.Second {
			t.Fatal("it is never there")
		}
	}
	time.Sleep(100 * time.Millisecond)
	if slow.There() {
		t.Error("one that is not up yet is there")
	}
	w := &Whisper{Kept: ready}
	if w.There() {
		t.Error("an ear is there, and has heard nothing yet")
	}
	w.warm.Store(true)
	if !w.There() {
		t.Error("then it is not there")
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
		"signs of a sum":           {[]segment{{Text: "What is 2 * 3 * 4?"}}, "What is 2 * 3 * 4?"},
		"no words":                 {[]segment{{Text: " [BLANK_AUDIO]"}, {Text: "(water running)"}, {Text: "♪ la la ♪"}, {Text: " ..."}}, ""},
		"words beside":             {[]segment{{Text: "(coughs) open the mail [door shuts]"}}, "open the mail"},
		"the same again":           {[]segment{{Text: "Next tab."}, {Text: " next tab"}, {Text: " Next tab!"}}, "Next tab."},
		"twice in one":             {[]segment{{Text: " What is new? What is new?"}}, "What is new?"},
		"and once more after that": {[]segment{{Text: "Next tab. Next tab."}, {Text: "next tab"}}, "Next tab."},
		"cut within one of many":   {[]segment{{Text: " Go back. Go back. Go"}, {Text: " back. Go back. Go"}, {Text: " back."}}, "Go back."},
		"two that are alike":       {[]segment{{Text: "Open 3.5 of it. Open it. Is it v1.2?"}}, "Open 3.5 of it. Open it. Is it v1.2?"},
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

// A larger model writes a line for a noise, and is hardly sure of its first word. Then it may
// say that line over and over, and is very sure of it.
func TestWhereNobodyTalks(t *testing.T) {
	t.Parallel()
	heard := func(text string, likely ...float64) (s segment) {
		s.Text = text
		for _, w := range likely {
			s.Words = append(s.Words, struct {
				Likely float64 `json:"probability"`
			}{w})
		}
		return s
	}
	for name, c := range map[string]struct {
		heard  []segment
		want   string
		unsure bool
	}{
		"a line for a noise":     {[]segment{heard("The end of the day is a new tab.", .02, .02, .36, .66)}, "", false},
		"over and over":          {[]segment{heard("Next tab.", .03, .9), heard("Next tab.", .97, .99), heard("Open it.", .98, .99)}, "", false},
		"a noise after a voice":  {[]segment{heard("Open Mail.", .9, .95), heard("The end.", .03, .4), heard("The end.", .99, .99)}, "Open Mail.", false},
		"what makes a sound":     {[]segment{heard("*Bell rings*", .4, .6)}, "", false},
		"a voice that is quiet":  {[]segment{heard("Volume up.", .1, .76)}, "Volume up.", true},
		"a word in it is hardly": {[]segment{heard("Reply to Pooro.", .9, .9, .02)}, "Reply to Pooro.", true},
	} {
		if got, unsure := said(c.heard); got != c.want || unsure != c.unsure {
			t.Errorf("%s: %q, and it doubts that: %v", name, got, unsure)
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
