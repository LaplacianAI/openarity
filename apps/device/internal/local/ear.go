package local

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Listener is the ear on this computer (speech.Ear) by llama.cpp, with a speech model that comes
// as a GGUF file and has a part for sound.
type Listener struct {
	*Kept
	warm  atomic.Bool // it heard something already
	tells atomic.Bool // it says which language it found, and how sure it is of each word
}

// Qwen is the speech model this app was tried with (TestTheListenerItself).
var Qwen = hub.File{
	Repo: "ggml-org/Qwen3-ASR-0.6B-GGUF", Version: "b98bf4381df3b400b929dcaff0dc83b6dafe221b", Name: "Qwen3-ASR-0.6B-Q8_0.gguf",
	Size: 804749536, Sum: "05c9e10cecb37f6fc0cac0e786195dba82f12c15021f0b8a09473dbf3b6f090d",
	Part: &hub.File{
		Repo: "ggml-org/Qwen3-ASR-0.6B-GGUF", Version: "b98bf4381df3b400b929dcaff0dc83b6dafe221b", Name: "mmproj-Qwen3-ASR-0.6B-Q8_0.gguf",
		Size: 214392544, Sum: "3b5e371a03e7d14bc1b5a66f38ff3c5eec3a99b3f96deb72b3814da9adafb16d",
	},
}

// run has the model listen until ctx ends. never is called where its engine does not start. What
// it hears first takes it longer, so it is given some silence.
func (l *Listener) run(ctx context.Context, of hub.File, never func()) {
	ctx, end := context.WithCancel(ctx)
	warmed := make(chan struct{})
	defer func() {
		end()
		<-warmed
		l.warm.Store(false)
	}()
	go func() {
		defer close(warmed)
		for !l.warms(ctx) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}()
	part := ""
	if of.Part != nil {
		part = of.Part.In(l.Folder)
	}
	l.serve(ctx, hears(l.Engine, of.In(l.Folder), part), never)
}

// hears is the command that runs a model that hears, with its part for sound.
func hears(engine, model, part string) []string {
	command := []string{engine, "-m", model, "--host", Socket, "--offline", "-ngl", "99", "-np", "1", "-c", "4096"}
	if part != "" {
		command = append(command, "--mmproj", part)
	}
	return command
}

// writes is what a model writes between the language that it found and the words.
const writes = "<asr_text>"

// warms finds out how the model is asked, and has it listen to nothing.
func (l *Listener) warms(ctx context.Context) bool {
	var is struct {
		Template string `json:"chat_template"`
	}
	if l.asks(ctx, http.MethodGet, "/props", "", nil, &is) != nil {
		return false
	}
	l.tells.Store(strings.Contains(is.Template, writes))
	if _, _, err := l.Words(ctx, make([]byte, 2*speech.Rate), speech.How{}); err != nil {
		return false
	}
	l.warm.Store(true)
	return true
}

// There is whether it hears them at once.
func (l *Listener) There() bool { return l.warm.Load() && l.Kept.There() }

// Words is what is said in some sound (speech.Ear).
//
// It finds the language itself, and then it writes nothing where nobody talks. Told a language it
// makes words of any noise. So it is told one only where it found another than they speak ("mute"
// was "Мьют"), or doubted a word, and what it writes then has to be more than what it was told.
func (l *Listener) Words(ctx context.Context, sound []byte, how speech.How) (text string, unsure bool, err error) {
	if !l.tells.Load() {
		text, err = l.transcribes(ctx, sound, how)
		return text, false, err
	}
	told := usually(how)
	is, err := l.writes(ctx, sound, told, "")
	if err != nil || is.text == "" || len(how.Languages) == 0 {
		return is.text, is.unsure, err
	}
	first := language(how.Languages[0])
	theirs := slices.ContainsFunc(how.Languages, func(code string) bool { return language(code) == is.language })
	if theirs && !how.Careful || first == "" {
		return is.text, is.unsure, nil
	}
	again, err := l.writes(ctx, sound, told, first)
	switch {
	case err != nil:
		return "", false, err
	case !repeats(again.text, told):
		return again.text, again.unsure, nil
	case theirs:
		return is.text, is.unsure, nil
	}
	return "", false, nil // in no language of theirs, and nothing in one
}

// usually is what may come up: what people say to a computer, and the names in front of them.
func usually(how speech.How) string { return hint(speech.Base(how.Languages), how.Names) }

// language is what the model calls one, by its code.
func language(code string) string {
	i := slices.IndexFunc(speech.Languages, func(l speech.Language) bool { return l.Code == code })
	if i < 0 {
		return ""
	}
	name, _, _ := strings.Cut(speech.Languages[i].Name, " (")
	if name == "Tagalog" {
		return "Filipino"
	}
	return name
}

// repeats is whether some words are only what the model was told may come up, one after the
// other. One of them alone somebody may have said.
func repeats(text, told string) bool {
	return len(sentences.FindAllString(text, -1))+strings.Count(text, ",") > 1 && strings.Contains(words.Plain(told), words.Plain(text))
}

// written is what the model wrote.
type written struct {
	language, text string
	unsure         bool
}

// found is how it says in which language that is.
var found = regexp.MustCompile(`^language ([\pL ]+)`)

// doubts is how likely each word has to be. Of 48 lines by two voices of India one of the 39 that
// were right had one that was less, and four of the nine others.
const doubts = .6

func (l *Listener) writes(ctx context.Context, sound []byte, told, in string) (written, error) {
	type (
		some map[string]any
		says struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
	)
	talk := []says{
		{"system", told},
		{"user", []some{{"type": "input_audio", "input_audio": some{"format": "wav", "data": base64.StdEncoding.EncodeToString(speech.WAV(sound))}}}},
	}
	if in != "" {
		talk = append(talk, says{"assistant", "language " + in + writes})
	}
	body, err := json.Marshal(some{"messages": talk, "temperature": 0, "max_tokens": 448, "logprobs": true, "top_logprobs": 1})
	if err != nil {
		return written{}, err
	}
	var out struct {
		Choices []struct {
			Message struct {
				Text     string `json:"content"`
				Language string `json:"reasoning_content"`
			} `json:"message"`
			Logprobs struct {
				Content []struct {
					Token  string  `json:"token"`
					Likely float64 `json:"logprob"`
				} `json:"content"`
			} `json:"logprobs"`
		} `json:"choices"`
	}
	if err := l.asks(ctx, http.MethodPost, "/v1/chat/completions", "application/json", bytes.NewReader(body), &out); err != nil {
		return written{}, err
	}
	if len(out.Choices) == 0 {
		return written{}, errors.New("the ear answered nothing")
	}
	one := out.Choices[0]
	is := written{language: in, text: strings.TrimSpace(one.Message.Text)}
	if m := found.FindStringSubmatch(one.Message.Language); m != nil {
		is.language = strings.TrimSpace(m[1])
	}
	if words.Plain(is.text) == "" {
		is.text = ""
	}
	heard := one.Logprobs.Content
	if i := slices.IndexFunc(heard, func(t struct {
		Token  string  `json:"token"`
		Likely float64 `json:"logprob"`
	},
	) bool {
		return t.Token == writes
	}); i >= 0 {
		heard = heard[i+1:]
	}
	for _, t := range heard {
		is.unsure = is.unsure || words.Plain(t.Token) != "" && t.Likely < math.Log(doubts)
	}
	return is, nil
}

// transcribes is the way that every speech model is asked. It tells no more than the words.
func (l *Listener) transcribes(ctx context.Context, sound []byte, how speech.How) (string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "a.wav")
	if err != nil {
		return "", err
	}
	_, _ = file.Write(speech.WAV(sound))
	fields := [][2]string{{"response_format", "json"}, {"temperature", "0"}}
	if len(how.Languages) == 1 {
		fields = append(fields, [2]string{"language", speech.Base(how.Languages)})
	}
	for _, f := range fields {
		if err := form.WriteField(f[0], f[1]); err != nil {
			return "", err
		}
	}
	if err := form.Close(); err != nil {
		return "", err
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := l.asks(ctx, http.MethodPost, "/v1/audio/transcriptions", form.FormDataContentType(), &body, &out); err != nil {
		return "", err
	}
	return strings.Join(strings.Fields(aside.ReplaceAllString(out.Text, " ")), " "), nil
}

func (l *Listener) asks(ctx context.Context, method, at, kind string, body io.Reader, out any) error {
	by, err := l.client(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://engine"+at, body)
	if err != nil {
		return err
	}
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	resp, err := by.Do(req)
	if err != nil {
		return fmt.Errorf("the ear cannot be reached: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the ear answered %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, answerMost)).Decode(out); err != nil {
		return fmt.Errorf("the ear's answer makes no sense: %w", err)
	}
	return nil
}

// Ears are all that hear on this computer: by whisper.cpp, and by llama.cpp. Which of them it is
// goes by the model.
type Ears struct {
	Whisper  *Whisper  // or none
	Listener *Listener // or none
}

// listened is whether a model is one for llama.cpp.
func listened(of hub.File) bool { return strings.EqualFold(path.Ext(of.Name), ".gguf") }

// Engines is the program that runs a model, by its file.
func Engines(of hub.File) string {
	if listened(of) {
		return "llama-server"
	}
	return "whisper-server"
}

var errNoEar = errors.New("nothing runs such a model here")

// There is whether one of them hears them at once.
func (e *Ears) There() bool {
	return e.Listener != nil && e.Listener.There() || e.Whisper != nil && e.Whisper.There()
}

// Words is what is said in some sound (speech.Ear).
func (e *Ears) Words(ctx context.Context, sound []byte, how speech.How) (string, bool, error) {
	if e.Listener != nil && e.Listener.There() || e.Whisper == nil {
		return cmp.Or(e.Listener, &Listener{Kept: &Kept{}}).Words(ctx, sound, how)
	}
	return e.Whisper.Words(ctx, sound, how)
}

// Takes is how much there is to get of a model, with what hears them until it is here.
func (e *Ears) Takes(of hub.File) int64 {
	if listened(of) && e.Whisper != nil && !of.Seems(e.Whisper.Folder) {
		return of.Whole() + WhisperSmall.Size
	}
	return of.Whole()
}

// Run gets a model and has it listen, until ctx ends. One for llama.cpp is big: until it is here,
// and where it does not start, the small Whisper hears them. told is as in hub.Get.
func (e *Ears) Run(ctx context.Context, of hub.File, told func(at int64, waits error)) error {
	switch {
	case !listened(of) && e.Whisper != nil:
		return e.Whisper.Run(ctx, of, told)
	case !listened(of) || e.Listener == nil:
		return errNoEar
	}
	all := e.Takes(of)
	var had atomic.Int64 // of what stands in
	in, out := context.WithCancel(ctx)
	defer out()
	var stands chan struct{}
	standsIn := func() {
		if e.Whisper == nil || stands != nil {
			return
		}
		stands = make(chan struct{})
		go func() {
			defer close(stands)
			_ = e.Whisper.Run(in, WhisperSmall, func(at int64, _ error) { had.Store(at) }) // of the other they are told why it does not come
		}()
	}
	defer func() {
		if out(); stands != nil {
			<-stands
		}
	}()
	if !of.Seems(e.Listener.Folder) {
		standsIn()
	}
	if _, err := hub.Get(ctx, of, e.Listener.Folder, func(at int64, waits error) { told(at+had.Load(), waits) }); err != nil {
		if ctx.Err() == nil && stands != nil { // it hears them all the same
			told(all, nil)
			<-ctx.Done()
		}
		return err
	}
	told(all, nil)
	tries, blind := context.WithCancel(ctx)
	defer blind()
	if stands != nil {
		go func() { // until the other hears them
			for tries.Err() == nil && !e.Listener.There() {
				time.Sleep(50 * time.Millisecond)
			}
			if tries.Err() == nil {
				out()
			}
		}()
	}
	e.Listener.run(tries, of, blind)
	if ctx.Err() != nil {
		return nil
	}
	standsIn()
	if stands == nil {
		return errors.New("it does not start")
	}
	<-ctx.Done()
	return nil
}
