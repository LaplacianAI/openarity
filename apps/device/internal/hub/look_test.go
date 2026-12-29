package hub

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

// site is Hugging Face as it answered on 28 December 2026, with a few of the files of each.
type site struct {
	models map[string]json.RawMessage
	asked  []string
	ranges []string
	status int
	file   []byte
}

func opens(t *testing.T) *site {
	t.Helper()
	b, err := os.ReadFile("testdata/models.json")
	if err != nil {
		t.Fatal(err)
	}
	s := &site{}
	if err := json.Unmarshal(b, &s.models); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *site) RoundTrip(r *http.Request) (*http.Response, error) {
	s.asked, s.ranges = append(s.asked, r.URL.String()), append(s.ranges, r.Header.Get("Range"))
	if s.status != 0 {
		return answer(s.status, strings.NewReader("no")), nil
	}
	if r.URL.Path == "/api/models" {
		return answer(http.StatusOK, strings.NewReader(`[{"id":"shiyammm/whisper-tamil-medium-ggml"},{"id":"gpt2"},{"id":"a/b"},{"id":"c/d"},{"id":"e/f"}]`)), nil
	}
	if name, is := strings.CutPrefix(r.URL.Path, "/api/models/"); is {
		if m := s.models[name]; m != nil {
			return answer(http.StatusOK, bytes.NewReader(m)), nil
		}
		return answer(http.StatusUnauthorized, strings.NewReader(`{"error":"Invalid username or password."}`)), nil
	}
	return answer(http.StatusPartialContent, io.MultiReader(bytes.NewReader(s.file), broken{errors.New("more than that is read")})), nil
}

// What a model is it is asked before anything of it comes.
func TestWhatIsThere(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]struct {
		Repo
		files []string
	}{
		"labqoat/qev-0.8b-GGUF":          {Repo{Licence: "apache-2.0", Speech: []string{"en"}, Decides: "nimble", Speaks: true}, []string{"mmproj-qev-0.8b-Q8_0.gguf", "qev-0.8b-Q8_0.gguf", "qev-0.8b-bf16.gguf"}},
		"ggerganov/whisper.cpp":          {Repo{Licence: "mit"}, []string{"ggml-base-encoder.mlmodelc.zip", "ggml-base.en.bin", "ggml-large-v3-turbo-q8_0.bin", "ggml-large-v3-turbo.bin", "ggml-small-q8_0.bin"}},
		"vasista22/whisper-tamil-medium": {Repo{Licence: "apache-2.0", Speech: []string{"ta"}}, []string{"pytorch_model.bin", "training_args.bin"}},
		"Qwen/Qwen3-0.6B-GGUF":           {Repo{Licence: "apache-2.0", Speaks: true}, []string{"Qwen3-0.6B-Q8_0.gguf"}},
		"meta-llama/Llama-3.2-1B":        {Repo{Licence: "llama3.2", Speech: []string{"en", "de", "fr", "it", "pt", "hi", "es", "th"}, Asks: true}, []string{"model.safetensors", "original/consolidated.00.pth"}},
	} {
		s := opens(t)
		r, err := Site{s}.Look(t.Context(), name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var files []string
		for _, f := range r.Files {
			if files = append(files, f.Name); f.Repo != name || len(f.Version) != 40 || len(f.Sum) != 64 || f.Size <= 0 {
				t.Errorf("%s: %+v", name, f)
			}
		}
		r.Files = nil
		if !slices.Equal(files, want.files) || r.Licence != want.Licence || r.Asks != want.Asks || r.Decides != want.Decides || r.Speaks != want.Speaks || !slices.Equal(r.Speech, want.Speech) {
			t.Errorf("%s is %+v with %q, want %+v with %q", name, r, files, want.Repo, want.files)
		}
		if name == "labqoat/qev-0.8b-GGUF" && !slices.Equal(s.asked, []string{"https://huggingface.co/api/models/labqoat/qev-0.8b-GGUF?blobs=true"}) {
			t.Errorf("it asked %q", s.asked)
		}
	}
}

// What is not there is told, and what cannot be a file of a model is not taken for one.
func TestWhatIsWrongThere(t *testing.T) {
	t.Parallel()
	s := opens(t)
	w := Site{s}
	if _, err := w.Look(t.Context(), "somebody/nothing"); !errors.Is(err, ErrNone) {
		t.Errorf("one that is not there: %v", err)
	}
	s.models["somebody/odd"] = json.RawMessage(`{"sha":"main","siblings":[]}`)
	if r, err := w.Look(t.Context(), "somebody/odd"); err == nil {
		t.Errorf("what has no version is %+v", r)
	}
	sums, at := strings.Repeat("a", 64), strings.Repeat("b", 40)
	s.models["somebody/sly"] = json.RawMessage(`{"sha":"` + at + `","gated":false,"siblings":[{"rfilename":"../../ggml-x.bin","size":5,"lfs":{"sha256":"` + sums + `"}},{"rfilename":"ggml-y.bin","size":5,"lfs":{"sha256":"../x"}},{"rfilename":"ggml-z.bin","size":0,"lfs":{"sha256":"` + sums + `"}},{"rfilename":"ggml-0.bin","size":5},` +
		`{"rfilename":"ggml-\u202enib.bin","size":5,"lfs":{"sha256":"` + sums + `"}},{"rfilename":"ggml-{socket}.bin","size":5,"lfs":{"sha256":"` + sums + `"}},{"rfilename":"in\\ggml-1.bin","size":5,"lfs":{"sha256":"` + sums + `"}}]}`)
	if r, err := w.Look(t.Context(), "somebody/sly"); err != nil || len(r.Files) != 0 {
		t.Errorf("files that cannot be are taken: %+v, %v", r.Files, err)
	}
	s.models["somebody/two"] = json.RawMessage(`{"sha":"` + at + `","cardData":{"license":["mit","cc-by-nc-4.0"]},"siblings":[{"rfilename":"in/ggml-தமிழ் (1).bin","size":5,"lfs":{"sha256":"` + sums + `"}}]}`)
	if r, err := w.Look(t.Context(), "somebody/two"); err != nil || r.Licence != "mit, cc-by-nc-4.0" || len(r.Files) != 1 {
		t.Errorf("one with two licences is %+v, %v", r, err)
	}
	for status, want := range map[int]string{http.StatusNotFound: ErrNone.Error(), http.StatusTooManyRequests: "Try again in a while", http.StatusBadGateway: "Try again in a while"} {
		s.status = status
		if _, err := w.Look(t.Context(), "ggerganov/whisper.cpp"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%d: %v, want %q", status, err, want)
		}
	}
}

// How a file begins is all that is read of it.
func TestHowAFileBegins(t *testing.T) {
	t.Parallel()
	s := &site{file: []byte("lmgg and so on")}
	f := File{Repo: "somebody/a-model", Version: "0123", Name: "in a/fold#er?/ggml-x.bin"}
	b, err := Site{s}.Begins(t.Context(), f, 4)
	if string(b) != "lmgg" || err != nil || !slices.Equal(s.asked, []string{"https://huggingface.co/somebody/a-model/resolve/0123/in%20a/fold%23er%3F/ggml-x.bin"}) || s.ranges[0] != "bytes=0-3" {
		t.Errorf("it begins with %q (%v), by %q %q", b, err, s.asked, s.ranges)
	}
	if at := (File{Sum: strings.Repeat("c", 64), Name: f.Name}).In("models"); at != "models"+string(os.PathSeparator)+"cccccccccccc-ggml-x.bin" {
		t.Errorf("it is kept as %q", at)
	}
}

// People paste what they have.
func TestWhichModelIsMeant(t *testing.T) {
	t.Parallel()
	for text, want := range map[string][2]string{
		"ggerganov/whisper.cpp":                                                               {"ggerganov/whisper.cpp"},
		"  https://huggingface.co/ggerganov/whisper.cpp/  ":                                   {"ggerganov/whisper.cpp"},
		"huggingface.co/labqoat/qev-0.8b-GGUF?library=llama.cpp":                              {"labqoat/qev-0.8b-GGUF"},
		"https://hf.co/a/b#files":                                                             {"a/b"},
		"https://huggingface.co/ggerganov/whisper.cpp/blob/main/ggml-large-v3-turbo-q8_0.bin": {"ggerganov/whisper.cpp", "ggml-large-v3-turbo-q8_0.bin"},
		"https://huggingface.co/a/b/resolve/main/in/x.bin?download=true":                      {"a/b", "in/x.bin"},
		"https://huggingface.co/a/b/tree/main":                                                {"a/b"},
		"ggerganov/whisper.cpp/ggml-base.bin":                                                 {"ggerganov/whisper.cpp", "ggml-base.bin"},
		"whisper":                                                                             {},
		"":                                                                                    {},
		"https://huggingface.co/datasets/a/b":                                                 {},
		"https://example.com/a/b":                                                             {"example.com/a", "b"}, // which is not there
		"../../etc/passwd":                                                                    {},
		"a b/c":                                                                               {},
	} {
		repo, file, ok := Named(text)
		if repo != want[0] || file != want[1] || ok != (want[0] != "") {
			t.Errorf("%q is %q, %q, %v, want %q", text, repo, file, ok, want)
		}
	}
}

// Who does not know a name looks for it by some words.
func TestWhatIsFound(t *testing.T) {
	t.Parallel()
	s := opens(t)
	got, err := Site{s}.Find(t.Context(), "whisper tamil & more", 3)
	if want := []string{"shiyammm/whisper-tamil-medium-ggml", "a/b", "c/d"}; err != nil || !slices.Equal(got, want) || s.asked[0] != "https://huggingface.co/api/models?limit=3&search=whisper+tamil+%26+more&sort=downloads" {
		t.Errorf("it finds %q (%v) by %q", got, err, s.asked)
	}
}
