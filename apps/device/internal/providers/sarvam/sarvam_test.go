package sarvam

import (
	"encoding/binary"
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

func TestSarvamSpeaks(t *testing.T) {
	t.Parallel()
	check.Voice(t, check.Server{
		Provider: Provider, Path: "/text-to-speech", Header: "api-subscription-key: ", Whole: true,
		Text: func(a check.Asked) string {
			var is struct {
				Text     string
				Language string `json:"language_code"`
				Speaker  string
				Rate     int    `json:"speech_sample_rate"`
				Codec    string `json:"output_audio_codec"`
			}
			_ = json.Unmarshal(a.File, &is)
			if is.Language != "en-IN" || is.Rate != speech.Says || is.Codec != "wav" {
				t.Errorf("it is asked %+v", is)
			}
			return is.Text
		},
		Named: func(a check.Asked) string {
			var is struct{ Speaker string }
			_ = json.Unmarshal(a.File, &is)
			return is.Speaker
		},
		Loose: true,
		Speaks: func(_ http.ResponseWriter, parts [][]byte, put func([]byte)) {
			var files [][]byte
			for _, p := range parts { // each is a file of its own
				b := speech.WAV(p)
				binary.LittleEndian.PutUint32(b[24:], speech.Says)
				files = append(files, b)
			}
			b, _ := json.Marshal(map[string]any{"request_id": "x", "audios": files})
			put(b)
		},
	})
	for _, l := range speech.Languages { // each it says it has
		code, _ := language([]string{l.Code})
		if Provider.Says.In(Provider.Says.Models[0], l.Code) && names[speech.Base([]string{code})] == "" {
			t.Errorf("nobody speaks %s", l.Name)
		}
	}
}
