package deepgram

import (
	"encoding/binary"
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
	return fmt.Sprintf(`{"metadata":{},"results":{"channels":[{"alternatives":[{"transcript":%s,"confidence":0.9,"words":[{"word":"a","confidence":0.99},{"word":"b","confidence":%v}]}]}]}}`, b, sure)
}

func TestDeepgram(t *testing.T) {
	t.Parallel()
	s := check.Server{
		Provider: Provider, Path: "/v1/listen", Header: "Authorization: Token ",
		Sound: func(a check.Asked) []byte { return a.File[min(44, len(a.File)):] },
		Names: func(a check.Asked) []string { return a.Query["keyterm"] },
		Says:  func(words string) string { return says(words, .9) },
		Least: []string{"language", "model"},
		Lists: "/v1/models",
		Listed: `{"stt":[{"name":"general","canonical_name":"nova-4-general","architecture":"nova-4","languages":["en","ta"],"batch":true,"streaming":true},
			{"name":"flux","canonical_name":"flux-general-en","batch":false,"streaming":true}],"tts":[{"name":"zeus","canonical_name":"aura-2-zeus-en","languages":["en"]}]}`,
		Has: []offer.Model{{Name: "nova-4-general", For: "hears"}, {Name: "aura-2-zeus-en", For: "says"}},
	}
	check.Ear(t, s)
	check.Plain(t, s)
	check.Has(t, s)
}

func TestItSaysWhereItDoubts(t *testing.T) {
	t.Parallel()
	for sure, want := range map[float64]bool{.3: true, .7: false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, says("yes", sure)) }))
		if _, unsure, err := Provider.Hears.Ear(offer.Access{Address: srv.URL}).Words(t.Context(), nil, speech.How{}); err != nil || unsure != want {
			t.Errorf("with a word at %v it doubts that: %v, %v", sure, unsure, err)
		}
		srv.Close()
	}
}

func TestWhichLanguageItIsTold(t *testing.T) {
	t.Parallel()
	for want, speaks := range map[string][]string{"en-IN": {"en-IN"}, "ta": {"ta-IN"}, "multi": {"en-IN", "ta-IN"}, "en": nil} {
		if got := language(speaks); got != want {
			t.Errorf("%v: %s, want %s", speaks, got, want)
		}
	}
}

func TestDeepgramSpeaks(t *testing.T) {
	t.Parallel()
	check.Voice(t, check.Server{
		Provider: Provider, Path: "/v1/speak", Header: "Authorization: Token ",
		Text: func(a check.Asked) string {
			if want := "container=wav&encoding=linear16&model=a-model&sample_rate=24000"; a.Query.Encode() != want {
				t.Errorf("it is asked for %s, want %s", a.Query.Encode(), want)
			}
			var is map[string]string
			_ = json.Unmarshal(a.File, &is)
			return is["text"]
		},
		Named: func(check.Asked) string { return "" },
		Speaks: func(w http.ResponseWriter, parts [][]byte, put func([]byte)) {
			head := speech.WAV(nil)
			binary.LittleEndian.PutUint32(head[24:], speech.Says)
			_, _ = w.Write(head)
			for _, p := range parts {
				put(p)
			}
		},
	})
}

// The usual one is another voice in each language. Any other is one voice, for the language
// that ends its name.
func TestWhoSpeaks(t *testing.T) {
	t.Parallel()
	var model string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { model = r.URL.Query().Get("model") }))
	defer srv.Close()
	for _, l := range speech.Languages {
		if !Provider.Says.In(usual, l.Code) {
			continue
		}
		for range Provider.Says.Voice(offer.Access{Model: usual, Address: srv.URL}).Say(t.Context(), "Hello.", l.Code) { //nolint:errcheck,revive // it is asked by then
		}
		if base := speech.Base([]string{l.Code}); model != "aura-2-"+names[base]+"-"+base || names[base] == "" {
			t.Errorf("%s is spoken by %q", l.Name, model)
		}
	}
	for language, want := range map[string]bool{"en-IN": true, "de-DE": false} {
		if got := Provider.Says.In("aura-3-zeus-en", language); got != want {
			t.Errorf("Zeus speaks %s: %v", language, got)
		}
	}
	if !Provider.Says.In(usual, "de-DE") || Provider.Says.In(usual, "ta-IN") {
		t.Error("the usual ones speak German, and no Tamil")
	}
}
