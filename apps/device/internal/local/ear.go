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
	warm  atomic.Bool  // it heard something already
	fails atomic.Int32 // how often in a row it did not hear what was said
	tells atomic.Bool  // it says which language it found, and how sure it is of each word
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
		for ctx.Err() == nil { // and again, once it was found not to hear any more
			if !l.warm.Load() {
				l.warms(ctx)
			}
			select {
			case <-ctx.Done():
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

// deafAfter is how often in a row it may fail. After that it hears nobody until it did once more
// (warms), and somebody else steps in.
const deafAfter = 3

// went notes how a try to hear something went. One that nobody waited for any more tells nothing.
func (l *Listener) went(ctx context.Context, err error) {
	switch {
	case err == nil:
		l.fails.Store(0)
	case !errors.Is(ctx.Err(), context.Canceled) && l.fails.Add(1) >= deafAfter:
		l.fails.Store(0)
		l.warm.Store(false)
	}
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
	defer func() { l.went(ctx, err) }()
	if !l.tells.Load() {
		text, err = l.transcribes(ctx, sound, how)
		return text, false, err
	}
	told := usually(how)
	is, err := l.writes(ctx, sound, told, "")
	is.text = unsaid(is.text, told)
	if err != nil || is.text == "" || len(how.Languages) == 0 {
		return is.text, is.unsure, err
	}
	first := language(how.Languages[0])
	theirs := slices.ContainsFunc(how.Languages, func(code string) bool { return language(code) == is.language })
	if theirs && !how.Careful || first == "" {
		return is.text, is.unsure, nil
	}
	again, err := l.writes(ctx, sound, told, first)
	again.text = unsaid(again.text, told)
	switch {
	case err != nil:
		return "", false, err
	case again.text != "":
		return again.text, again.unsure, nil
	case theirs:
		return is.text, is.unsure, nil
	}
	return "", false, nil // in no language of theirs, and nothing in one
}

// usually is what may come up: the names in front of them. Told what people say to a computer it
// took "next tab" for "next time" less often, and said all of that where nobody talked.
func usually(how speech.How) string { return hint("", how.Names) }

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

// itemsOf are the parts of a text: what stands between its signs.
var itemsOf = regexp.MustCompile(`[^.,;?!\n]+`)

// unsaid takes out of some words what the model was only told may come up: where nobody talks it
// says that, one after the other, and as sure as of any voice ("Next tab. Mute. Scroll down."). One
// alone somebody may have said, and two of them in this order hardly ever. Where all that is left
// is a word or two before that, nobody said them either.
func unsaid(text, told string) string {
	plain := func(s string) string { return strings.ToLower(strings.Join(words.Of(s), " ")) }
	var hints []string
	for _, h := range itemsOf.FindAllString(told, -1) {
		if h = plain(h); h != "" {
			hints = append(hints, h)
		}
	}
	all := itemsOf.FindAllStringIndex(text, -1)
	at := func(i int) int { // which hint this part ends with, or none
		is := plain(text[all[i][0]:all[i][1]])
		return slices.IndexFunc(hints, func(h string) bool { return is == h || strings.HasSuffix(is, " "+h) })
	}
	for i := 0; i+1 < len(all); i++ {
		first := at(i)
		if first < 0 || first+1 >= len(hints) || at(i+1) != first+1 {
			continue
		}
		end := i + 1
		for n := first + 2; end+1 < len(all) && n < len(hints) && at(end+1) == n; n++ {
			end++
		}
		left := strings.TrimSpace(text[:all[i][0]]) + " " + strings.TrimLeft(text[all[end][1]:], " .,;?!\n")
		left = unsaid(strings.TrimSpace(left), told)
		n := 0
		for _, part := range itemsOf.FindAllString(left, -1) {
			if part = plain(part); !slices.Contains(hints, part) { // one more of these is no word of theirs either
				n += len(strings.Fields(part))
			}
		}
		if n <= fewLeft {
			return ""
		}
		return left
	}
	return text
}

// fewLeft is how many words are nothing beside a list that nobody said: "Yeah, okay."
const fewLeft = 3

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
	if listened(of) && e.Whisper != nil && !of.Seems(e.Whisper.Folder) && !WhisperSmall.Seems(e.Whisper.Folder) {
		return of.Whole() + WhisperSmall.Size
	}
	return of.Whole()
}

// misses is after how long that a model does not hear them another does, and asksAgain after how
// long one is asked for anew that did not come.
var misses, asksAgain = 20 * time.Second, time.Hour

var errDeaf = errors.New("it does not hear")

// Run gets a model and has it listen, until ctx ends. One for llama.cpp is big: until it is here,
// and whenever it does not hear them for a while, the small Whisper does. told is as in hub.Get. An
// error is why the model does not come or hear, once nobody else hears them either.
func (e *Ears) Run(ctx context.Context, of hub.File, told func(at int64, waits error)) error {
	switch {
	case !listened(of) && e.Whisper != nil:
		return e.Whisper.Run(ctx, of, told)
	case !listened(of) || e.Listener == nil:
		return errNoEar
	}
	all := e.Takes(of)
	other := &standIn{by: e.Whisper}
	defer other.ends()
	if !of.Seems(e.Listener.Folder) {
		other.begins(ctx)
	}
	for {
		var here int64
		_, err := hub.Get(ctx, of, e.Listener.Folder, func(at int64, waits error) {
			here = at
			told(min(at+other.had.Load(), all), waits)
		})
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return err
		}
		told(here, err)
		if other.begins(ctx); !other.hears(ctx, func(waits error) { told(min(here+other.had.Load(), all), waits) }) {
			if ctx.Err() != nil {
				return err
			}
			return errors.Join(err, other.why)
		}
		told(all, nil) // somebody hears them
		select {
		case <-ctx.Done():
			return err
		case <-other.over:
			return errors.Join(err, other.why)
		case <-time.After(asksAgain):
		}
	}
	told(all, nil)
	tries, end := context.WithCancel(ctx)
	defer end()
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		e.watches(tries, ctx, other, of.Whole(), all, told)
	}()
	e.Listener.run(tries, of, end)
	end()
	<-watched
	if ctx.Err() != nil {
		return nil
	}
	other.begins(ctx)
	if !other.hears(ctx, func(waits error) { told(other.comes(of.Whole(), all, waits)) }) {
		if ctx.Err() != nil {
			return nil
		}
		return errors.Join(errDeaf, other.why)
	}
	told(all, nil)
	select {
	case <-ctx.Done():
		return nil
	case <-other.over:
		return errors.Join(errDeaf, other.why)
	}
}

// watches has the other hear them while the listener does not, and no longer, until tries ends.
// The other runs until ctx ends, so that it outlives a listener that does not start. told is
// given how the other comes: whole of all is the listener's, which is here.
func (e *Ears) watches(tries, ctx context.Context, other *standIn, whole, all int64, told func(at int64, waits error)) {
	said, waited := all, false
	var failed time.Time // when the other was last found not to come
	for heard := time.Now(); ; {
		switch {
		case e.Listener.There():
			heard, failed = time.Now(), time.Time{}
			other.ends()
		case other.gone() && failed.IsZero():
			failed = time.Now()
		case other.gone() && time.Since(failed) > asksAgain:
			failed = time.Time{}
			other.ends()      // asked for anew the next time round
			other.begins(ctx) // at once, or all seems here for a moment
		case other.over == nil && e.Whisper != nil && time.Since(heard) > misses:
			other.begins(ctx)
		}
		at, waits := all, error(nil)
		if other.over != nil && !other.by.There() {
			at, waits = other.comes(whole, all, other.lacks())
		}
		if at != said || (waits != nil) != waited {
			said, waited = at, waits != nil
			told(at, waits)
		}
		select {
		case <-tries.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// standIn is the small Whisper while it hears them for another.
type standIn struct {
	by    *Whisper // or none
	end   context.CancelFunc
	over  chan struct{} // closed once it hears nobody any more, and none while nobody asked it to
	why   error         // it does not, once that is closed
	had   atomic.Int64  // how much of it came by now, if it was not here
	waits atomic.Pointer[error]
}

// begins has it hear them, if it does not yet, until ctx ends or it is told to end.
func (s *standIn) begins(ctx context.Context) {
	if s.by == nil || s.over != nil {
		return
	}
	ctx, s.end = context.WithCancel(ctx)
	over, comes := make(chan struct{}), !WhisperSmall.Seems(s.by.Folder)
	s.over = over
	s.waits.Store(nil)
	go func() {
		defer close(over)
		s.why = s.by.Run(ctx, WhisperSmall, func(at int64, waits error) {
			if comes {
				s.had.Store(at)
			}
			s.waits.Store(&waits)
		})
	}()
}

func (s *standIn) ends() {
	if s.over != nil {
		s.end()
		<-s.over
		s.over = nil
	}
}

// gone is whether it was asked to hear them, and never will.
func (s *standIn) gone() bool {
	select {
	case <-s.over:
		return true
	default:
		return false
	}
}

// comes is what they are told of it while it does not hear them: whole of all is the listener's.
// Where it waits, something is still to come, or they would be shown nothing.
func (s *standIn) comes(whole, all int64, waits error) (int64, error) {
	had := s.had.Load()
	at := min(whole+had, all)
	if waits != nil {
		at = max(min(at, all-(WhisperSmall.Size-had), all-1), 0)
	}
	return at, waits
}

// lacks is why it does not hear them yet, or why it never will. It was asked to.
func (s *standIn) lacks() error {
	if s.gone() {
		return s.why
	}
	if waits := s.waits.Load(); waits != nil {
		return *waits
	}
	return nil
}

// hears waits until it hears them, or never will. told is given why it waits, a few times a second.
func (s *standIn) hears(ctx context.Context, told func(waits error)) bool {
	for s.over != nil && !s.by.There() {
		select {
		case <-ctx.Done():
			return false
		case <-s.over:
			return false
		case <-time.After(100 * time.Millisecond):
			if waits := s.waits.Load(); waits != nil {
				told(*waits)
			}
		}
	}
	return s.over != nil
}
