package openai

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/check"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

func says(words string) string {
	b, _ := json.Marshal(map[string]string{"text": words})
	return string(b)
}

// Whisper reads the end of what it is told where that is long, and gives up on a language
// that it does not know. A gateway may want no key, and is told none then.
func TestWhatWhisperIsNotTold(t *testing.T) {
	t.Parallel()
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		got = r
		_, _ = io.WriteString(w, says("Hello."))
	}))
	defer srv.Close()
	how := speech.How{Languages: []string{"or-IN"}}
	for i := range 50 {
		how.Names = append(how.Names, fmt.Sprintf("Somebody with a long name, %d", i))
	}
	if _, _, err := Ear(offer.Access{Model: "m", Address: srv.URL}).Words(t.Context(), nil, how); err != nil {
		t.Fatal(err)
	}
	if prompt := got.FormValue("prompt"); len(prompt) > promptMost+60 || !strings.HasPrefix(prompt, "Somebody with a long name, 0, ") {
		t.Errorf("it is told %d letters: %s", len(prompt), prompt)
	}
	if _, is := got.MultipartForm.Value["language"]; is {
		t.Errorf("it is told that they speak %q", got.FormValue("language"))
	}
	if _, is := got.Header["Authorization"]; is {
		t.Errorf("with no key it is told %q", got.Header.Get("Authorization"))
	}
}

func TestThoseWhoTakeIt(t *testing.T) {
	t.Parallel()
	wav := func(a check.Asked) []byte { return a.File[min(44, len(a.File)):] }
	inPrompt := func(a check.Asked) []string {
		if a.Form.Get("prompt") == "" {
			return nil
		}
		return strings.Split(strings.TrimSuffix(a.Form.Get("prompt"), "."), ", ")
	}
	const listed = `{"object":"list","data":[{"id":"gpt-hear-2","object":"model","created":1798000000,"owned_by":"openai"},{"id":"old","created":5,"active":false},{"id":"whisper-large-v4","created":1797000000,"active":true}]}`
	has := []offer.Model{{Name: "gpt-hear-2", Made: 1798000000}, {Name: "whisper-large-v4", Made: 1797000000}}
	gateway := offer.Provider{ID: "gateway", Name: "Your gateway", Has: Has, Hears: &offer.Hears{Ear: Ear}}
	for name, s := range map[string]check.Server{
		"openai":   {Provider: OpenAI, At: "/v1", Names: func(a check.Asked) []string { return a.Form["keywords[]"] }},
		"groq":     {Provider: Groq, At: "/v1", Names: inPrompt},
		"together": {Provider: Together, At: "/v1", Names: inPrompt},
		"gateway":  {Provider: gateway, Names: inPrompt},
	} {
		s.Path, s.Header, s.Sound, s.Says, s.Least = "/v1/audio/transcriptions", "Authorization: Bearer ", wav, says, []string{"model", "response_format"}
		t.Run(name, func(t *testing.T) { t.Parallel(); check.Ear(t, s) })
		t.Run(name+"/plain", func(t *testing.T) { t.Parallel(); check.Plain(t, s) })
		if s.Lists, s.Listed, s.Has = "/v1/models", listed, has; s.Provider.Has != nil && name != "together" { // which tells of others
			t.Run(name+"/has", func(t *testing.T) { t.Parallel(); check.Has(t, s) })
		}
	}
}

// Each has its own names for what goes beside the sound, and is told no other.
func TestWhatGoesBesideTheSound(t *testing.T) {
	t.Parallel()
	how := speech.How{Languages: []string{"en-IN", "ta-IN"}, Names: []string{"Priya", "<b>"}}
	for p, want := range map[*offer.Provider]map[string][]string{
		&OpenAI: {"model": {"m"}, "response_format": {"json"}, "languages[]": {"en", "ta"}, "keywords[]": {"Priya"}},
		&Groq:   {"model": {"m"}, "response_format": {"json"}, "language": {"en"}, "temperature": {"0"}, "prompt": {"Priya, <b>."}},
	} {
		var got map[string][]string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseMultipartForm(1 << 20)
			got = r.MultipartForm.Value
			_, _ = io.WriteString(w, says("Hello."))
		}))
		if _, _, err := p.Hears.Ear(offer.Access{Model: "m", Address: srv.URL}).Words(t.Context(), nil, how); err != nil {
			t.Error(err)
		}
		srv.Close()
		if len(got) != len(want) {
			t.Errorf("%s is told %v, want %v", p.Name, got, want)
		}
		for name, is := range want {
			if !slices.Equal(got[name], is) {
				t.Errorf("%s: %s is %q, want %q", p.Name, name, got[name], is)
			}
		}
	}
}

func text(field string) func(check.Asked) string {
	return func(a check.Asked) string {
		var is map[string]any
		_ = json.Unmarshal(a.File, &is)
		said, _ := is[field].(string)
		return said
	}
}

// speaks answers with a file, a part after the other.
func speaks(w http.ResponseWriter, parts [][]byte, put func([]byte)) {
	head := speech.WAV(nil)
	binary.LittleEndian.PutUint32(head[24:], speech.Says)
	w.Header().Set("Content-Type", "audio/wav")
	_, _ = w.Write(head)
	for _, p := range parts {
		put(p)
	}
}

func TestThoseWhoSpeak(t *testing.T) {
	t.Parallel()
	gateway := offer.Provider{ID: "gateway", Name: "Your gateway", Says: &offer.Says{Voice: Voice}}
	for name, s := range map[string]check.Server{"groq": {Provider: Groq, At: "/v1"}, "together": {Provider: Together, At: "/v1"}, "gateway": {Provider: gateway}} {
		s.Path, s.Header, s.Speaks, s.Text, s.Named, s.Loose = "/v1/audio/speech", "Authorization: Bearer ", speaks, text("input"), text("voice"), true
		t.Run(name, func(t *testing.T) { t.Parallel(); check.Voice(t, s) })
	}
}

// Together tells of its voices alone.
func TestWhoSpeaksAtTogether(t *testing.T) {
	t.Parallel()
	check.Has(t, check.Server{
		Provider: Together, At: "/v1", Lists: "/v1/voices", Header: "Authorization: Bearer ",
		Listed: `{"data":[{"model":"hexgrad/Kokoro-2","voices":[{"id":"af_new","name":"New"},{"name":"old"},{}]},{"model":"someone/speaks","voices":[]}]}`,
		Has: []offer.Model{
			{Name: "hexgrad/Kokoro-2", For: "says"},
			{Name: "af_new", Called: "New", For: "voice", Of: "hexgrad/Kokoro-2"},
			{Name: "old", Called: "old", For: "voice", Of: "hexgrad/Kokoro-2"},
			{Name: "someone/speaks", For: "says"},
		},
	})
}

// Each language has a voice of its own where there is one, and a gateway the one they name.
func TestWhoSpeaks(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		by                    func(offer.Access) speech.Voice
		model, language, want string
	}{
		{Groq.Says.Voice, "m", "en-IN", "m hannah"},
		{Together.Says.Voice, "m", "en-US", "m af_heart"},
		{Together.Says.Voice, "m", "en-GB", "m bf_emma"},
		{Together.Says.Voice, "m", "hi-IN", "m hf_alpha"},
		{Voice, "tts-1", "ta-IN", "tts-1 alloy"},
	} {
		var is map[string]string
		srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { _ = json.NewDecoder(r.Body).Decode(&is) }))
		for _, err := range c.by(offer.Access{Model: c.model, Address: srv.URL}).Say(t.Context(), "Hello.", c.language) {
			if err == nil {
				t.Error("nothing is a sound")
			}
		}
		srv.Close()
		if got := is["model"] + " " + is["voice"]; got != c.want || is["response_format"] != "wav" {
			t.Errorf("%s in %s is said by %q as %q, want %q", c.model, c.language, got, is["response_format"], c.want)
		}
	}
	for _, l := range speech.Languages { // each it says it has
		if Together.Says.In(Together.Says.Models[0], l.Code) && kokoro(l.Code) == "" {
			t.Errorf("nobody speaks %s", l.Name)
		}
	}
}
