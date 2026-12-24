// Package link links this computer to its person's team. They are signed in in
// their browser, so that is where they say yes: the browser is opened on the
// team's own page, and brings back a pass, to this computer and nowhere else.
package link

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// Device is this computer, as its person knows it.
type Device struct {
	Name string
	// Platform is the system it runs: macos, windows, linux, ios or android.
	Platform string
	Version  string // the app's
}

// waits is how long the browser is waited for.
const waits = 5 * time.Minute

// ErrTooLong is a browser that never came back.
var ErrTooLong = errors.New("nobody pressed Link in the browser, so nothing was linked")

// Run links this computer to a team on a server. browse opens an address in the
// person's browser.
func Run(ctx context.Context, server string, d Device, browse func(address string) error) (agents.Linked, error) {
	return run(ctx, waits, server, d, browse)
}

func run(ctx context.Context, most time.Duration, server string, d Device, browse func(address string) error) (agents.Linked, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, most, ErrTooLong)
	defer cancel()
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return agents.Linked{}, fmt.Errorf("listening for the browser: %w", err)
	}
	a := &answer{
		server: server, version: d.Version, host: l.Addr().String(),
		verifier: secret(), state: secret(), got: make(chan result, 1), told: make(chan struct{}, 1),
	}
	s := &http.Server{Handler: a.routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.Serve(l) }()
	defer func() { _ = s.Close() }()

	if err := browse(a.page(d)); err != nil {
		return agents.Linked{}, fmt.Errorf("opening the browser: %w", err)
	}
	select {
	case <-ctx.Done():
		// A pass that is being traded links this computer, whatever they press
		// here meanwhile, so what comes of it is waited for.
		if r := a.close(); r != nil {
			return r.linked, r.err
		}
		return agents.Linked{}, context.Cause(ctx)
	case r := <-a.got:
		// They read in the browser that it is done, or why it is not.
		select {
		case <-a.told:
			stop, end := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer end()
			_ = s.Shutdown(stop)
		case <-time.After(3 * time.Second):
		}
		return r.linked, r.err
	}
}

// secret is 32 random bytes, as an address may hold them.
func secret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

type result struct {
	linked agents.Linked
	err    error
}

// answer waits for what the browser brings.
type answer struct {
	server, version string
	host            string // where it is asked for, port and all
	// verifier is the secret behind the challenge that goes through the
	// browser: whoever sees the pass there cannot use it. state is ours, and
	// comes back with the answer to what this app asked.
	verifier, state string

	mu     sync.Mutex // held while the pass is traded
	last   *result    // what came of it; none until it is here
	closed bool       // nobody waits for it any more
	got    chan result
	told   chan struct{} // the page that says so was read
}

// close takes no more passes, and gives what came of the one that was here, if
// one was.
func (a *answer) close() *result {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	return a.last
}

// page is the address of the team's page for this computer.
func (a *answer) page(d Device) string {
	_, port, _ := net.SplitHostPort(a.host)
	sum := sha256.Sum256([]byte(a.verifier))
	return a.server + "/ui/link?" + url.Values{
		"name": {d.Name}, "platform": {d.Platform}, "port": {port},
		"challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "state": {a.state},
	}.Encode()
}

func (a *answer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /linked", a.linked)
	mux.HandleFunc("GET /done", a.done)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Another site may have a name that leads here. Only this address is
		// this app's.
		if r.Host != a.host {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		mux.ServeHTTP(w, r)
	})
}

// linked takes the pass and trades it, once. The browser goes on to a page
// whose address does not hold it.
func (a *answer) linked(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(a.state)) != 1 {
		http.Error(w, "This is no answer to what the app asked. Start again from the app.", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	if a.last == nil && !a.closed {
		// A browser that goes away meanwhile leaves no computer half linked.
		got, err := agents.Claim(context.WithoutCancel(r.Context()), a.server, q.Get("pass"), a.verifier, a.version)
		a.last = &result{got, err}
		a.got <- *a.last
	}
	a.mu.Unlock()
	http.Redirect(w, r, "/done", http.StatusSeeOther)
}

// done says in the browser what came of it.
func (a *answer) done(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	last := a.last
	a.mu.Unlock()
	if last == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = said.Execute(w, struct {
		Team, Name string
		Failed     bool
	}{last.linked.Team, last.linked.Name, last.err != nil})
	select {
	case a.told <- struct{}{}:
	default: // read twice
	}
}

var said = template.Must(template.New("said").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{if .Failed}}Not linked{{else}}Linked to {{.Team}}{{end}}</title>
<style>
:root{color-scheme:light dark;--bg:light-dark(#fbf7ef,#1a2023);--ink:light-dark(#2e3a3d,#d9d3c7);--mu:light-dark(#5f6763,#8a9391)}
body{margin:0;min-height:100dvh;display:grid;place-content:center;padding:16px;background:var(--bg);color:var(--ink);font:14px/1.45 ui-sans-serif,system-ui,sans-serif}
main{max-width:352px}h1{font-size:24px;line-height:1.3;letter-spacing:-.025em;margin:0 0 4px;text-wrap:balance}p{margin:0;color:var(--mu)}
</style></head><body><main>
{{if .Failed}}<h1>It was not linked</h1><p>The app says why. Start again from there.</p>
{{else}}<h1>{{.Name}} is linked to {{.Team}}</h1><p>You can close this tab.</p>{{end}}
</main></body></html>`))
