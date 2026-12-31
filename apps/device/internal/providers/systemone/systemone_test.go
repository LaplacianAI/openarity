package systemone

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/check"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

func TestThoseWhoTakeIt(t *testing.T) {
	t.Parallel()
	gateway := offer.Provider{ID: "gateway", Name: "Your gateway", Decides: &offer.Decides{Model: Model}}
	for name, p := range map[string]offer.Provider{"typesafe": TypeSafe, "ollama": Ollama, "gateway": gateway} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			check.Model(t, check.Server{
				Provider: p, Path: "/v1/systemone", Header: "Authorization: Bearer ",
				Decides: func(yes float64) string { return fmt.Sprintf(`{"answers":{"q":{"type":"noul","noul":%v}}}`, yes) },
			})
		})
	}
}

func TestWhichOllamaHas(t *testing.T) {
	t.Parallel()
	check.Has(t, check.Server{
		Provider: Ollama, Lists: "/api/tags", Header: "Authorization: Bearer ",
		Listed: `{"models":[{"name":"clef-2","model":"clef-2","size":1},{"name":"gemma5:27b"}]}`, Has: []offer.Model{{Name: "clef-2"}, {Name: "gemma5:27b"}},
	})
}

// What is no answer is an error, and never a guess.
func TestWhatIsAnAnswer(t *testing.T) {
	t.Parallel()
	choice := understand.Question{Text: "Which?", Answers: understand.Facts{{Name: "b", Is: "two"}, {Name: "a", Is: "one"}}}
	truth := understand.Question{Text: "Is it?", YesOrNo: true, Answers: understand.Facts{{Name: understand.Yes, Is: "yes"}, {Name: understand.No, Is: "no"}}}
	for name, c := range map[string]struct {
		q    understand.Question
		says string
		want string
		body string
	}{
		"a choice":          {choice, `{"answers":{"q":{"choice":"a","probabilities":{"a":0.7,"b":0.3}}}}`, "map[a:0.7 b:0.3]", `{"model":"small","state":{"heard":"x"},"questions":{"q":{"type":"choice","instructions":"Which?","criteria":{"b":"two","a":"one"}}}}`},
		"it gives both":     {truth, `{"answers":{"q":{"probabilities":{"true":0.25,"false":0.75}}}}`, "map[false:0.75 true:0.25]", ""},
		"none":              {choice, `{"answers":{}}`, "", ""},
		"none to that":      {choice, `{"answers":{"other":{"probabilities":{"a":0.7,"b":0.3}}}}`, "", ""},
		"one is missing":    {choice, `{"answers":{"q":{"probabilities":{"a":1}}}}`, "", ""},
		"by other names":    {truth, `{"answers":{"q":{"probabilities":{"True":0.99,"False":0.01}}}}`, "", ""},
		"a choice as one":   {choice, `{"answers":{"q":{"noul":1}}}`, "", ""},
		"more than certain": {choice, `{"answers":{"q":{"probabilities":{"a":1.5,"b":0.5}}}}`, "", ""},
		"less than never":   {choice, `{"answers":{"q":{"probabilities":{"a":-0.5,"b":0.5}}}}`, "", ""},
	} {
		var asked string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			asked = r.Header.Get("Authorization") + string(b)
			_, _ = io.WriteString(w, c.says)
		}))
		got, err := Model(offer.Access{Address: srv.URL, Model: "small"}).Ask(t.Context(), understand.Facts{{Name: "heard", Is: "x"}}, c.q)
		if said := fmt.Sprint(got); (err != nil) != (c.want == "") || err == nil && said != c.want {
			t.Errorf("%s: %s, %v; want %s", name, said, err, c.want)
		}
		if c.body != "" && asked != c.body { // a gateway may want no key
			t.Errorf("%s: asked with %s", name, asked)
		}
		srv.Close()
	}
}

// A picture goes along beside the question. With none nothing is said of any.
func TestAPictureGoesAlong(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		pictures [][]byte
		want     string
	}{
		"one":  {[][]byte{[]byte("abc")}, `"images":["data:image/jpeg;base64,YWJj"]}`},
		"none": {nil, ""},
	} {
		req, err := Request(t.Context(), "https://x.test", "m", understand.Facts{{Name: "app", Is: "Figma"}}, understand.Question{Text: "?", YesOrNo: true, Pictures: c.pictures})
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(req.Body)
		if !strings.HasSuffix(string(body), c.want) || strings.Contains(string(body), "images") != (c.want != "") {
			t.Errorf("%s: %s", name, body)
		}
	}
}
