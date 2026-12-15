package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api/appsproxy"
)

// hosted is a request to path on host, with no token.
func hosted(t *testing.T, h http.Handler, host, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// Through the API's own handler, the apps host serves its page without a
// token, and nothing of the API, however its name is spelled; the API's
// host is unchanged.
func TestTheAppsHostIsServedApartFromTheAPI(t *testing.T) {
	t.Parallel()

	var ran bool
	srv := New(testConfig(), discardLogger(), deps(healthyDB()),
		appsproxy.New("https://apps.example.com", "https://openarity.example.com"),
		stubRouter{pattern: "GET /things", ran: &ran})
	h := srv.apiHandler()

	for _, host := range []string{"apps.example.com", "APPS.example.com", "apps.example.com.", "Apps.Example.Com.:443"} {
		if rec := hosted(t, h, host, "/proxy"); rec.Code != http.StatusOK {
			t.Errorf("GET %s/proxy with no token: status %d, want 200", host, rec.Code)
		}
		for _, path := range []string{"/things", "/healthz", "/readyz", "/ui/"} {
			if rec := hosted(t, h, host, path); rec.Code != http.StatusNotFound {
				t.Errorf("GET %s%s: status %d, want 404", host, path, rec.Code)
			}
		}
	}
	if ran {
		t.Error("an API route ran for the apps host")
	}
	if rec := hosted(t, h, "openarity.example.com", "/things"); rec.Code != http.StatusUnauthorized {
		t.Errorf("the API's host: status %d, want 401 without a token", rec.Code)
	}
	if rec := hosted(t, h, "openarity.example.com", "/proxy"); rec.Code != http.StatusUnauthorized {
		t.Errorf("/proxy on the API's host: status %d, want the API's 401", rec.Code)
	}
}

// A host is seen as a browser names it, and a request is left as it came
// when it already is.
func TestAHostIsSeenAsABrowserNamesIt(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"Apps.Example.com.":     "apps.example.com",
		"APPS.example.com:8443": "apps.example.com:8443",
		"apps.example.com.:80":  "apps.example.com:80",
		"[::1]:21120":           "[::1]:21120",
		"apps.example.com":      "apps.example.com",
	} {
		var got string
		canonicalHost(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Host })).
			ServeHTTP(httptest.NewRecorder(), func() *http.Request {
				r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
				r.Host = in
				return r
			}())
		if got != want {
			t.Errorf("Host %q seen as %q, want %q", in, got, want)
		}
	}
}
