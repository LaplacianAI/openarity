package cloudflare

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/check"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// A name may be of somebody else's model there too, and leads nowhere else.
func TestWhichModelIsAsked(t *testing.T) {
	t.Parallel()
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.EscapedPath()
		_, _ = io.WriteString(w, `{"result":{"answers":{"q":{"noul":0.5}}}}`)
	}))
	defer srv.Close()
	q := understand.Question{Text: "Is it?", YesOrNo: true, Answers: understand.Facts{{Name: understand.Yes, Is: "yes"}, {Name: understand.No, Is: "no"}}}
	for name, want := range map[string]string{
		"clef": "@cf/cloudflare/clef", "@cf/someone/their-model": "@cf/someone/their-model", "a b?c": "@cf/cloudflare/a%20b%3Fc",
		"../x": "", "@cf/../../../tokens": "", "@cf//x": "", "@cf/./x": "", "": "",
	} {
		asked = ""
		_, err := Provider.Decides.Model(offer.Access{Address: srv.URL, Account: "a/b", Model: name}).Ask(t.Context(), nil, q)
		if want != "" {
			want = "/client/v4/accounts/a%2Fb/ai/run/" + want
		}
		if asked != want || (err == nil) != (want != "") {
			t.Errorf("%q is asked at %q, want %q (%v)", name, asked, want, err)
		}
	}
}

func TestCloudflare(t *testing.T) {
	t.Parallel()
	s := check.Server{
		Provider: Provider, Path: "/client/v4/accounts/ab12/ai/run/@cf/cloudflare/a-model", Header: "Authorization: Bearer ", Account: "ab12",
		Decides: func(yes float64) string {
			return fmt.Sprintf(`{"success":true,"result":{"answers":{"q":{"type":"noul","noul":%v}}}}`, yes)
		},
		Lists:  "/client/v4/accounts/ab12/ai/models/search",
		Listed: `{"success":true,"result":[{"name":"@cf/cloudflare/clef-2","task":{"name":"Decision"}},{"name":"@cf/meta/llama-5","task":{"name":"Text Generation"}},{}]}`,
		Has:    []offer.Model{{Name: "clef-2"}, {Name: "@cf/meta/llama-5"}},
	}
	check.Model(t, s)
	check.Has(t, s)
}
