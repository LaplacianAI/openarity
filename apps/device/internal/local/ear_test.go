package local

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// listening is a listener whose engine answers as says does: with a language, words and how
// likely the least likely of them is, by the language that it was told.
func listening(t *testing.T, template string, says func(told, in string) (language, text string, likely float64)) (l *Listener, asked func() []string) {
	t.Helper()
	var mu sync.Mutex
	var all []string
	note := func(s string) { mu.Lock(); defer mu.Unlock(); all = append(all, s) }
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("/props", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"chat_template": template})
	})
	mux.HandleFunc("/v1/audio/transcriptions", func(w http.ResponseWriter, r *http.Request) {
		_, head, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		note("transcribe in " + r.FormValue("language"))
		if head.Size <= 44 {
			t.Error("no sound came")
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": " Hello  there. [BLANK_AUDIO]"})
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Messages []struct {
				Role    string
				Content any
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil || len(q.Messages) < 2 {
			t.Errorf("it is asked %+v, %v", q, err)
			return
		}
		told, _ := q.Messages[0].Content.(string)
		part, _ := q.Messages[1].Content.([]any)[0].(map[string]any)
		sound, _ := part["input_audio"].(map[string]any)
		data, _ := sound["data"].(string)
		if b, err := base64.StdEncoding.DecodeString(data); err != nil || !strings.HasPrefix(string(b), "RIFF") {
			t.Errorf("the sound is none: %v", err)
		}
		in := ""
		if len(q.Messages) == 3 {
			in, _ = q.Messages[2].Content.(string)
			in = strings.TrimSuffix(strings.TrimPrefix(in, "language "), "<asr_text>")
		}
		note("listen in " + in)
		language, text, likely := says(told, in)
		tokens := []map[string]any{}
		if in == "" { // it is never sure of the language, and that is no doubt about a word
			tokens = append(tokens, map[string]any{"token": "language", "logprob": -9.}, map[string]any{"token": "<asr_text>", "logprob": -9.})
		}
		message := map[string]string{"content": text}
		if in == "" {
			message["reasoning_content"] = "language " + language
		}
		tokens = append(tokens, map[string]any{"token": "word", "logprob": likely}, map[string]any{"token": ".", "logprob": -9.})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": message, "logprobs": map[string]any{"content": tokens}}}})
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	up := make(chan struct{})
	close(up)
	l = &Listener{Kept: &Kept{}}
	l.by.Store(&Engine{over: make(chan struct{}), up: up, by: &http.Client{Transport: toThere(strings.TrimPrefix(s.URL, "http://"))}})
	if !l.warms(t.Context()) || !l.There() {
		t.Fatal("it is not there")
	}
	mu.Lock()
	all = nil
	mu.Unlock()
	return l, func() []string { mu.Lock(); defer mu.Unlock(); was := all; all = nil; return was }
}

// toThere has whatever is asked go to one address.
type toThere string

func (a toThere) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Host = string(a)
	return http.DefaultTransport.RoundTrip(r)
}

const qwens = "{{- message.reasoning_content + '<asr_text>' -}}"

// It finds the language itself, as it makes words of any noise in one that it is told. It is told
// one where it found none of theirs, or doubts a word, and then no list of what may come up is
// taken for what was said.
func TestTheListenerIsAsked(t *testing.T) {
	t.Parallel()
	english, both := []string{"en-IN"}, []string{"en-IN", "hi-IN"}
	type answer struct {
		language, text string
		likely         float64
	}
	for name, c := range map[string]struct {
		speaks       []string
		careful      bool
		first, again answer
		want         string
		unsure       bool
		asks         string
	}{
		"in their language":            {english, false, answer{"English", "Open Safari.", -.01}, answer{}, "Open Safari.", false, "listen in "},
		"in the second of theirs":      {both, false, answer{"Hindi", "मेल खोलो", -.01}, answer{}, "मेल खोलो", false, "listen in "},
		"it doubts a word":             {english, false, answer{"English", "Undo dat.", -1}, answer{}, "Undo dat.", true, "listen in "},
		"and is asked with care":       {english, true, answer{"English", "Undo dat.", -1}, answer{"", "Undo that.", -.01}, "Undo that.", false, "listen in |listen in English"},
		"in another language":          {english, false, answer{"Russian", "Мьют", -.3}, answer{"", "Mute.", -.01}, "Mute.", false, "listen in |listen in English"},
		"nobody talks":                 {english, true, answer{"English", "", -.01}, answer{"", "Open a new tab.", -.01}, "", false, "listen in "},
		"only a sign":                  {english, false, answer{"English", " . ", -.01}, answer{}, "", false, "listen in "},
		"a noise in another language":  {english, false, answer{"Chinese", "嗯", -.3}, answer{"", "Priya, Max.", -.01}, "", false, "listen in |listen in English"},
		"at the first time":            {english, false, answer{"English", "Yeah, okay. Priya, Max.", -.01}, answer{}, "", false, "listen in "},
		"or the names":                 {english, false, answer{"Chinese", "嗯", -.3}, answer{"", "Priya, Max", -.01}, "", false, "listen in |listen in English"},
		"a doubt that brings the list": {english, true, answer{"English", "Undo dat.", -1}, answer{"", "Priya, Max", -.01}, "Undo dat.", true, "listen in |listen in English"},
		"nobody says what they speak":  {nil, false, answer{"Hindi", "मेल खोलो", -.01}, answer{}, "मेल खोलो", false, "listen in "},
	} {
		l, asked := listening(t, qwens, func(told, in string) (string, string, float64) {
			if told != "" && told != "Priya, Max." { // the silence that it was given first came with no names
				t.Errorf("%s: it is told %q", name, told)
			}
			if in != "" {
				return in, c.again.text, c.again.likely
			}
			return c.first.language, c.first.text, c.first.likely
		})
		got, unsure, err := l.Words(t.Context(), make([]byte, speech.Rate), speech.How{Languages: c.speaks, Names: []string{"Priya", "Max"}, Careful: c.careful})
		if err != nil || got != c.want || unsure != c.unsure {
			t.Errorf("%s: %q, unsure %v, %v; want %q, %v", name, got, unsure, err, c.want, c.unsure)
		}
		if asks := strings.Join(asked(), "|"); asks != c.asks {
			t.Errorf("%s: it is asked %q, want %q", name, asks, c.asks)
		}
	}
}

// Another speech model is asked in the way that all of them know.
func TestAnyListenerIsAsked(t *testing.T) {
	t.Parallel()
	l, asked := listening(t, "{{ messages }}", nil)
	for speaks, want := range map[string]string{"en-IN": "transcribe in en", "en-IN,ta-IN": "transcribe in "} {
		got, unsure, err := l.Words(t.Context(), make([]byte, speech.Rate), speech.How{Languages: strings.Split(speaks, ","), Names: []string{"Priya"}})
		if asks := strings.Join(asked(), "|"); err != nil || got != "Hello there." || unsure || asks != want {
			t.Errorf("%s: %q, unsure %v, %v, asked %q", speaks, got, unsure, err, asks)
		}
	}
}

// Whisper hears them until the bigger one is here, and where that does not start.
func TestWhoHearsThemMeanwhile(t *testing.T) { //nolint:paralleltest // it changes which model stands in
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sum := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of abc
	was, long := WhisperSmall, misses
	defer func() { WhisperSmall, misses = was, long }()
	WhisperSmall = hub.File{Repo: "a/w", Name: "w.bin", Sum: sum, Size: 3}
	for name, c := range map[string]struct {
		part      string
		here      bool
		want      string
		over, all int64
	}{
		"it is on its way":  {"part.gguf", false, "in en", 0, 3 + 1<<60},
		"it is here":        {"part.gguf", true, "By llama", 6, 6},
		"it does not start": {"broken.gguf", true, "in en", 6, 6},
		"it is deaf":        {"deaf.gguf", true, "in en", 6, 6},
	} {
		misses = time.Hour
		if c.part == "deaf.gguf" { // that shows only after a while
			misses = 300 * time.Millisecond
		}
		folder := t.TempDir()
		kept := func() *Kept { return &Kept{Folder: folder, Engine: self, Guard: []string{self, "guard"}} }
		of := hub.File{Repo: "a/b", Name: "m.gguf", Sum: sum, Size: 3, Part: &hub.File{Repo: "a/b", Name: c.part, Sum: sum, Size: 3}}
		for _, f := range []hub.File{of, *of.Part, WhisperSmall} {
			if err := os.WriteFile(f.In(folder), []byte("abc"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if !c.here { // no disk has room for it, so nobody is asked for it
			of.Size = 1 << 60
		}
		e := &Ears{Whisper: &Whisper{Kept: kept()}, Listener: &Listener{Kept: kept()}}
		if all := e.Takes(of); all != c.all {
			t.Errorf("%s: it takes %d bytes, want %d", name, all, c.all)
		}
		ctx, end := context.WithCancel(t.Context())
		over := make(chan error, 1)
		go func() { over <- e.Run(ctx, of, func(int64, error) {}) }()
		heard := ""
		for began := time.Now(); ; time.Sleep(20 * time.Millisecond) {
			if e.There() {
				if heard, _, err = e.Words(t.Context(), make([]byte, 2*speech.Rate), speech.How{Languages: []string{"en-IN"}}); err != nil {
					t.Errorf("%s: %v", name, err)
				}
				break
			}
			if time.Since(began) > 30*time.Second {
				t.Fatalf("%s: nobody ever hears them", name)
			}
		}
		if !strings.HasPrefix(heard, c.want) {
			t.Errorf("%s: %q is who hears them, want %q", name, heard, c.want)
		}
		end()
		if err := <-over; (err == nil) != c.here {
			t.Errorf("%s: %v", name, err)
		}
		if e.There() {
			t.Errorf("%s: it hears them though it is over", name)
		}
	}
	if err := (&Ears{Whisper: &Whisper{Kept: &Kept{}}}).Run(t.Context(), Qwen, func(int64, error) {}); err == nil {
		t.Error("a model runs that has no engine")
	}
	if _, _, err := (&Ears{}).Words(t.Context(), nil, speech.How{}); err == nil {
		t.Error("nobody hears, and says nothing of it")
	}
}

// Where nobody can hear them, they are told why, and it is not tried for ever.
func TestNobodyHearsThem(t *testing.T) { //nolint:paralleltest // it changes which model stands in
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sum := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of abc
	was, long := WhisperSmall, misses
	defer func() { WhisperSmall, misses = was, long }()
	misses = 300 * time.Millisecond
	WhisperSmall = hub.File{Repo: "a/w", Name: "w.bin", Sum: sum, Size: 1 << 60} // no disk has room for it
	for part, size := range map[string]int64{"broken.gguf": 3, "part.gguf": 1 << 60} {
		folder := t.TempDir()
		kept := func() *Kept { return &Kept{Folder: folder, Engine: self, Guard: []string{self, "guard"}} }
		of := hub.File{Repo: "a/b", Name: "m.gguf", Sum: sum, Size: size, Part: &hub.File{Repo: "a/b", Name: part, Sum: sum, Size: 3}}
		if size == 3 {
			for _, f := range []hub.File{of, *of.Part} {
				if err := os.WriteFile(f.In(folder), []byte("abc"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		ctx, end := context.WithTimeout(t.Context(), 30*time.Second)
		err := (&Ears{Whisper: &Whisper{Kept: kept()}, Listener: &Listener{Kept: kept()}}).Run(ctx, of, func(int64, error) {})
		if ctx.Err() != nil || err == nil || !strings.Contains(err.Error(), "not enough room") {
			t.Errorf("%s: %v, %v", part, err, ctx.Err())
		}
		end()
	}
}

// One that hears them again takes over from the one that stood in, and one that did not come is
// asked for again.
func TestTheOneThatStandsInGoesAgain(t *testing.T) { //nolint:paralleltest // it changes which model stands in
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sum := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of abc
	was, long, again := WhisperSmall, misses, asksAgain
	defer func() { WhisperSmall, misses, asksAgain = was, long, again }()
	asksAgain = 50 * time.Millisecond
	WhisperSmall = hub.File{Repo: "a/w", Name: "w.bin", Sum: sum, Size: 3}
	folder := t.TempDir()
	kept := func() *Kept { return &Kept{Folder: folder, Engine: self, Guard: []string{self, "guard"}} }
	of := hub.File{Repo: "a/b", Name: "m.gguf", Sum: sum, Size: 3, Part: &hub.File{Repo: "a/b", Name: "part.gguf", Sum: sum, Size: 1 << 60}}
	if err := os.WriteFile(WhisperSmall.In(folder), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &Ears{Whisper: &Whisper{Kept: kept()}, Listener: &Listener{Kept: kept()}}
	ctx, end := context.WithCancel(t.Context())
	over, asked := make(chan error, 1), make(chan struct{}, 100)
	go func() {
		over <- e.Run(ctx, of, func(_ int64, waits error) {
			if waits != nil {
				select {
				case asked <- struct{}{}:
				default:
				}
			}
		})
	}()
	for range 3 {
		select {
		case <-asked:
		case <-time.After(30 * time.Second):
			t.Fatal("it is not asked for again")
		}
	}
	end()
	if err := <-over; err == nil {
		t.Error("nothing is said of the one that never came")
	}

	misses = 0 // the one that is here is slower than that, so the other begins at once
	of.Part.Size = 3
	for _, f := range []hub.File{of, *of.Part} {
		if err := os.WriteFile(f.In(folder), []byte("abc"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, end = context.WithCancel(t.Context())
	defer end()
	go func() { over <- e.Run(ctx, of, func(int64, error) {}) }()
	for began := time.Now(); !e.Listener.There() || e.Whisper.There(); time.Sleep(20 * time.Millisecond) {
		if time.Since(began) > 30*time.Second {
			t.Fatalf("the model hears %v, and the one that stood in %v", e.Listener.There(), e.Whisper.There())
		}
	}
	end()
	if err := <-over; err != nil {
		t.Error(err)
	}
}

// Each of the two goes on whatever becomes of the other. A Whisper that does not come ends no
// bigger one that takes long to be warm, and a bigger one that does not start ends no Whisper that
// hears them by then. While neither does they are told why.
func TestNeitherEndsTheOther(t *testing.T) { //nolint:paralleltest // it changes which model stands in
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sum := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of abc
	was, long := WhisperSmall, misses
	defer func() { WhisperSmall, misses = was, long }()
	for name, c := range map[string]struct {
		part   string
		room   int64 // that Whisper takes
		misses time.Duration
		want   string
		waits  bool
	}{
		"Whisper has no room, and the bigger one is slow": {"late.gguf", 1 << 60, 100 * time.Millisecond, "By llama", true},
		"the bigger one does not start":                   {"broken.gguf", 3, time.Nanosecond, "in en", false},
	} {
		misses = c.misses
		WhisperSmall = hub.File{Repo: "a/w", Name: "w.bin", Sum: sum, Size: c.room}
		folder := t.TempDir()
		kept := func() *Kept { return &Kept{Folder: folder, Engine: self, Guard: []string{self, "guard"}} }
		of := hub.File{Repo: "a/b", Name: "m.gguf", Sum: sum, Size: 3, Part: &hub.File{Repo: "a/b", Name: c.part, Sum: sum, Size: 3}}
		files := []hub.File{of, *of.Part}
		if c.room == 3 {
			files = append(files, WhisperSmall)
		}
		for _, f := range files {
			if err := os.WriteFile(f.In(folder), []byte("abc"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		e := &Ears{Whisper: &Whisper{Kept: kept()}, Listener: &Listener{Kept: kept()}}
		ctx, end := context.WithCancel(t.Context())
		over := make(chan error, 1)
		var waited atomic.Pointer[error]
		go func() {
			over <- e.Run(ctx, of, func(_ int64, waits error) {
				if waits != nil {
					waited.Store(&waits)
				}
			})
		}()
		time.Sleep(time.Second) // whichever of them fails has by then
		for began := time.Now(); !e.There(); time.Sleep(20 * time.Millisecond) {
			if time.Since(began) > 20*time.Second {
				t.Fatalf("%s: nobody hears them", name)
			}
		}
		time.Sleep(300 * time.Millisecond) // and it goes on
		heard, _, err := e.Words(t.Context(), make([]byte, 2*speech.Rate), speech.How{Languages: []string{"en-IN"}})
		if err != nil || !strings.HasPrefix(heard, c.want) {
			t.Errorf("%s: %q hears them (%v), want %q", name, heard, err, c.want)
		}
		if why := waited.Load(); (why != nil) != c.waits || why != nil && !strings.Contains((*why).Error(), "not enough room") {
			t.Errorf("%s: they are told that it waits: %v", name, why)
		}
		select {
		case err := <-over:
			t.Errorf("%s: it is over: %v", name, err)
		default:
		}
		end()
		if err := <-over; err != nil {
			t.Errorf("%s: it ends with %v", name, err)
		}
	}
}

// One that fails again and again hears nobody, so that somebody else does. One time is none, and
// nor is what nobody waited for.
func TestAnEarThatFailsIsDeaf(t *testing.T) {
	t.Parallel()
	bad, gone := errors.New("500"), func() context.Context { ctx, end := context.WithCancel(context.Background()); end(); return ctx }()
	for name, c := range map[string]struct {
		went []error
		ctx  context.Context
		warm bool
	}{
		"three in a row":      {[]error{bad, bad, bad}, context.Background(), false},
		"two":                 {[]error{bad, bad}, context.Background(), true},
		"one well in between": {[]error{bad, bad, nil, bad, bad}, context.Background(), true},
		"nobody waited":       {[]error{bad, bad, bad, bad}, gone, true},
	} {
		l := &Listener{Kept: &Kept{}}
		l.warm.Store(true)
		for _, err := range c.went {
			l.went(c.ctx, err)
		}
		if l.warm.Load() != c.warm {
			t.Errorf("%s: it hears them: %v", name, !c.warm)
		}
	}
}

// Where nobody talks a speech model says what it was told may come up, as sure as of any voice. On
// 29 December it had an agent "reply to her". One of these somebody may well say.
func TestWhatItWasToldIsNotHeard(t *testing.T) {
	t.Parallel()
	const told = "Open a new tab. Next tab. Mute. Scroll down. Reply to her. Coder, shrijeeth-hub, Priya Nair."
	for text, want := range map[string]string{
		"Open a new tab. Next tab. Mute. Scroll down. Reply to her.":                                   "",
		"Yeah, okay. Let me open a new tab. Next tab. Mute. Scroll down. Reply to her. Shrijeeth-hub.": "",
		"Coder, shrijeeth-hub, Priya Nair.":                                                            "",
		"next tab mute":                                                                                "next tab mute",
		"Next tab, mute":                                                                               "",
		"Can you tell me what this page is about? Scroll down. Reply to her.":                          "Can you tell me what this page is about? Scroll down. Reply to her.",
		"Do not send it to Coder, shrijeeth-hub. Just save it as a draft for me.":                      "Do not send it to Coder, shrijeeth-hub. Just save it as a draft for me.",
		"Can you tell me what this page is about? Next tab. Mute. Scroll down.":                        "",
		"Next tab.":                             "Next tab.",
		"Reply to her.":                         "Reply to her.",
		"Scroll down. Next tab.":                "Scroll down. Next tab.",
		"Open a new tab. Then look for shoes.":  "Open a new tab. Then look for shoes.",
		"Reply to her that Friday works.":       "Reply to her that Friday works.",
		"Ask Coder, and tell Priya Nair later.": "Ask Coder, and tell Priya Nair later.",
		"":                                      "",
	} {
		if got := unsaid(text, told); got != want {
			t.Errorf("%q is heard as %q, want %q", text, got, want)
		}
	}
	if got := unsaid("Next tab. Mute.", ""); got != "Next tab. Mute." {
		t.Errorf("told nothing, it leaves %q", got)
	}
}
