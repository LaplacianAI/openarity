package local

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
)

func holds(files ...string) (all []hub.File) {
	for i, name := range files {
		all = append(all, hub.File{Name: name, Size: int64(i + 1)})
	}
	return all
}

// Whether a model runs here its files tell, before one of them comes.
func TestWhatRuns(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		job  providers.Job
		is   hub.Repo
		want []string
		why  string
	}{
		"a voice":                    {providers.Says, hub.Repo{Decides: "nimble", Files: holds("qev-0.8b-Q8_0.gguf")}, nil, "on the list already"},
		"Whisper files":              {providers.Hears, hub.Repo{Files: holds("ggml-base-encoder.mlmodelc.zip", "ggml-small-q8_0.bin", "in/ggml-large.bin", "ggml-silero-v6.2.0.bin", "for-tests-ggml-base.bin")}, []string{"in/ggml-large.bin", "ggml-small-q8_0.bin"}, ""},
		"PyTorch":                    {providers.Hears, hub.Repo{Files: holds("pytorch_model.bin")}, nil, "PyTorch"},
		"nothing of it":              {providers.Hears, hub.Repo{Files: holds("model.onnx", "ggml-silero-v6.2.0.bin")}, nil, "no GGUF file that hears"},
		"one that decides":           {providers.Decides, hub.Repo{Decides: "nimble", Speaks: true, Files: holds("mmproj-qev-0.8b-Q8_0.gguf", "qev-0.8b-Q8_0.gguf", "qev-0.8b-bf16.gguf")}, []string{"qev-0.8b-bf16.gguf", "qev-0.8b-Q8_0.gguf"}, ""},
		"one in parts":               {providers.Decides, hub.Repo{Decides: "kev", Files: holds("kev-00001-of-00002.gguf", "kev-00002-of-00002.gguf")}, nil, "one part"},
		"a chat model":               {providers.Decides, hub.Repo{Speaks: true, Files: holds("Qwen3-0.6B-Q8_0.gguf")}, nil, "to chat with"},
		"another model":              {providers.Decides, hub.Repo{Files: holds("model.safetensors")}, nil, "gives chances"},
		"one that decides is no ear": {providers.Hears, hub.Repo{Decides: "nimble", Files: holds("mmproj-qev.gguf", "qev-0.8b-Q8_0.gguf")}, nil, "none of them is the part for sound"},
		"a GGUF file that hears":     {providers.Hears, hub.Repo{Files: holds("mmproj-ear-Q8_0.gguf", "ear-Q8_0.gguf", "ear-bf16.gguf", "mmproj-ear-bf16.gguf")}, []string{"ear-bf16.gguf + mmproj-ear-Q8_0.gguf", "ear-Q8_0.gguf + mmproj-ear-Q8_0.gguf"}, ""},
		"two sizes in one":           {providers.Hears, hub.Repo{Files: holds("mmproj-ear-0.6B-Q8_0.gguf", "ear-0.6B-Q8_0.gguf", "mmproj-ear-1.7B-f16.gguf", "ear-1.7B-Q8_0.gguf")}, []string{"ear-1.7B-Q8_0.gguf + mmproj-ear-1.7B-f16.gguf", "ear-0.6B-Q8_0.gguf + mmproj-ear-0.6B-Q8_0.gguf"}, ""},
		"a folder for each":          {providers.Hears, hub.Repo{Files: holds("a/mmproj.gguf", "a/ear.gguf", "b/mmproj.gguf", "b/ear.gguf")}, []string{"b/ear.gguf + b/mmproj.gguf", "a/ear.gguf + a/mmproj.gguf"}, ""},
		"with no part for sound":     {providers.Hears, hub.Repo{Files: holds("ear-Q8_0.gguf")}, nil, "none of them is the part for sound"},
	} {
		files, why := Runs(c.job, c.is)
		var got []string
		for _, f := range files {
			name := f.Name
			if f.Part != nil {
				name += " + " + f.Part.Name
			}
			got = append(got, name)
		}
		if !slices.Equal(got, c.want) || (why == "") != (len(got) > 0) || !strings.Contains(why, c.why) {
			t.Errorf("%s: %q run, and %q", name, got, why)
		}
	}
}

// These are the first bytes of files there, of 28 December 2026. One that finds out when
// somebody talks is called the same, and one may be called so and be anything.
func TestWhatAWhisperFileIs(t *testing.T) {
	t.Parallel()
	begins := func(all ...uint32) []byte {
		b := []byte("lmgg")
		for _, n := range all {
			b = binary.LittleEndian.AppendUint32(b, n)
		}
		return b
	}
	for name, c := range map[string]struct {
		is          []byte
		english, no bool
	}{
		"large v3 turbo": {begins(51866, 1500, 1280, 20, 32, 448, 1280, 20, 4, 128, 2007), false, false},
		"tiny":           {begins(51865, 1500, 384, 6, 4, 448, 384, 6, 4, 80, 1), false, false},
		"base.en":        {begins(51864, 1500, 512, 8, 6, 448, 512, 8, 6, 80, 1), true, false},
		"silero":         {begins(10, 1701603699, 825061234, 355126, 65536, 131072, 33554432, 4194304, 262144, 8454144, 8388608), false, true},
		"half of it":     {begins(51866, 1500, 1280, 20), false, true},
		"another file":   {[]byte(strings.Repeat("GGUF", 12)), false, true},
		"called another": {append([]byte("GGUF"), begins(51865, 1500, 384, 6, 4, 448, 384, 6, 4, 80, 1)[4:]...), false, true},
		"odd layers":     {begins(51866, 1500, 1280, 20, 1<<30, 448, 1280, 20, 4, 128, 2007), false, true},
		"odd tones":      {begins(51866, 1500, 1280, 20, 32, 448, 1280, 20, 4, 1<<30, 2007), false, true},
		"nothing":        {nil, false, true},
	} {
		if english, err := Whispers(c.is); english != c.english || (err != nil) != c.no {
			t.Errorf("%s: English alone %v, %v", name, english, err)
		}
	}
}

// Of many the biggest is taken that leaves them their memory.
func TestWhichOfThemFits(t *testing.T) {
	t.Parallel()
	files := []hub.File{{Name: "large", Size: 3e9}, {Name: "large-q8", Size: 1.66e9}, {Name: "turbo", Size: 1.62e9}, {Name: "turbo-q8", Size: 874e6}, {Name: "medium-q5", Size: 539e6}, {Name: "small", Size: 264e6}}
	for memory, want := range map[int64]string{32 << 30: "turbo", 16 << 30: "turbo", 8 << 30: "turbo-q8", 5 << 30: "medium-q5", 1 << 30: "small"} {
		if got := Fits(files, memory); got.Name != want {
			t.Errorf("with %d GB it is %s, want %s", memory>>30, got.Name, want)
		}
	}
	if got := Fits([]hub.File{{Name: "one", Size: 900, Part: &hub.File{Size: 200}}, {Name: "less", Size: 700, Part: &hub.File{Size: 200}}}, 8000); got.Name != "less" {
		t.Errorf("with its part %s fits", got.Name)
	}
	for licence, home := range map[string]bool{"cc-by-nc-4.0": true, "CC-BY-NC-SA-4.0": true, "mit": false, "apache-2.0": false, "": false, "ncsa": false} {
		if AtHome(licence) != home {
			t.Errorf("%q is for home alone: %v", licence, !home)
		}
	}
}

// These are the first bytes of parts there, of 29 December 2026: a kind of value, and it.
func TestWhatIsForSound(t *testing.T) {
	t.Parallel()
	is := func(says string, more ...byte) []byte { return append([]byte("GGUF\x03\x00\x00\x00"+says), more...) }
	for name, c := range map[string]struct {
		begins []byte
		want   bool
	}{
		"for sound":      {is("clip.has_audio_encoder", 7, 0, 0, 0, 1, 25), true},
		"not":            {is("clip.has_audio_encoder", 7, 0, 0, 0, 0, 25), false},
		"for pictures":   {is("clip.has_vision_encoder", 7, 0, 0, 0, 1, 25), false},
		"another kind":   {is("clip.has_audio_encoder", 4, 0, 0, 0, 1, 25), false},
		"cut short":      {is("clip.has_audio_encoder", 7, 0, 0), false},
		"another file":   {append([]byte("lmgg"), is("clip.has_audio_encoder", 7, 0, 0, 0, 1)...), false},
		"nothing at all": {nil, false},
	} {
		if got := Sounds(c.begins); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
