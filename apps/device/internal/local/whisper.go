package local

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Whisper is the ear on this computer (speech.Ear), by whisper.cpp.
type Whisper struct {
	*Kept
	warm atomic.Bool // it heard something already
}

// WhisperSmall is the one this app was tried with (TestTheEarItself).
var WhisperSmall = hub.File{
	Repo: "ggerganov/whisper.cpp", Version: "5359861c739e955e79d9a303bcbc70fb988958b1", Name: "ggml-small-q8_0.bin",
	Size: 264464607, Sum: "49c8fb02b65e6049d5fa6c04f81f53b867b5ec9540406812c643f177317f779f",
}

// WhisperTurbo hears more of what is said, above all in other languages than English, and takes
// longer for it.
var WhisperTurbo = hub.File{
	Repo: "ggerganov/whisper.cpp", Version: "5359861c739e955e79d9a303bcbc70fb988958b1", Name: "ggml-large-v3-turbo-q8_0.bin",
	Size: 874188075, Sum: "317eb69c11673c9de1e1f0d459b253999804ec71ac4c23c17ecf5fbe24e259a1",
}

func listens(engine, model string) []string {
	return []string{engine, "-m", model, "--host", Socket}
}

// Run gets a model and runs it, until ctx ends (Kept). What it hears first takes it much
// longer than all after that, so it is given some silence.
func (w *Whisper) Run(ctx context.Context, of hub.File, told func(at int64, waits error)) error {
	ctx, end := context.WithCancel(ctx)
	warmed := make(chan struct{})
	defer func() {
		end()
		<-warmed
		w.warm.Store(false)
	}()
	go func() {
		defer close(warmed)
		for silence := make([]byte, 2*speech.Rate); ; {
			if _, _, err := w.Words(ctx, silence, speech.How{}); err == nil {
				w.warm.Store(true)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}()
	return w.run(ctx, of, listens, told)
}

// There is whether it hears them at once.
func (w *Whisper) There() bool { return w.warm.Load() && w.Kept.There() }

// Words is what is said in some sound (speech.Ear).
func (w *Whisper) Words(ctx context.Context, sound []byte, how speech.How) (words string, unsure bool, err error) {
	by, err := w.client(ctx)
	if err != nil {
		return "", false, err
	}
	language := cmp.Or(speech.ForWhisper(how.Languages), "auto")
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "a.wav")
	if err != nil {
		return "", false, err
	}
	_, _ = file.Write(speech.WAV(sound))
	for _, f := range [][2]string{
		{"language", language},
		{"temperature", "0"},
		{"temperature_inc", "0"},
		{"response_format", "verbose_json"},
		{"audio_ctx", strconv.Itoa(span(len(sound), how.Careful))},
		{"prompt", hint(language, how.Names)},
	} {
		if err := form.WriteField(f[0], f[1]); err != nil {
			return "", false, err
		}
	}
	if err := form.Close(); err != nil {
		return "", false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://engine/inference", &body)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	resp, err := by.Do(req)
	if err != nil {
		return "", false, fmt.Errorf("the ear cannot be reached: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("the ear answered %s", resp.Status)
	}
	var out struct {
		Segments []segment `json:"segments"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, answerMost)).Decode(&out); err != nil {
		return "", false, fmt.Errorf("the ear's answer makes no sense: %w", err)
	}
	words, unsure = said(out.Segments)
	return words, unsure, nil
}

// inEnglish is what people say to their computer. Told that it comes, Whisper takes "next
// tab" for "next time" less often. Where it hears nothing it may say what it was told, so
// nothing that answers a question may stand there: no "send it".
const inEnglish = "Open a new tab. Next tab. Mute. Scroll down. Reply to her."

// hint is what may come up, in the way of something that was said before.
func hint(language string, names []string) string {
	var all []string
	if language == "en" {
		all = append(all, inEnglish)
	}
	if len(names) > 0 {
		all = append(all, strings.Join(names, ", ")+".")
	}
	return strings.Join(all, " ")
}

// segment is some of what Whisper heard, and how likely it is that nobody spoke there.
type segment struct {
	Text     string  `json:"text"`
	NoSpeech float64 `json:"no_speech_prob"`
	Likely   float64 `json:"avg_logprob"`
	Words    []struct {
		Likely float64 `json:"probability"`
	} `json:"words"`
}

// span is how much of its window Whisper is to go over, in 20 ms pieces. It takes as long
// for a word as for half a minute, unless it is told less, and with more it hears better: of
// 112 lines by four voices 85 with 300, in 0.21 s each on an M1, and 98 with 1000, in 0.54.
func span(bytes int, careful bool) int {
	least := 300
	if careful {
		least = 1000
	}
	return min(1500, max(least, bytes*50/(2*speech.Rate)*5/4+32))
}

// sure is how likely each word has to be. Of those 112, 25 had one that was less, and once
// these were gone over with care 95 were right. No yes and no no was among them.
const sure = .5

// anyone is how likely the first word has to be, or nobody talks. Its larger models make a line
// of every noise ("The end of the day."), and call it speech (no_speech_prob is 0). Of 48 that
// large-v3-turbo was given it wrote words to 47, each time with a first one at .04 or less, and
// then repeats itself, as sure as of any voice. In 48 lines that were said it was .5 and more,
// but for one at .09 that it heard wrong. The small one seldom does it, and has .1 for some that
// were said: what is between the two is gone over with care (sure).
const anyone = .06

// aside is what Whisper writes of what are no words: "[BLANK_AUDIO]", "(water running)", "*Bell rings*".
var aside = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)|\*\pL[^*]*\*|♪[^♪]*♪?`)

// sentences are what a text is made of.
var sentences = regexp.MustCompile(`.+?(?:[.?!]+(?:\s|$)|$)`)

// said is the words in what Whisper heard, and whether it doubts one of them.
func said(all []segment) (text string, unsure bool) {
	var heard []string
	for _, s := range all {
		if len(s.Words) > 0 && s.Words[0].Likely < anyone {
			break // and what follows only goes on with it
		}
		text := strings.Join(strings.Fields(aside.ReplaceAllString(s.Text, " ")), " ")
		if words.Plain(text) == "" || s.NoSpeech > .6 && s.Likely < -1 {
			continue
		}
		for _, one := range once(text) { // one after the other, as not each of them ends with a sign
			if n := len(heard); n == 0 || !strings.EqualFold(words.Plain(heard[n-1]), words.Plain(one)) {
				heard = append(heard, one)
			}
		}
		for _, w := range s.Words {
			unsure = unsure || w.Likely < sure
		}
	}
	return unquoted(strings.Join(once(strings.Join(heard, " ")), " ")), unsure // as a segment may end within a sentence
}

// once is the sentences of a text, each once where it follows itself: it says the same again
// and again where its window is short.
func once(text string) (out []string) {
	for _, one := range sentences.FindAllString(text, -1) {
		one = strings.TrimSpace(one)
		if n := len(out); n == 0 || !strings.EqualFold(words.Plain(out[n-1]), words.Plain(one)) {
			out = append(out, one)
		}
	}
	return out
}

// unquoted leaves out the marks that Whisper puts around something it takes for what
// somebody says in a story.
func unquoted(s string) string {
	for _, q := range []string{`""`, "“”", "‘’", "«»"} {
		open, shut := string([]rune(q)[:1]), string([]rune(q)[1:])
		if in, is := strings.CutPrefix(s, open); is && !strings.Contains(strings.TrimSuffix(in, shut), open) {
			if in, is = strings.CutSuffix(in, shut); is {
				return in
			}
		}
	}
	return s
}
