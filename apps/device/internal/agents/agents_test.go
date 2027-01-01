package agents

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// brain is a server that answers each request with the next of its answers, the
// last one from then on, and remembers what it was asked.
type brain struct {
	*httptest.Server
	mu      sync.Mutex
	answers []http.HandlerFunc
	asked   []asked
}

type asked struct {
	what, key, after string
	body             map[string]any
}

func newBrain(t *testing.T, answers ...http.HandlerFunc) *brain {
	t.Helper()
	b := &brain{answers: answers}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := asked{what: r.Method + " " + r.URL.Path, key: r.Header.Get("Authorization"), after: r.Header.Get("Last-Event-ID")}
		_ = json.NewDecoder(r.Body).Decode(&a.body)
		b.mu.Lock()
		b.asked = append(b.asked, a)
		answer := b.answers[min(len(b.asked), len(b.answers))-1]
		b.mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(b.Close)
	return b
}

func (b *brain) seen() []asked {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]asked(nil), b.asked...)
}

// client is this computer, linked to b, that waits for nothing.
func (b *brain) client() *Client {
	c := New(b.URL, "oad_key")
	c.again = func(int) time.Duration { return time.Millisecond }
	return c
}

// says is one answer, as the server gives it: to a key it does not take it says
// whose sign-in it wants.
func says(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Bearer realm="openarity device"`)
		}
		if strings.HasPrefix(body, "{") {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestAServerIsHTTPSUnlessItIsThisComputer(t *testing.T) {
	t.Parallel()

	for address, want := range map[string]string{
		"openarity.acme.dev":            "https://openarity.acme.dev",
		"https://Openarity.acme.dev/":   "https://openarity.acme.dev",
		"openarity.acme.dev:8443":       "https://openarity.acme.dev:8443",
		"127.0.0.1:21120":               "http://127.0.0.1:21120",
		"localhost:21120":               "http://localhost:21120",
		"[::1]:21120":                   "http://[::1]:21120",
		"http://localhost:21120":        "http://localhost:21120",
		"https://localhost":             "https://localhost",
		"https://openarity.acme.dev/ui": "https://openarity.acme.dev",
		"openarity.acme.dev/ui/teams/7/runs?status=failed#newest": "https://openarity.acme.dev",
	} {
		if got, err := Server(" " + address + "\n"); err != nil || got != want {
			t.Errorf("%q is %q (%v), want %q", address, got, err, want)
		}
	}
	for _, address := range []string{
		"", " ", "http://openarity.acme.dev", "http://127.0.0.1.evil.example", "ftp://openarity.acme.dev", "https://", "https://me:secret@openarity.acme.dev",
		"file:///etc/passwd", "a b", "http://10.0.0.7",
		"https://openarity.acme.dev/uix", "openarity.acme.dev/brain/", "http://openarity.acme.dev/ui/", "openarity.acme.dev?team=1", "openarity.acme.dev#link",
	} {
		if got, err := Server(address); err == nil {
			t.Errorf("%q is taken as %q", address, got)
		}
	}
}

func TestAPassIsTradedForAKey(t *testing.T) {
	t.Parallel()

	b := newBrain(t, says(200, `{"id":"d1","name":"Dana’s Mac","team":"Acme","key":"oad_new"}`))
	got, err := Claim(t.Context(), b.URL, "oap_pass", "the secret", "0.1.0")
	if err != nil || got != (Linked{ID: "d1", Name: "Dana’s Mac", Team: "Acme", Key: "oad_new"}) {
		t.Errorf("claimed %+v (%v)", got, err)
	}
	ask := b.seen()[0]
	if ask.what != "POST /device/claim" || ask.key != "" || ask.body["pass"] != "oap_pass" || ask.body["verifier"] != "the secret" || ask.body["app_version"] != "0.1.0" {
		t.Errorf("asked with %+v", ask)
	}

	// Too late, or nothing that makes sense: the server's own word, or ours.
	endless := `{"key":"oad_new","team":"` + strings.Repeat("a", 2*answerMost) + `"}`
	b = newBrain(t, says(401, "this pass links nothing now: link the device again\n"), says(200, `{"team":"Acme"}`), says(200, "hello"), says(200, endless))
	for _, want := range []string{"this pass links nothing now: link the device again", "holds no key", "makes no sense", "makes no sense"} {
		if _, err := Claim(t.Context(), b.URL, "p", "s", ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("claim: %v, want %q", err, want)
		}
	}
}

// A key opens a person's chat. It goes to the server it is for, and not to one
// that server, or whoever answers for it, names.
func TestAKeyFollowsNoRedirect(t *testing.T) {
	t.Parallel()

	other := newBrain(t, says(200, `{}`))
	b := newBrain(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/device", http.StatusTemporaryRedirect)
	})
	if _, err := b.client().Self(t.Context()); err == nil || !strings.Contains(err.Error(), "307") {
		t.Errorf("self: %v, want the redirect refused", err)
	}
	if n := len(other.seen()); n != 0 {
		t.Errorf("the other server was asked %d times", n)
	}
}

func TestTheServerSaysWhoseComputerThisIs(t *testing.T) {
	t.Parallel()

	b := newBrain(t, says(200, `{"name":"Dana’s Mac","person":"dana@acme.dev","team":{"id":"t1","name":"Acme"},"bots":[{"id":"b1","agent":"Helper","word":null},{"id":"b2","agent":"coder","word":"Coder"}]}`))
	got, err := b.client().Self(t.Context())
	if err != nil || got.Name != "Dana’s Mac" || got.Person != "dana@acme.dev" || got.Team.Name != "Acme" || len(got.Bots) != 2 || got.Bots[0] != (Bot{ID: "b1", Agent: "Helper"}) || got.Bots[1] != (Bot{"b2", "coder", "Coder"}) {
		t.Errorf("self is %+v (%v)", got, err)
	}
	if ask := b.seen()[0]; ask.what != "GET /device" || ask.key != "Bearer oad_key" {
		t.Errorf("asked with %+v", ask)
	}
}

// A signed-out computer is told when and by whom. Any other key it does not
// know is not linked, and why says nothing more.
func TestASignedOutKeyIsToldApart(t *testing.T) {
	t.Parallel()

	b := newBrain(t, says(401, `{"signed_out_at":"2026-12-24T08:35:00Z","signed_out_by":"Asha"}`), says(401, "this device is not linked"))
	_, err := b.client().Self(t.Context())
	out := new(SignedOutError)
	if !errors.As(err, &out) || out.By != "Asha" || !out.At.Equal(time.Date(2026, 12, 24, 8, 35, 0, 0, time.UTC)) || out.Error() != "this computer was signed out by Asha" {
		t.Errorf("signed out: %+v (%v)", out, err)
	}
	_, err = b.client().Self(t.Context())
	if out = new(SignedOutError); !errors.As(err, &out) || !out.At.IsZero() || out.Error() != "this computer is not linked" {
		t.Errorf("a key it never knew: %+v (%v)", out, err)
	}
	if (&SignedOutError{At: time.Now()}).Error() != "this computer was signed out" {
		t.Error("nobody is named, and somebody is")
	}
}

// A proxy on the way may want a sign-in of its own, which says nothing of this
// key: it is not taken for signed out, and so not thrown away.
func TestAnothersSignInIsNoSignOut(t *testing.T) {
	t.Parallel()

	b := newBrain(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="the office"`)
		http.Error(w, "sign in to the office network", http.StatusUnauthorized)
	})
	_, err := b.client().Self(t.Context())
	if no := new(RefusedError); !errors.As(err, &no) || no.Status != 401 || no.Error() != "something on the way to the server wants a sign-in of its own: sign in to the office network" {
		t.Errorf("self: %v, want the proxy's own words, and that they are", err)
	}
	if err := b.client().SignOut(t.Context()); err == nil {
		t.Error("signed out, though the server was never asked")
	}
}

// What is written of a new link, in whatever way, holds no key.
func TestANewKeyIsInNoLog(t *testing.T) {
	t.Parallel()

	l := Linked{ID: "d1", Name: "Dana’s Mac", Team: "Acme", Key: "oad_new"}
	var out strings.Builder
	slog.New(slog.NewJSONHandler(&out, nil)).Info("linked", "as", l)
	for _, s := range []string{l.String(), fmt.Sprintf("%v %+v %#v", l, l, l), out.String()} {
		if strings.Contains(s, "oad_new") || !strings.Contains(s, "Dana’s Mac, linked to Acme") {
			t.Errorf("it says %s", s)
		}
	}
}

// Giving up a key that opens nothing is as good as giving up one that does. One
// the server was not told of still opens the chat.
func TestSigningOutIsDoneOnceTheKeyOpensNothing(t *testing.T) {
	t.Parallel()

	b := newBrain(t, says(204, ""), says(401, "this device is not linked"), says(503, "busy"))
	c := b.client()
	for i, fails := range []bool{false, false, true} {
		if err := c.SignOut(t.Context()); (err != nil) != fails {
			t.Errorf("time %d: %v", i, err)
		}
	}
	if ask := b.seen()[0]; ask.what != "DELETE /device" {
		t.Errorf("asked with %+v", ask)
	}
}

// What went wrong is for a person to read: no page of a proxy, no trace of a
// server, no address with a pass in it.
func TestARefusalIsReadable(t *testing.T) {
	t.Parallel()

	for body, c := range map[string]struct {
		status int
		want   string
	}{
		"<html>Bad Gateway</html>":            {502, "the server answered 502 Bad Gateway"},
		"internal server error at main.go:12": {500, "the server answered 500 Internal Server Error"},
		"":                                    {404, "the server answered 404 Not Found"},
		"<!doctype html>":                     {403, "the server answered 403 Forbidden"},
	} {
		if _, err := newBrain(t, says(c.status, body)).client().Self(t.Context()); err == nil || err.Error() != c.want {
			t.Errorf("%d %q: %v, want %q", c.status, body, err, c.want)
		}
	}
	gone := newBrain(t, says(200, ""))
	gone.Close()
	if _, err := gone.client().Self(t.Context()); err == nil || strings.Contains(err.Error(), gone.URL+"/device") || !strings.Contains(err.Error(), "cannot be reached") {
		t.Errorf("no server: %v", err)
	}
}
