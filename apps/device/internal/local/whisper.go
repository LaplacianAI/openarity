package local

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"runtime"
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

// Only for the trial: an Intel Mac takes too long for the small one.
func init() {
	if runtime.GOARCH == "amd64" {
		WhisperSmall.Name, WhisperSmall.Size, WhisperSmall.Sum = "ggml-base-q8_0.bin", 81768585, "c577b9a86e7e048a0b7eada054f4dd79a56bbfa911fbdacf900ac5b567cbb7d9"
	}
}

func listens(engine, model string) []string {
	return []string{engine, "-m", model, "--host", Socket}
}

// Run gets the model and runs it, until ctx ends (Kept). What it hears first takes it much
// longer than all after that, so it is given some silence.
func (w *Whisper) Run(ctx context.Context, told func(at int64, waits error)) error {
	ctx, end := context.WithCancel(ctx)
	defer end()
	go func() {
		for silence := make([]byte, 2*speech.Rate); ; {
			if _, _, err := w.Words(ctx, silence, speech.How{Language: "en"}); err == nil {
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
	return w.run(ctx, listens, told)
}

// There is whether it hears them at once.
func (w *Whisper) There() bool { return w.warm.Load() && w.Kept.There() }

// Words is what is said in some sound (speech.Ear).
func (w *Whisper) Words(ctx context.Context, sound []byte, how speech.How) (words string, unsure bool, err error) {
	by, err := w.client(ctx)
	if err != nil {
		return "", false, err
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "a.wav")
	if err != nil {
		return "", false, err
	}
	_, _ = file.Write(wav(sound))
	for _, f := range [][2]string{
		{"language", how.Language},
		{"temperature", "0"},
		{"temperature_inc", "0"},
		{"response_format", "verbose_json"},
		{"audio_ctx", strconv.Itoa(span(len(sound), how.Careful))},
		{"prompt", hint(how.Language, how.Names)},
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

// aside is what Whisper writes of what are no words: "[BLANK_AUDIO]", "(water running)".
var aside = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)|♪[^♪]*♪?`)

// sentences are what a text is made of.
var sentences = regexp.MustCompile(`.+?(?:[.?!]+(?:\s|$)|$)`)

// said is the words in what Whisper heard, and whether it doubts one of them.
func said(all []segment) (text string, unsure bool) {
	var out []string
	for _, s := range all {
		text := strings.Join(strings.Fields(aside.ReplaceAllString(s.Text, " ")), " ")
		if words.Plain(text) == "" || s.NoSpeech > .6 && s.Likely < -1 {
			continue
		}
		for _, one := range sentences.FindAllString(text, -1) {
			one = strings.TrimSpace(one)
			if n := len(out); n > 0 && strings.EqualFold(words.Plain(out[n-1]), words.Plain(one)) {
				continue // it says the same again where its window is short
			}
			out = append(out, one)
		}
		for _, w := range s.Words {
			unsure = unsure || w.Likely < sure
		}
	}
	return unquoted(strings.Join(out, " ")), unsure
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

// wav is some sound as a file.
func wav(sound []byte) []byte {
	b := make([]byte, 0, len(sound)+44)
	b = append(b, "RIFF"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(36+len(sound))) //nolint:gosec // half a minute at most
	b = append(b, "WAVEfmt "...)
	b = binary.LittleEndian.AppendUint32(b, 16)
	b = binary.LittleEndian.AppendUint16(b, 1) // as it is
	b = binary.LittleEndian.AppendUint16(b, 1) // one track
	b = binary.LittleEndian.AppendUint32(b, speech.Rate)
	b = binary.LittleEndian.AppendUint32(b, 2*speech.Rate)
	b = binary.LittleEndian.AppendUint16(b, 2)
	b = binary.LittleEndian.AppendUint16(b, 16)
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(sound))) //nolint:gosec // as above
	return append(b, sound...)
}
