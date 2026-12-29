package elevenlabs

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/check"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

func says(words string, sure float64) string {
	b, _ := json.Marshal(words)
	return fmt.Sprintf(`{"language_code":"en","text":%s,"words":[{"text":"a","type":"word","logprob":-0.01},{"text":" ","type":"spacing","logprob":-9},{"text":"b","type":"word","logprob":%v}]}`, b, sure)
}

func TestElevenLabs(t *testing.T) {
	t.Parallel()
	s := check.Server{
		Provider: Provider, Path: "/v1/speech-to-text", Header: "xi-api-key: ",
		Sound: func(a check.Asked) []byte { return a.File },
		Names: func(a check.Asked) []string { return a.Form["keyterms"] },
		Says:  func(words string) string { return says(words, -.1) },
		Least: []string{"file_format", "model_id"},
		Lists: "/v1/models",
		Listed: `[{"model_id":"eleven_v5","can_do_text_to_speech":true,"languages":[{"language_id":"en","name":"English"}]},
			{"model_id":"eleven_turns","can_do_text_to_speech":false,"can_do_voice_conversion":true},{"model_id":"scribe_v4","can_do_text_to_speech":false}]`,
		Has: []offer.Model{{Name: "eleven_v5", For: "other"}, {Name: "eleven_turns", For: "other"}, {Name: "scribe_v4"}},
	}
	check.Ear(t, s)
	check.Plain(t, s)
	check.Has(t, s)
}

func TestItSaysWhereItDoubts(t *testing.T) {
	t.Parallel()
	for sure, want := range map[float64]bool{-1.2: true, -.4: false} {
		var form map[string][]string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseMultipartForm(1 << 20)
			form = r.MultipartForm.Value
			_, _ = io.WriteString(w, says("yes", sure))
		}))
		how := speech.How{Languages: []string{"en-IN", "ta-IN"}, Names: []string{"one two three four five six", "a{b", "Priya"}}
		if _, unsure, err := Provider.Hears.Ear(offer.Access{Address: srv.URL, Model: "scribe_v2"}).Words(t.Context(), nil, how); err != nil || unsure != want {
			t.Errorf("with a word at %v it doubts that: %v, %v", sure, unsure, err)
		}
		srv.Close()
		if len(form["language_code"]) != 0 || len(form["keyterms"]) != 1 || form["file_format"][0] != "pcm_s16le_16" || form["model_id"][0] != "scribe_v2" {
			t.Errorf("it is told %v", form)
		}
	}
}
