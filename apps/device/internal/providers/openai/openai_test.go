package openai

import (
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
		if s.Lists, s.Listed, s.Has = "/v1/models", listed, has; s.Provider.Has != nil {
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
