package appsproxy

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	mustNew(t, appsOrigin, dashboard).Register(mux, nil)
	return mux
}

// mustNew is New, failing the test on an error.
func mustNew(t *testing.T, appsOrigin, dashboard string) *Router {
	t.Helper()
	r, err := New(appsOrigin, dashboard)
	if err != nil {
		t.Fatal(err)
	}
	return r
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
		if !strings.HasSuffix(csp, "; frame-ancestors "+dashboard) || !strings.Contains(csp, "; connect-src https://api.example.com;") {
			t.Errorf("Host %s: CSP %q", host, csp)
		}
		if h.Get("Content-Type") != "text/html; charset=utf-8" || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(h.Get("Permissions-Policy"), "camera=()") {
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
	mustNew(t, "https://APPS.openarity.example.com", dashboard).Register(mux, nil)
	if rec := get(t, mux, "apps.openarity.example.com", "/proxy"); rec.Code != http.StatusOK {
		t.Errorf("status %d, want 200", rec.Code)
	}
}

// The dashboard's origin reaches the page as a script string, written as a
// browser names it, and nothing in it can close the script.
func TestTheDashboardIsWrittenAsAScriptString(t *testing.T) {
	t.Parallel()
	r := mustNew(t, appsOrigin, "https://Openarity.Example.com:443/")
	if got := strings.Count(string(r.page), `const dashboard = "https://openarity.example.com";`); got != 1 {
		t.Errorf("the dashboard is named %d times as a canonical string, want once", got)
	}
	rendered, err := render(`https://a"</script><script>alert(1)//`)
	if err != nil {
		t.Fatal(err)
	}
	hostile := string(rendered)
	if strings.Contains(hostile, `</script><script>alert(1)`) || strings.Contains(hostile, `"https://a"`) {
		t.Errorf("a hostile origin escaped its string:\n%s", hostile)
	}
}

// The page takes the app's page only from the dashboard's own window and
// origin, frames it with scripts and its origin alone, and talks to the
// dashboard by its exact origin, never to any.
func TestTheProxyPageHoldsItsChecks(t *testing.T) {
	t.Parallel()
	page := string(mustNew(t, appsOrigin, dashboard).page)
	for _, want := range []string{
		`if (window.parent === window) return;`,
		`if (e.source === window.parent && e.origin === dashboard) {`,
		`if (app === null && m.method === "ui/notifications/sandbox-resource-ready"`,
		`app.setAttribute("sandbox", "allow-scripts allow-same-origin");`,
		`app.setAttribute("allow", "");`,
		`e.source === app.contentWindow`,
		`window.parent.postMessage(m, dashboard)`,
		`app.contentWindow.addEventListener("keydown", escape, true);`,
		`if (e.key !== "Escape" || !e.isTrusted || e.repeat || e.isComposing || e.keyCode === 229 || spent(e)) return;`,
		`t.localName === "input" && t.type === "search" && t.value !== ""`,
		`"closedBy" in HTMLDialogElement.prototype`,
		`'dialog:modal:not([closedby="none" i]), dialog[open][closedby="any" i], dialog[open][closedby="closerequest" i]'`,
		`: "dialog:modal";`,
		`all(root, ":popover-open").some((p) => p.popover !== "manual")`,
		`if (!e.defaultPrevented) window.parent.postMessage(`,
		`method: "ui/notifications/sandbox-escape", params: {} }, dashboard);`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the proxy page has no %q", want)
		}
	}
	for _, never := range []string{"allow-forms", `postMessage(m, "*")`, "allow-top-navigation", "allow-popups"} {
		if strings.Contains(page, never) {
			t.Errorf("the proxy page has %q", never)
		}
	}
}

// The routes the router names are the ones it serves.
func TestTheRouterNamesWhatItServes(t *testing.T) {
	t.Parallel()
	r := mustNew(t, appsOrigin, dashboard)
	if !r.Public() {
		t.Error("the apps host asks for a token its browser never has")
	}
	want := []string{"GET apps.openarity.example.com/proxy", "apps.openarity.example.com/"}
	if got := r.Patterns(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("Patterns() = %q, want %q", got, want)
	}
}

// A query longer than every domain at its limit is refused unread.
func TestAnOverlongQueryIsRefused(t *testing.T) {
	t.Parallel()
	q := "/proxy?connect=" + strings.Repeat("a", maxQueryBytes)
	if rec := get(t, served(t), "apps.openarity.example.com", q); rec.Code != http.StatusRequestURITooLong {
		t.Errorf("status %d, want 414", rec.Code)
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
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions} {
		req := httptest.NewRequestWithContext(t.Context(), method, "/proxy", nil)
		req.Host = "apps.openarity.example.com"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s /proxy: status %d, want 404", method, rec.Code)
		}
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
		"https://*.com", "wss://*.io", "https://*.com:443", "ftp://a.example.com",
		"https://192.168.1.1", "https://10.0.0.1:8443", "https://localhost", "https://intranet", "https://*.1.2.3",
		"https://-a.example.com", "https://a.example.-com",
	} {
		if got := domains([]string{bad}, sockets); len(got) != 0 {
			t.Errorf("%q kept as %q", bad, got)
		}
	}
	if got := domains([]string{"wss://live.example.com"}, pages); len(got) != 0 {
		t.Errorf("a socket kept outside connect: %q", got)
	}
	if got := domains([]string{"https://*.Example.com/", "https://a.example.com:8443"}, pages); strings.Join(got, " ") != "https://*.example.com https://a.example.com:8443" {
		t.Errorf("kept %q", got)
	}
	many := make([]string, maxDomains+5)
	for i := range many {
		many[i] = "https://a.example.com"
	}
	if got := domains(many, pages); len(got) != maxDomains {
		t.Errorf("kept %d domains, want %d", len(got), maxDomains)
	}
}

// HEAD is answered as GET is, headers and all.
func TestAHeadOfTheProxyIsAnswered(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodHead, "/proxy", nil)
	req.Host = "apps.openarity.example.com"
	rec := httptest.NewRecorder()
	served(t).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasSuffix(rec.Header().Get("Content-Security-Policy"), "frame-ancestors "+dashboard) {
		t.Errorf("HEAD /proxy: status %d, CSP %q", rec.Code, rec.Header().Get("Content-Security-Policy"))
	}
}

// Every kind's domains at their limits, the longest a domain can be (a
// wildcard and a port in it), encoded as url.Values encodes them (a
// browser's URLSearchParams escapes less), fit under the cap, and each
// kind keeps all of its own and none of another's.
func TestEveryDomainAtItsLimitFitsTheQuery(t *testing.T) {
	t.Parallel()
	// A name of 63-byte labels, its first naming the kind and the domain's
	// number, padded to maxDomainBytes.
	domain := func(kind string, i int) string {
		head, tail := fmt.Sprintf("https://*.%s%02d", kind, i), ".com:65535"
		var b strings.Builder
		b.WriteString(head)
		for n := len(head) - len("https://*."); b.Len()+len(tail) < maxDomainBytes; n++ {
			if n == 63 {
				b.WriteByte('.')
				n = -1
				continue
			}
			b.WriteByte('a')
		}
		return b.String() + tail
	}
	kinds := map[string][]string{
		"connect":  {"connect-src"},
		"resource": {"script-src", "style-src", "img-src", "font-src", "media-src"},
		"frame":    {"frame-src"},
		"base":     {"base-uri"},
	}
	q := url.Values{}
	for kind := range kinds {
		if d := domain(kind, 0); len(d) != maxDomainBytes || !domainPattern.MatchString(d) {
			t.Fatalf("%q is %d bytes or not a domain, want a domain of %d", d, len(d), maxDomainBytes)
		}
		for i := range maxDomains {
			q.Add(kind, domain(kind, i))
		}
	}
	encoded := q.Encode()
	rec := get(t, served(t), "apps.openarity.example.com", "/proxy?"+encoded)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d for a %d-byte query, want 200", rec.Code, len(encoded))
	}
	directives := map[string]string{}
	for _, d := range strings.Split(rec.Header().Get("Content-Security-Policy"), "; ") {
		name, sources, _ := strings.Cut(d, " ")
		directives[name] = sources
	}
	for kind, names := range kinds {
		for _, name := range names {
			for other := range kinds {
				want := 0
				if other == kind {
					want = maxDomains
				}
				if n := strings.Count(directives[name], "https://*."+other); n != want {
					t.Errorf("%s holds %d of %s's domains, want %d", name, n, other, want)
				}
			}
		}
	}
}

// The pattern's groups are found by name: a group renamed and not here
// would read the whole match, or panic.
func TestTheDomainPatternNamesItsGroups(t *testing.T) {
	t.Parallel()
	m := domainPattern.FindStringSubmatch("wss://*.api.example.com:8443")
	if m == nil {
		t.Fatal("the pattern does not match wss://*.api.example.com:8443")
	}
	if schemeGroup <= 0 || hostGroup <= 0 || m[schemeGroup] != "wss" || m[hostGroup] != "api.example.com" {
		t.Errorf("groups %d and %d read %q", schemeGroup, hostGroup, m)
	}
}

// An origin that is not one is an error, never a router serving a guess.
func TestAnOriginThatIsNotOneIsAnError(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ apps, dashboard string }{
		{"https://%zz", dashboard},
		{"apps.openarity.example.com", dashboard},
		{appsOrigin, ""},
		{appsOrigin, "https://%zz"},
	} {
		if r, err := New(c.apps, c.dashboard); err == nil {
			t.Errorf("New(%q, %q) = %v, want an error", c.apps, c.dashboard, r)
		}
	}
}
