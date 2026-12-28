package elevenlabs

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
		Before: func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/v2/voices" {
				_, _ = io.WriteString(w, `{"voices":[{"voice_id":"x7","name":"Sam’s own"},{"name":"nobody"}]}`)
			}
			return r.URL.Path == "/v2/voices"
		},
		Has: []offer.Model{{Name: "eleven_v5", For: "says"}, {Name: "eleven_turns", For: "other"}, {Name: "scribe_v4"}, {Name: "x7", Called: "Sam’s own", For: "voice"}},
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

func TestElevenLabsSpeaks(t *testing.T) {
	t.Parallel()
	check.Voice(t, check.Server{
		Provider: Provider, Path: "/v1/text-to-speech/somebody/stream", Header: "xi-api-key: ",
		Before: func(w http.ResponseWriter, r *http.Request) bool { // which voices they have there
			if r.URL.Path != "/v2/voices" {
				return false
			}
			if r.Header.Get("xi-api-key") == "" {
				t.Error("it asks with no key")
			}
			_, _ = io.WriteString(w, `{"voices":[{"voice_id":"somebody","name":"Rachel"}],"has_more":true}`)
			return true
		},
		Named: func(a check.Asked) string {
			return strings.TrimSuffix(strings.TrimPrefix(a.Path, "/v1/text-to-speech/"), "/stream")
		},
		Text: func(a check.Asked) string {
			var is map[string]string
			_ = json.Unmarshal(a.File, &is)
			if is["model_id"] != "a-model" || a.Query.Get("output_format") != "pcm_24000" {
				t.Errorf("it is asked %v, %v", is, a.Query)
			}
			return is["text"]
		},
		Speaks: func(w http.ResponseWriter, parts [][]byte, put func([]byte)) {
			w.Header().Set("Content-Type", "audio/pcm")
			for _, p := range parts {
				put(p)
			}
		},
	})
}

// They are asked once whom they have there. With nobody there nothing is said.
func TestWhoSpeaksThere(t *testing.T) {
	t.Parallel()
	asked, voices := 0, `{"voices":[]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/voices" {
			asked++
			_, _ = io.WriteString(w, voices)
			return
		}
		_, _ = w.Write(make([]byte, 100))
	}))
	defer srv.Close()
	v := Provider.Says.Voice(offer.Access{Address: srv.URL, Key: "k"})
	say := func() (n int, err error) {
		for piece, err := range v.Say(t.Context(), "Hello.", "en-US") {
			if err != nil {
				return n, err
			}
			n += len(piece)
		}
		return n, nil
	}
	if n, err := say(); err == nil || n != 0 {
		t.Errorf("nobody said %d bytes", n)
	}
	voices = `{"voices":[{"voice_id":"a"}]}`
	for range 3 {
		if n, err := say(); err != nil || n != 100 {
			t.Errorf("%d bytes, %v", n, err)
		}
	}
	if asked != 2 {
		t.Errorf("they were asked %d times whom they have", asked)
	}
	if m := Provider.Says.Models; !Provider.Says.In(m[0], "ta-IN") || Provider.Says.In(m[0], "te-IN") || !Provider.Says.In(m[1], "te-IN") {
		t.Error("the usual model speaks Tamil and no Telugu, and the other one both")
	}
}
