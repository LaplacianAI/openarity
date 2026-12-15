// Package appsproxy serves the apps host: the MCP Apps spec's sandbox
// proxy, the one page the dashboard frames an app's page through. The host
// is APPS_ORIGIN, a name of its own, so an app's page never runs on the
// dashboard's origin, where the person's token is.
//
// The brain answers that host with the proxy page alone, and every other
// path there 404s: the host's routes win over the API's for any request
// that names it, so the API is never served under it.
package appsproxy

import (
	"bytes"
	_ "embed"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
)

//go:embed proxy.html
var proxyHTML string

var proxyPage = template.Must(template.New("proxy").Parse(proxyHTML))

// A Router serves the apps host.
type Router struct {
	host    string
	page    []byte
	frameBy string
	logger  *slog.Logger
}

// New is the apps host's router, for apps at appsOrigin framed by the
// dashboard at dashboard; both are origins the configuration has checked.
func New(logger *slog.Logger, appsOrigin, dashboard string) *Router {
	apps, err := url.Parse(appsOrigin)
	if err != nil {
		panic("appsproxy: APPS_ORIGIN was checked and does not parse: " + err.Error())
	}
	d, err := url.Parse(dashboard)
	if err != nil {
		panic("appsproxy: PUBLIC_URL was checked and does not parse: " + err.Error())
	}
	frameBy := d.Scheme + "://" + d.Host
	var page bytes.Buffer
	if err := proxyPage.Execute(&page, struct{ Dashboard string }{frameBy}); err != nil {
		panic("appsproxy: the proxy page does not render: " + err.Error())
	}
	// Lowercase, as a browser sends it: the mux matches a host exactly.
	return &Router{host: strings.ToLower(apps.Hostname()), page: page.Bytes(), frameBy: frameBy, logger: logger}
}

// Public: the frame is loaded by a browser holding no token for this host,
// and the page reads nothing.
func (r *Router) Public() bool { return true }

func (r *Router) Register(mux *http.ServeMux, _ api.RouteGuard) {
	mux.HandleFunc("GET "+r.host+"/proxy", r.proxy)
	mux.HandleFunc(r.host+"/", http.NotFound)
}

// proxy is the proxy page, held to the CSP the app's page declared: the
// page is written into a frame inside it, which keeps its policy.
func (r *Router) proxy(w http.ResponseWriter, req *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", policy(declaredOf(req.URL.Query()), r.frameBy))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-cache")
	if _, err := w.Write(r.page); err != nil {
		r.logger.DebugContext(req.Context(), "the apps' proxy page was not written", "error", err)
	}
}
