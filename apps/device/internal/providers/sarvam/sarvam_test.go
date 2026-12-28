package sarvam

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/check"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

func TestSarvam(t *testing.T) {
	t.Parallel()
	s := check.Server{
		Provider: Provider, Path: "/speech-to-text", Header: "api-subscription-key: ",
		Sound: func(a check.Asked) []byte { return a.File[min(44, len(a.File)):] },
		Names: func(a check.Asked) (names []string) {
			_ = json.Unmarshal([]byte(a.Form.Get("keyterms")), &names)
			return names
		},
		Says: func(words string) string {
			b, _ := json.Marshal(map[string]any{"request_id": "x", "transcript": words, "language_code": nil})
			return string(b)
		},
		Least: []string{"language_code", "model"},
	}
	check.Ear(t, s)
	check.Plain(t, s)
}

// English words in another language stay in their own letters.
func TestThatTheyMix(t *testing.T) {
	t.Parallel()
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mode = r.FormValue("mode") + " " + r.FormValue("language_code")
		_, _ = io.WriteString(w, `{"transcript":"Slack open pannu"}`)
	}))
	defer srv.Close()
	for want, speaks := range map[string][]string{"transcribe ta-IN": {"ta-IN"}, "codemix ta-IN": {"en-IN", "ta-IN"}} {
		if _, _, err := Provider.Hears.Ear(offer.Access{Address: srv.URL}).Words(t.Context(), nil, speech.How{Languages: speaks}); err != nil || mode != want {
			t.Errorf("%q: it is told %q (%v), want %q", speaks, mode, err, want)
		}
	}
}

func TestWhichLanguageItIsTold(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		speaks []string
		code   string
		mixed  bool
	}{
		{[]string{"en-IN"}, "en-IN", false},
		{[]string{"en-US"}, "en-IN", false},
		{[]string{"ta-IN"}, "ta-IN", false},
		{[]string{"en-IN", "ta-IN"}, "ta-IN", true},
		{[]string{"ta-IN", "en-IN"}, "ta-IN", true},
		{[]string{"or-IN"}, "od-IN", false},
		{[]string{"fr-FR"}, "unknown", false},
		{[]string{"en-IN", "fr-FR"}, "en-IN", true},
		{nil, "unknown", false},
	} {
		if code, mixed := language(c.speaks); code != c.code || mixed != c.mixed {
			t.Errorf("%v: %s, %v, want %s, %v", c.speaks, code, mixed, c.code, c.mixed)
		}
	}
}
