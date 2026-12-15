package appsproxy

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	appsOrigin = "https://apps.openarity.example.com"
	dashboard  = "https://openarity.example.com"
)

// served is the API's mux as the server builds it: a route of the API's,
// with the apps host's router beside it.
func served(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	// As internal/server builds it: the probes, and the API behind a
	// catch-all.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "the API") })
	New(slog.New(slog.NewTextHandler(io.Discard, nil)), appsOrigin, dashboard).Register(mux, nil)
	return mux
}

func get(t *testing.T, h http.Handler, host, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// The apps host serves the proxy page, framed by the dashboard alone, held
// to the page's CSP, and naming the dashboard as the one it talks to.
func TestTheAppsHostServesTheProxy(t *testing.T) {
	t.Parallel()
	for _, host := range []string{"apps.openarity.example.com", "apps.openarity.example.com:443"} {
		rec := get(t, served(t), host, "/proxy?connect=https://api.example.com")
		if rec.Code != http.StatusOK {
			t.Fatalf("Host %s: status %d, want 200", host, rec.Code)
		}
		h := rec.Header()
		csp := h.Get("Content-Security-Policy")
		for _, want := range []string{"frame-ancestors " + dashboard, "connect-src https://api.example.com", "default-src 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("Host %s: CSP %q has no %q", host, csp, want)
			}
		}
		if h.Get("Content-Type") != "text/html; charset=utf-8" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("Host %s: headers %v", host, h)
		}
		if body := rec.Body.String(); !strings.Contains(body, `const dashboard = "https://openarity.example.com";`) {
			t.Errorf("Host %s: the page does not name the dashboard as a script string:\n%s", host, body)
		}
	}
}

// An apps origin written in capitals is served as a browser names it.
func TestAnAppsOriginInCapitalsIsServed(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	New(slog.New(slog.NewTextHandler(io.Discard, nil)), "https://APPS.openarity.example.com", dashboard).Register(mux, nil)
	if rec := get(t, mux, "apps.openarity.example.com", "/proxy"); rec.Code != http.StatusOK {
		t.Errorf("status %d, want 200", rec.Code)
	}
}

// The dashboard's origin reaches the page as a script string, whatever it
// holds.
func TestTheDashboardIsWrittenAsAScriptString(t *testing.T) {
	t.Parallel()
	r := New(slog.New(slog.NewTextHandler(io.Discard, nil)), appsOrigin, `https://openarity.example.com`)
	if strings.Contains(string(r.page), "{{") {
		t.Error("the template was not rendered")
	}
	if got := strings.Count(string(r.page), `"https://openarity.example.com"`); got != 1 {
		t.Errorf("the dashboard is named %d times as a string, want once", got)
	}
}

// Nothing but the proxy is served on the apps host, the API least of all;
// and the proxy is not served on any other host.
func TestTheAppsHostServesNothingElse(t *testing.T) {
	t.Parallel()
	h := served(t)
	for _, c := range []struct{ host, target, body string }{
		{"apps.openarity.example.com", "/teams/1", ""},
		{"apps.openarity.example.com", "/", ""},
		{"apps.openarity.example.com", "/proxy/x", ""},
		{"apps.openarity.example.com", "/healthz", ""},
	} {
		rec := get(t, h, c.host, c.target)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s%s: status %d, want 404", c.host, c.target, rec.Code)
		}
	}
	for _, target := range []string{"/teams/1", "/proxy"} {
		if rec := get(t, h, "openarity.example.com", target); rec.Body.String() != "the API" {
			t.Errorf("GET %s on the dashboard's host: %d %q, want the API's", target, rec.Code, rec.Body)
		}
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/proxy", nil)
	req.Host = "apps.openarity.example.com"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Error("a POST to the proxy was answered")
	}
}

// A page that declares nothing reaches nothing: the spec's default.
func TestAPageThatDeclaresNothingReachesNothing(t *testing.T) {
	t.Parallel()
	got := policy(declared{}, dashboard)
	want := "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data:; font-src 'self'; media-src 'self' data:; connect-src 'none'; frame-src 'none'; " +
		"base-uri 'self'; object-src 'none'; form-action 'none'; frame-ancestors " + dashboard
	if got != want {
		t.Errorf("policy\n got %s\nwant %s", got, want)
	}
}

// Each kind of domain declared lands in its directives.
func TestADeclaredDomainLandsInItsDirectives(t *testing.T) {
	t.Parallel()
	got := policy(declaredOf(map[string][]string{
		"connect":  {"https://api.example.com", "wss://live.example.com"},
		"resource": {"https://cdn.example.com"},
		"frame":    {"https://maps.example.com"},
		"base":     {"https://docs.example.com"},
	}), dashboard)
	for _, want := range []string{
		"connect-src https://api.example.com wss://live.example.com;",
		"script-src 'self' 'unsafe-inline' https://cdn.example.com;",
		"style-src 'self' 'unsafe-inline' https://cdn.example.com;",
		"img-src 'self' data: https://cdn.example.com;",
		"font-src 'self' https://cdn.example.com;",
		"media-src 'self' data: https://cdn.example.com;",
		"frame-src https://maps.example.com;",
		"base-uri https://docs.example.com;",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("policy %q has no %q", got, want)
		}
	}
}

// A domain that is not an https origin is left out, so a page that asks
// wrongly reaches less, never more; none can end a directive or add one.
func TestADomainNotAnOriginIsLeftOut(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{
		"https://a.example.com; script-src *", "https://a.example.com script-src", "*", "https://*", "'unsafe-eval'",
		"https://evil.example.com; script-src https://x.example.com", "https://a b.example.com", "https://a.example.com,https://b.example.com",
		"http://a.example.com", "javascript:alert(1)", "data:", "https://a.example.com/path", "https://a.example.com?x",
		"https://u@a.example.com", "https://a.*.example.com", "https://a.example.com:999999", "", " https://a.example.com",
	} {
		if got := domains([]string{bad}, true); len(got) != 0 {
			t.Errorf("%q kept as %q", bad, got)
		}
	}
	if got := domains([]string{"wss://live.example.com"}, false); len(got) != 0 {
		t.Errorf("a socket kept outside connect: %q", got)
	}
	if got := domains([]string{"https://*.Example.com/", "https://a.example.com:8443"}, false); strings.Join(got, " ") != "https://*.example.com https://a.example.com:8443" {
		t.Errorf("kept %q", got)
	}
	many := make([]string, maxDomains+5)
	for i := range many {
		many[i] = "https://a.example.com"
	}
	if got := domains(many, false); len(got) != maxDomains {
		t.Errorf("kept %d domains, want %d", len(got), maxDomains)
	}
}
