package link

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// brain gives a key for the pass "oap_good" to whoever holds the secret behind
// the challenge the page was opened with, once.
type brain struct {
	*httptest.Server
	challenge atomic.Value
	claims    atomic.Int32
	team      string
	claiming  func(context.Context) // done before a claim is answered
}

func newBrain(t *testing.T) *brain {
	t.Helper()
	b := &brain{team: "Acme"}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ask struct{ Pass, Verifier string }
		_ = json.NewDecoder(r.Body).Decode(&ask)
		sum := sha256.Sum256([]byte(ask.Verifier))
		b.claims.Add(1)
		if b.claiming != nil {
			b.claiming(r.Context())
		}
		if r.URL.Path != "/device/claim" || ask.Pass != "oap_good" || base64.RawURLEncoding.EncodeToString(sum[:]) != b.challenge.Load() {
			http.Error(w, "this pass links nothing now: link the device again", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(agents.Linked{ID: "d1", Name: "Dana’s Mac", Team: b.team, Key: "oad_key"})
	}))
	t.Cleanup(b.Close)
	return b
}

var mac = Device{Name: "Dana’s Mac & more", Platform: "macos", Version: "0.1.0"}

// browser is a person's browser: it goes where it is sent, and reads the page.
func browser(t *testing.T, address string) (status int, at *url.URL, page string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
	if err != nil {
		t.Error(err)
		return 0, &url.URL{}, ""
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Error(err)
		return 0, &url.URL{}, ""
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Request.URL, string(b)
}

// asked reads what the app opened the page with, and gives the address the page
// answers at.
func (b *brain) asked(t *testing.T, address string) func(pass, state string) string {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Error(err)
		return func(string, string) string { return "" }
	}
	q := u.Query()
	if got := u.Scheme + "://" + u.Host; got != b.URL || u.Path != "/ui/link" || q.Get("name") != mac.Name || q.Get("platform") != "macos" {
		t.Errorf("the page is opened at %s", address)
	}
	if len(q.Get("challenge")) != 43 || len(q.Get("state")) < 16 {
		t.Errorf("a challenge of %d and a state of %d", len(q.Get("challenge")), len(q.Get("state")))
	}
	b.challenge.Store(q.Get("challenge"))
	return func(pass, state string) string {
		if state == "" {
			state = q.Get("state")
		}
		return "http://127.0.0.1:" + q.Get("port") + "/linked?" + url.Values{"pass": {pass}, "state": {state}}.Encode()
	}
}

func TestAPressInTheBrowserLinksThisComputer(t *testing.T) {
	t.Parallel()

	b := newBrain(t)
	b.team = `Acme <script>alert(1)</script>`
	seen := make(chan struct{})
	got, err := Run(t.Context(), b.URL, mac, func(address string) error {
		answer := b.asked(t, address)
		go func() {
			defer close(seen)
			status, at, page := browser(t, answer("oap_good", ""))
			// The pass is in nobody's history: the address that stays has none.
			if status != 200 || at.Path != "/done" || at.RawQuery != "" {
				t.Errorf("the browser ends at %s with %d", at, status)
			}
			if !strings.Contains(page, "Dana’s Mac is linked to Acme &lt;script&gt;") || strings.Contains(page, "<script>") || strings.Contains(page, "oad_") {
				t.Errorf("it reads %s", page)
			}
		}()
		return nil
	})
	<-seen
	if want := (agents.Linked{ID: "d1", Name: "Dana’s Mac", Team: b.team, Key: "oad_key"}); err != nil || got != want {
		t.Errorf("linked %+v (%v), want %+v", got, err, want)
	}
}

// Another page may send the browser here with a pass of its own, which would
// link this computer to a chat that is someone else's.
func TestAnAnswerToSomethingElseIsNoAnswer(t *testing.T) {
	t.Parallel()

	b := newBrain(t)
	seen := make(chan struct{})
	_, err := Run(t.Context(), b.URL, mac, func(address string) error {
		answer := b.asked(t, address)
		for _, state := range []string{"abcdefghijklmnopqrstuvwxyz", strings.Repeat("x", 43)} {
			if status, _, page := browser(t, answer("oap_good", state)); status != 400 || !strings.Contains(page, "Start again from the app") {
				t.Errorf("with the state %q: %d %s", state, status, page)
			}
		}
		u, _ := url.Parse(answer("oap_good", ""))
		for _, path := range []string{"/", "/done", "/device"} {
			if status, _, _ := browser(t, "http://"+u.Host+path); status != 404 {
				t.Errorf("%s answers %d before anything was linked", path, status)
			}
		}
		// A site whose name was made to lead here is not this address.
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, u.String(), nil)
		req.Host = "evil.example"
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 404 {
			t.Errorf("under another name it answers %d", resp.StatusCode)
		}
		if n := b.claims.Load(); n != 0 {
			t.Errorf("%d passes were traded", n)
		}
		go func() { // and the right one still links
			defer close(seen)
			browser(t, answer("oap_good", ""))
		}()
		return nil
	})
	<-seen
	if err != nil {
		t.Error(err)
	}
}

// A tab may be closed while the pass is traded. The server made the key then,
// and this computer has to have it.
func TestATabThatIsClosedMeanwhileLinksAllTheSame(t *testing.T) {
	t.Parallel()

	b := newBrain(t)
	tab, closes := context.WithCancel(t.Context())
	b.claiming = func(claim context.Context) {
		closes()
		select { // a claim that goes with the tab is given up now
		case <-claim.Done():
		case <-time.After(300 * time.Millisecond):
		}
	}
	got, err := Run(t.Context(), b.URL, mac, func(address string) error {
		answer := b.asked(t, address)
		go func() {
			req, _ := http.NewRequestWithContext(tab, http.MethodGet, answer("oap_good", ""), nil)
			if resp, err := http.DefaultClient.Do(req); err == nil {
				_ = resp.Body.Close()
			}
		}()
		return nil
	})
	if err != nil || got.Key != "oad_key" {
		t.Errorf("linked %+v (%v), want its key", got, err)
	}
}

// They may stop the app in the very moment the pass is traded. The server made
// the key then, so the app takes it: a computer that is linked and does not know
// it could not sign itself out. A pass that comes later links nothing.
func TestAPassThatIsBeingTradedIsTraded(t *testing.T) {
	t.Parallel()

	b := newBrain(t)
	ctx, stop := context.WithCancel(t.Context())
	b.claiming = func(context.Context) { stop(); time.Sleep(50 * time.Millisecond) }
	got, err := Run(ctx, b.URL, mac, func(address string) error {
		answer := b.asked(t, address)
		go func() {
			req, _ := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodGet, answer("oap_good", ""), nil)
			if resp, err := http.DefaultClient.Do(req); err == nil {
				_ = resp.Body.Close()
			}
		}()
		return nil
	})
	if err != nil || got.Key != "oad_key" || b.claims.Load() != 1 {
		t.Errorf("linked %+v (%v) by %d claims, want its key", got, err, b.claims.Load())
	}

	a := &answer{host: "127.0.0.1:1", state: "s", server: b.URL, got: make(chan result, 1)}
	if a.close() != nil {
		t.Error("something came of a pass that never was")
	}
	a.linked(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/linked?state=s&pass=oap_good", nil))
	if n := b.claims.Load(); n != 1 {
		t.Errorf("a pass that came once nobody waited was traded: %d claims", n)
	}
}

func TestAPassThatLinksNothingIsSaidInBothPlaces(t *testing.T) {
	t.Parallel()

	b := newBrain(t)
	seen := make(chan struct{})
	_, err := Run(t.Context(), b.URL, mac, func(address string) error {
		answer := b.asked(t, address)
		go func() {
			defer close(seen)
			if _, _, page := browser(t, answer("oap_late", "")); !strings.Contains(page, "It was not linked") {
				t.Errorf("it reads %s", page)
			}
		}()
		return nil
	})
	<-seen
	if err == nil || err.Error() != "this pass links nothing now: link the device again" {
		t.Errorf("run: %v", err)
	}
}

// A browser may load a page twice. A pass is good once.
func TestAPageLoadedTwiceTradesThePassOnce(t *testing.T) {
	t.Parallel()

	b := newBrain(t)
	a := &answer{server: b.URL, host: "127.0.0.1:1", verifier: secret(), state: secret(), got: make(chan result, 1), told: make(chan struct{}, 1)}
	u, _ := url.Parse(a.page(mac))
	b.challenge.Store(u.Query().Get("challenge"))
	for range 2 {
		for path, want := range map[string]int{"/linked?pass=oap_good&state=" + a.state: 303, "/done": 200} {
			if path == "/done" && b.claims.Load() == 0 {
				continue // the order of a map
			}
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
			r.Host = a.host
			a.routes().ServeHTTP(w, r)
			if w.Code != want || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" ||
				!strings.HasPrefix(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
				t.Errorf("%s answers %d with %v", path, w.Code, w.Header())
			}
		}
	}
	if n := b.claims.Load(); n != 1 {
		t.Errorf("traded %d times", n)
	}
	if r := <-a.got; r.err != nil || r.linked.Key != "oad_key" {
		t.Errorf("got %+v", r)
	}
}

func TestNobodyIsWaitedForForEver(t *testing.T) {
	t.Parallel()

	var port string
	nothing := func(address string) error {
		u, _ := url.Parse(address)
		port = u.Query().Get("port")
		return nil
	}
	if _, err := run(t.Context(), 50*time.Millisecond, "http://127.0.0.1:1", mac, nothing); !errors.Is(err, ErrTooLong) {
		t.Errorf("nobody came: %v", err)
	}
	if c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", "127.0.0.1:"+port); err == nil {
		_ = c.Close()
		t.Error("it listens still")
	}
	ctx, stop := context.WithCancel(t.Context())
	if _, err := Run(ctx, "http://127.0.0.1:1", mac, func(string) error { stop(); return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
	if _, err := Run(t.Context(), "http://127.0.0.1:1", mac, func(string) error { return errors.New("no browser") }); err == nil || !strings.Contains(err.Error(), "no browser") {
		t.Errorf("no browser: %v", err)
	}
}
