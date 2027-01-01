package local

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// With Hugging Face itself and a real engine: DEVICE_TEST_SHELF is a folder that a model of
// 264 MB may come to, and DEVICE_TEST_EAR where whisper.cpp's server lies. It is looked for,
// comes, and hears a line that a voice of macOS says into a file. Nobody hears that.
func TestTheShelfItself(t *testing.T) {
	folder, engine := os.Getenv("DEVICE_TEST_SHELF"), os.Getenv("DEVICE_TEST_EAR")
	if folder == "" || engine == "" {
		t.Skip("DEVICE_TEST_SHELF and DEVICE_TEST_EAR are not set")
	}
	self, _ := os.Executable()
	s := &Shelf{Folder: folder, Memory: 16 << 30, By: func(providers.Job, hub.File) *Kept {
		return &Kept{Folder: folder, Engine: engine, Guard: []string{self, "guard"}}
	}}
	for job, texts := range map[providers.Job][]string{
		providers.Hears:   {"ggerganov/whisper.cpp", "https://huggingface.co/distil-whisper/distil-large-v3.5-ggml", "vasista22/whisper-tamil-medium", "whisper tamil", "ggml-org/whisper-vad", "openai/whisper-small"},
		providers.Decides: {"ggml-org/Kev-4B-GGUF", "ggml-org/Laya-GGUF", "Qwen/Qwen3-0.6B-GGUF", "kev", "ggml-org/Clef-GGUF"},
	} {
		for _, text := range texts {
			began := time.Now()
			is, err := s.Look(t.Context(), job, text)
			t.Logf("%s %s, in %s: %s of %d, %s, for %q; %s %q %v", job, text, time.Since(began).Round(time.Millisecond), is.File.ID(), len(is.Files), is.Licence, is.Speech, is.Why, is.Names, err)
		}
	}
	is, err := s.Look(t.Context(), providers.Hears, WhisperSmall.ID())
	if err != nil || is.File != WhisperSmall {
		t.Fatalf("it is %+v by now, %v", is.File, err)
	}
	began := time.Now()
	if err := s.Get(t.Context(), is.File, func(int64, error) {}); err != nil {
		t.Fatal(err)
	}
	t.Logf("it is here after %s", time.Since(began).Round(time.Second))
	own, over := s.Runs(t.Context(), providers.Hears, is.File)
	began = time.Now()
	for there, _ := own.Ear.(speech.Comes); !there.There(); time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-over:
			t.Fatal(err)
		default:
		}
	}
	t.Logf("it can be asked after %s", time.Since(began).Round(time.Millisecond))
	for _, line := range []string{"Reply to Priya that Friday works for me.", "Open the calendar and show me next week.", "Scroll down."} {
		sound, began := spoken(t, line), time.Now()
		quick, _, err := own.Ear.Words(t.Context(), sound, speech.How{Languages: []string{"en-IN"}})
		took := time.Since(began)
		began = time.Now()
		careful, _, err2 := own.Ear.Words(t.Context(), sound, speech.How{Languages: []string{"en-IN"}, Careful: true})
		t.Logf("%q is heard as %q in %s, and with care as %q in %s", line, quick, took.Round(time.Millisecond), careful, time.Since(began).Round(time.Millisecond))
		if err != nil || err2 != nil || !strings.EqualFold(careful, line) {
			t.Errorf("%v, %v", err, err2)
		}
	}
}
