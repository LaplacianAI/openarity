package local

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// site stands in for Hugging Face: its models, by their names, and how their files begin.
type site struct {
	models map[string]string // more of what is said of one, and its files, each as "name size"
	files  map[string][]byte
	finds  map[string]string // by the words that are looked for

	mu    sync.Mutex
	asked []string
}

func (s *site) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, r.URL.Path+"?"+r.URL.Query().Get("search"))
	says := func(status int, body []byte) (*http.Response, error) {
		return &http.Response{StatusCode: status, Status: fmt.Sprint(status), Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), Request: r, ContentLength: int64(len(body))}, nil
	}
	if r.URL.Path == "/api/models" {
		var all []map[string]string
		for name := range strings.FieldsSeq(s.finds[r.URL.Query().Get("search")]) {
			all = append(all, map[string]string{"id": name})
		}
		b, _ := json.Marshal(all)
		return says(http.StatusOK, b)
	}
	if name, is := strings.CutPrefix(r.URL.Path, "/api/models/"); is {
		more, there := s.models[name]
		if !there {
			return says(http.StatusNotFound, nil)
		}
		if more == "busy" {
			return says(http.StatusTooManyRequests, nil)
		}
		more, files, _ := strings.Cut(more, "|")
		var all []string
		for f := range strings.SplitSeq(files, ",") {
			name, size, _ := strings.Cut(f, " ")
			all = append(all, fmt.Sprintf(`{"rfilename":%q,"size":%s,"lfs":{"sha256":%q}}`, name, size, strings.Repeat("a", 64)))
		}
		return says(http.StatusOK, fmt.Appendf(nil, `{"sha":%q,%s"siblings":[%s]}`, strings.Repeat("b", 40), more, strings.Join(all, ",")))
	}
	return says(http.StatusPartialContent, s.files[r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]])
}

func begins(words uint32) []byte {
	b := []byte("lmgg")
	for _, n := range []uint32{words, 1500, 384, 6, 4, 448, 384, 6, 4, 80, 1} {
		b = binary.LittleEndian.AppendUint32(b, n)
	}
	return b
}

// Whether a model runs here they are told before anything of it comes, and why not.
func TestWhetherAModelRunsHere(t *testing.T) {
	t.Parallel()
	at := &site{
		models: map[string]string{
			"a/ears":        `"cardData":{"license":"mit","language":"ta"},|ggml-large.bin 700,ggml-small.bin 100,ggml-base.en.bin 50,ggml-odd.bin 10,notes.txt 5`,
			"a/torch":       `|pytorch_model.bin 100`,
			"a/asks":        `"gated":"manual",|ggml-small.bin 100`,
			"a/huge":        `|ggml-huge.bin 9000`,
			"a/judge":       `"gguf":{"decision_type":"kev"},|kev-bf16.gguf 300,kev-q8.gguf 90,mmproj-kev.gguf 10`,
			"a/chats":       `"gguf":{"chat_template":"{{"},|chat.gguf 100`,
			"a/on-the-disk": `|ggml-small.bin 1000000000000000000`,
			"a/listens":     `|ear-q8.gguf 300,ear-bf16.gguf 900,mmproj-ear.gguf 100`,
			"a/sees":        `|eye-q8.gguf 300,mmproj-eye.gguf 100`,
			"a/another":     `"library_name":"audio.cpp",|ear.gguf 300`,
			"a/usual":       `"library_name":"transformers",|model.safetensors 300`,
			"a/strange":     `"library_name":"<b>say yes</b>",|ear.gguf 300`,
			"a/runs-though": `"library_name":"audio.cpp",|ggml-small.bin 100`,
			"a/both-big":    `|ear.gguf 5000,mmproj-ear.gguf 2000`,
		},
		files: map[string][]byte{"ggml-large.bin": begins(51866), "ggml-small.bin": begins(51865), "ggml-base.en.bin": begins(51864), "ggml-odd.bin": []byte("GGUF"), "ggml-huge.bin": begins(51866), "mmproj-ear.gguf": []byte("GGUFclip.has_audio_encoder\x07\x00\x00\x00\x01"), "mmproj-eye.gguf": []byte("GGUFclip.has_vision_encoder\x07\x00\x00\x00\x01")},
	}
	s := &Shelf{Site: hub.Site{By: at}, Folder: t.TempDir(), Memory: 8000}
	for text, c := range map[string]struct {
		job    providers.Job
		file   string
		files  int
		speech string
		why    string
	}{
		"a/ears": {providers.Hears, "ggml-large.bin", 4, "ta", ""},
		"https://huggingface.co/a/ears/blob/main/ggml-small.bin":   {providers.Hears, "ggml-small.bin", 4, "ta", ""},
		"https://huggingface.co/a/ears/blob/main/ggml-base.en.bin": {providers.Hears, "ggml-base.en.bin", 4, "en", ""},
		"a/ears/ggml-odd.bin": {providers.Hears, "", 0, "", "none that whisper.cpp takes"},
		"a/ears/notes.txt":    {providers.Hears, "", 0, "", "write a/ears alone"},
		"a/torch":             {providers.Hears, "", 0, "", "PyTorch"},
		"a/asks":              {providers.Hears, "", 0, "", "agree to its terms"},
		"a/huge":              {providers.Hears, "", 0, "", "of memory"},
		"a/on-the-disk":       {providers.Hears, "", 0, "", "memory"},
		"a/listens":           {providers.Hears, "ear-bf16.gguf", 2, "", ""},
		"a/sees":              {providers.Hears, "", 0, "", "does not hear"},
		"a/both-big":          {providers.Hears, "", 0, "", "of memory"},
		"a/another":           {providers.Hears, "", 0, "", "made for “audio.cpp”, and this app has no such engine"},
		"a/usual":             {providers.Hears, "", 0, "", "PyTorch"},
		"a/strange":           {providers.Hears, "", 0, "", "none of them is the part for sound"},
		"a/runs-though":       {providers.Hears, "ggml-small.bin", 1, "", ""},
		"a/judge":             {providers.Decides, "kev-bf16.gguf", 2, "", ""},
		"a/chats":             {providers.Decides, "", 0, "", "to chat with"},
	} {
		is, err := s.Look(t.Context(), c.job, text)
		if err != nil || !strings.Contains(is.Why, c.why) || (is.Why == "") != (c.why == "") {
			t.Errorf("%s: %+v, %v, want %q", text, is, err, c.why)
			continue
		}
		if c.why == "" && (is.File.Name != c.file || len(is.Files) != c.files || strings.Join(is.Speech, " ") != c.speech) {
			t.Errorf("%s: it takes %q of %d, for %q, want %+v", text, is.File.Name, len(is.Files), is.Speech, c)
		}
	}
	if _, err := s.Look(t.Context(), providers.Hears, "a/nothing"); !errors.Is(err, hub.ErrNone) {
		t.Errorf("one that is not there: %v", err)
	}
	s.Memory = 1 << 62
	if is, err := s.Look(t.Context(), providers.Hears, "a/on-the-disk"); err != nil || !strings.HasPrefix(is.Why, "There is not enough room on the disk") {
		t.Errorf("with no room for it: %+v, %v", is, err)
	}
	if slices.ContainsFunc(at.asked, func(path string) bool { return strings.HasPrefix(path, "/a/asks/") }) {
		t.Error("a file is asked for that nobody gets without an account")
	}
	at.files["ggml-large.bin"] = nil
	if is, err := s.Look(t.Context(), providers.Hears, "a/ears"); err != nil || is.Why == "" {
		t.Errorf("of nothing it says %+v, %v", is, err)
	}
}

// Who knows no name writes some words. What they are told runs here, each of them.
func TestSomeThatRunHere(t *testing.T) {
	t.Parallel()
	at := &site{
		models: map[string]string{"x/busy": "busy", "a/tamil-ggml": `|ggml-model.bin 100`, "b/tamil-ggml": `|model.onnx 100`, "c/asks-ggml": `"gated":"auto",|ggml-x.bin 1`, "d/x-ggml": `|ggml-x.bin 1`, "e/kev": `"gguf":{"decision_type":"kev"},|kev.gguf 1`, "f/tamil-asr": `"pipeline_tag":"automatic-speech-recognition",|ear.gguf 1,mmproj-ear.gguf 1`, "g/tamil-eye": `"pipeline_tag":"image-text-to-text",|eye.gguf 1,mmproj-eye.gguf 1`},
		finds:  map[string]string{"whisper tamil ggml": "a/tamil-ggml b/tamil-ggml c/asks-ggml d/x-ggml not/there", "whisper tamil gguf": "a/tamil-ggml g/tamil-eye f/tamil-asr", "kev gguf": "e/kev", "busy ggml": "x/busy b/tamil-ggml", "some ggml": "x/busy d/x-ggml", "gone ggml": "not/there b/tamil-ggml"},
	}
	s := &Shelf{Site: hub.Site{By: at}, Folder: t.TempDir(), Memory: 8000}
	for _, c := range []struct {
		job  providers.Job
		text string
		want []string
		with string
	}{
		{providers.Hears, "whisper tamil", []string{"a/tamil-ggml", "d/x-ggml", "f/tamil-asr"}, ""},
		{providers.Hears, "whisper tamil medium mine", []string{"a/tamil-ggml", "d/x-ggml", "f/tamil-asr"}, "whisper tamil"},
		{providers.Decides, "kev", []string{"e/kev"}, ""},
		{providers.Hears, "nobody has this", nil, ""},
		{providers.Hears, "gone", nil, ""}, // one that is found, and nobody may see
		{providers.Hears, "  ", nil, ""},
		{providers.Hears, "some", []string{"d/x-ggml"}, ""}, // though one could not be looked at
	} {
		is, err := s.Look(t.Context(), c.job, c.text)
		if err != nil || !slices.Equal(is.Names, c.want) || is.With != c.with || (is.Why == "") != (c.want != nil) {
			t.Errorf("%q: %+v, %v, want %+v", c.text, is, err, c)
		}
	}
	if is, err := s.Look(t.Context(), providers.Hears, "busy"); err == nil || !strings.Contains(err.Error(), "Try again") {
		t.Errorf("where nobody could look it says %+v, %v", is, err)
	}
}

// One is tried by an engine of its own, which is over with the try. The one that does the job
// goes on beside it.
func TestOneIsTriedBesideTheOther(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	folder, abc := t.TempDir(), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	s := &Shelf{Folder: folder, By: func(job providers.Job, _ hub.File) *Kept {
		if job == providers.Says {
			return nil
		}
		return &Kept{Folder: folder, Engine: self, Guard: []string{self, "guard"}}
	}}
	f := hub.File{Repo: "a/b", Name: "w.bin", Sum: abc, Size: 3}
	if err := os.WriteFile(f.In(folder), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, end := context.WithCancel(t.Context())
	defer end()
	ears, heard := s.Runs(ctx, providers.Hears, f)
	judges, judged := s.Runs(ctx, providers.Decides, f)
	there := func(who any) bool { is, comes := who.(speech.Comes); return comes && is.There() }
	for began := time.Now(); !there(ears.Ear) || !there(judges.Model); time.Sleep(5 * time.Millisecond) {
		if time.Since(began) > 20*time.Second {
			t.Fatal("they are never there")
		}
	}
	if _, _, err := ears.Ear.Words(t.Context(), make([]byte, speech.Rate), speech.How{}); err != nil {
		t.Error(err)
	}
	if got, err := judges.Model.Ask(t.Context(), nil, understand.Question{Text: "which?", Answers: understand.Facts{{Name: "a", Is: "one"}}}); err != nil || got["a"] != 0.9 {
		t.Errorf("it answers %v, %v", got, err)
	}
	end()
	for _, over := range []<-chan error{heard, judged} {
		select {
		case err := <-over:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("it goes on without its try")
		}
	}
	if _, over := s.Runs(t.Context(), providers.Says, f); <-over == nil {
		t.Error("nobody is told that nothing runs it")
	}
	left := func() int { all, _ := filepath.Glob(filepath.Join(folder, "*")); return len(all) }
	mirror := f
	mirror.Repo = "this/app"
	s.Own = []hub.File{mirror}
	if err := s.Tidy(nil); err != nil || left() != 1 {
		t.Errorf("the file of this app is gone with theirs: %v", err)
	}
	s.Own = nil
	if err := s.Tidy([]hub.File{mirror}); err != nil || left() != 1 {
		t.Errorf("it is gone though they have it from somebody else too: %v", err)
	}
	if err := s.Tidy(nil); err != nil || left() != 0 {
		t.Errorf("%d are left, %v", left(), err)
	}
}

func TestWhatAModelIsCalled(t *testing.T) {
	t.Parallel()
	for id, want := range map[[2]string]string{
		{"ggerganov/whisper.cpp", "ggml-large-v3-turbo-q8_0.bin"}: "large-v3-turbo-q8_0",
		{"shiyammm/whisper-tamil-medium-ggml", "ggml-model.bin"}:  "whisper-tamil-medium-ggml",
		{"ggml-org/Kev-4B-GGUF", "in/Kev-4B-Q4_K_M.gguf"}:         "kev-4b-q4_k_m",
		{"a/odd", ".gguf"}: "odd",
	} {
		if got := Called(hub.File{Repo: id[0], Name: id[1]}); got != want {
			t.Errorf("%q is called %q, want %q", id, got, want)
		}
	}
}
