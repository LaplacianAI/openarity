// Package appsproxy serves the apps host: the MCP Apps spec's sandbox
// proxy, the one page the dashboard frames an app's page through. The host
// is APPS_ORIGIN, a name of its own, so an app's page never runs on the
// dashboard's origin, where the person's token is.
//
// The brain answers that host with the proxy page alone, and every other
// path there 404s: the host's routes win over the API's for any request
// that names it (internal/server canonicalises the Host first), so the API
// is never served under it.
//
// # Trust model
//
// The spec has the app's frame keep allow-same-origin, so the proxy and
// every app it shows share one origin, APPS_ORIGIN. An app can script the
// proxy page that holds it, any other app's frame open on the same page,
// and storage on that origin. What follows from that:
//
//   - Nothing secret ever lives on APPS_ORIGIN: no token, no cookie, no
//     per-person data. The brain serves it one static page and nothing
//     else, and it is told nothing about who is looking.
//   - The dashboard treats everything that comes from an apps frame as the
//     app's, the proxy's own sandbox-* notifications included. The proxy's
//     filter on those is hygiene, not a boundary: an app can send them.
//   - Apps are not isolated from one another. Isolating them needs a host
//     per app (a label under a wildcard name), which is not done.
package appsproxy

import (
	"bytes"
	_ "embed"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/config"
)

//go:embed proxy.html
var proxyHTML string

var proxyPage = template.Must(template.New("proxy").Parse(proxyHTML))

// maxQueryBytes is the longest query the proxy reads: room for every kind's
// domains at their limits, and no more.
const maxQueryBytes = 4 * maxDomains * (maxDomainBytes + 16)

// A Router serves the apps host: its one page, and a 404 for the rest.
type Router struct {
	// host is the apps host as a browser names it, lowercase.
	host string
	// page is the proxy page, the dashboard's origin written into it.
	page []byte
	// dashboard is the one origin that may frame the page.
	dashboard string
}

// New is the apps host's router, for apps at appsOrigin framed by the
// dashboard at dashboard: origins the configuration has checked, so one
// that does not parse is a bug in that check.
func New(appsOrigin, dashboard string) *Router {
	apps, err := url.Parse(appsOrigin)
	if err != nil {
		panic("appsproxy: APPS_ORIGIN was checked and does not parse: " + err.Error())
	}
	r := &Router{host: strings.ToLower(apps.Hostname()), dashboard: config.CanonicalOrigin(dashboard)}
	r.page = render(r.dashboard)
	return r
}

// render is the proxy page, talking to dashboard alone.
func render(dashboard string) []byte {
	var page bytes.Buffer
	if err := proxyPage.Execute(&page, struct{ Dashboard string }{dashboard}); err != nil {
		panic("appsproxy: the proxy page does not render: " + err.Error())
	}
	return page.Bytes()
}

// Public: the frame is loaded by a browser holding no token for this host,
// and the page reads nothing.
func (r *Router) Public() bool { return true }

// Patterns is every route the apps host serves, as the mux is given them.
func (r *Router) Patterns() []string {
	return []string{"GET " + r.host + "/proxy", r.host + "/"}
}

// Register mounts the proxy page and the 404 for the rest of the host.
func (r *Router) Register(mux *http.ServeMux, _ api.RouteGuard) {
	p := r.Patterns()
	mux.HandleFunc(p[0], r.proxy)
	mux.HandleFunc(p[1], http.NotFound)
}

// proxy is the proxy page, held to the CSP the app's page declared: the
// page is written into a frame inside it, which keeps its policy.
func (r *Router) proxy(w http.ResponseWriter, req *http.Request) {
	if len(req.URL.RawQuery) > maxQueryBytes {
		http.Error(w, "the declared domains are too long", http.StatusRequestURITooLong)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", policy(declaredOf(req.URL.Query()), r.dashboard))
	// No app is granted a device or a sensor: the frame's allow is empty,
	// and this says so for the page and everything inside it.
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), display-capture=(), usb=(), serial=(), hid=(), bluetooth=(), payment=()")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-cache")
	// A write that fails is a browser that left; there is nothing to tell.
	_, _ = w.Write(r.page)
}
