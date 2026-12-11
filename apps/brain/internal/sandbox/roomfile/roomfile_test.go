package roomfile

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/testhttp"
)

// room answers /file as the handler says, recording the path and token it was
// asked with.
func room(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) sandbox.Endpoint {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(h))
	t.Cleanup(srv.Close)
	return sandbox.Endpoint{URL: srv.URL + Route, Header: http.Header{"Authorization": {"Bearer tok"}}}
}

// get is Open, read to its end: what the room sent, or why not.
func get(ctx context.Context, hc *http.Client, ep sandbox.Endpoint, path string) ([]byte, error) {
	body, _, err := Open(ctx, hc, ep, path)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return io.ReadAll(body)
}

// The file comes back whole, asked for by its path, with the room's token.
func TestAFileIsReadWhole(t *testing.T) {
	t.Parallel()

	var path, auth string
	ep := room(t, func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Query().Get("path"), r.Header.Get("Authorization")
		_, _ = w.Write([]byte("%PDF-1.7\n"))
	})
	got, err := get(t.Context(), testhttp.IsolatedClient(t), ep, "mail/a b&c.pdf")
	if err != nil || string(got) != "%PDF-1.7\n" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	if path != "mail/a b&c.pdf" || auth != "Bearer tok" {
		t.Errorf("asked for %q with %q", path, auth)
	}
}

// The room's own refusal is the model's to read, whatever its status; a 404
// the room did not mark is the provider's, for a room it no longer has.
func TestARefusalIsTheRoomsOrTheProviders(t *testing.T) {
	t.Parallel()

	refused := room(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(problemHeader, "1")
		http.Error(w, "mail/x.pdf does not exist", http.StatusNotFound)
	})
	_, err := get(t.Context(), testhttp.IsolatedClient(t), refused, "mail/x.pdf")
	var p *Problem
	if !errors.As(err, &p) || p.Msg != "mail/x.pdf does not exist" {
		t.Errorf("a refusal = %v, want the room's words", err)
	}

	gone := room(t, func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) })
	if _, err := get(t.Context(), testhttp.IsolatedClient(t), gone, "x"); !errors.Is(err, ErrGone) {
		t.Errorf("an unmarked 404 = %v, want ErrGone", err)
	}
}

// Nothing listening is a room that is gone.
func TestNobodyListeningIsAGoneRoom(t *testing.T) {
	t.Parallel()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	_, err = get(t.Context(), testhttp.IsolatedClient(t), sandbox.Endpoint{URL: "http://" + addr + Route}, "x")
	if !errors.Is(err, ErrGone) {
		t.Errorf("Get = %v, want ErrGone", err)
	}
}

// A file over the most kept is refused, by its length before it is read and
// by what it sends if its length lied; one shorter than it said is a failure,
// which net/http reports, never the part of it that came.
func TestAFileTooLargeOrCutShortIsRefused(t *testing.T) {
	t.Parallel()

	said := room(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(Max+1))
		w.WriteHeader(http.StatusOK)
	})
	var p *Problem
	if _, err := get(t.Context(), testhttp.IsolatedClient(t), said, "big.zip"); !errors.As(err, &p) || !strings.Contains(p.Msg, strconv.Itoa(Max+1)) {
		t.Errorf("a length over the most = %v", err)
	}

	sent := room(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Transfer-Encoding", "chunked")
		_, _ = w.Write(make([]byte, Max+1))
	})
	if _, err := get(t.Context(), testhttp.IsolatedClient(t), sent, "big.zip"); !errors.As(err, &p) {
		t.Errorf("a body over the most = %v", err)
	}

	short := room(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "10")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("abc"))
	})
	if _, err := get(t.Context(), testhttp.IsolatedClient(t), short, "x"); err == nil || errors.As(err, &p) {
		t.Errorf("a body cut short = %v, want a failure of the room's", err)
	}
}

// The token never leaves in an error: the address can carry the provider's.
func TestAnErrorNamesNoAddress(t *testing.T) {
	t.Parallel()

	ep := room(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	ep.URL = strings.Replace(ep.URL, "http://", "http://secret-key@", 1)
	_, err := get(t.Context(), testhttp.IsolatedClient(t), ep, "x")
	if err == nil || strings.Contains(err.Error(), "secret-key") {
		t.Errorf("Get = %v", err)
	}
}

// The path is added to the address's own query, which a provider's address
// can hold; one asked for already is replaced, never sent twice.
func TestThePathJoinsTheAddresssQuery(t *testing.T) {
	t.Parallel()

	var query url.Values
	ep := room(t, func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		_, _ = w.Write([]byte("x"))
	})
	ep.URL += "?sig=abc&path=old"
	if _, err := get(t.Context(), testhttp.IsolatedClient(t), ep, "a&b=c#d.txt"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if query.Get("sig") != "abc" || len(query["path"]) != 1 || query.Get("path") != "a&b=c#d.txt" {
		t.Errorf("asked with %v", query)
	}

	// An address that is not one says so, without the address.
	_, err := get(t.Context(), testhttp.IsolatedClient(t), sandbox.Endpoint{URL: "http://secret-key@a b\x7f"}, "x")
	if err == nil || strings.Contains(err.Error(), "secret-key") {
		t.Errorf("a bad address = %v", err)
	}
}

// A body read past Max keeps failing however often it is read again, and
// never reports what it did not give.
func TestABodyPastMaxKeepsFailing(t *testing.T) {
	t.Parallel()

	b := &bounded{body: io.NopCloser(strings.NewReader(strings.Repeat("x", 10))), left: 4, path: "f"}
	buf := make([]byte, 64)
	n, err := b.Read(buf)
	var p *Problem
	if n != 4 || !errors.As(err, &p) {
		t.Fatalf("first read = %d, %v; want the 4 allowed, then the refusal", n, err)
	}
	for range 3 {
		if n, err := b.Read(buf); n != 0 || !errors.As(err, &p) {
			t.Fatalf("a read again = %d, %v; want nothing and the refusal", n, err)
		}
	}
}

// failingBody fails its first read with err.
type failingBody struct{ err error }

func (f failingBody) Read([]byte) (int, error) { return 0, f.err }
func (failingBody) Close() error               { return nil }

// A body's read that failed keeps a deadline or a cancel as one, so the
// caller can say the file was still arriving, and never says the URL, which
// can carry a provider's token.
func TestAFailedReadKeepsItsKindAndNotItsURL(t *testing.T) {
	t.Parallel()

	const secret = "https://room.example/file?token=s3cr3t"
	for _, c := range []struct {
		cause    error
		deadline bool
		canceled bool
	}{
		{context.DeadlineExceeded, true, false},
		{context.Canceled, false, true},
		{errors.New("connection reset"), false, false},
	} {
		b := &bounded{body: failingBody{&url.Error{Op: "Get", URL: secret, Err: c.cause}}, left: Max, path: "a.bin"}
		_, err := b.Read(make([]byte, 10))
		if err == nil {
			t.Fatalf("%v: no error", c.cause)
		}
		if errors.Is(err, context.DeadlineExceeded) != c.deadline || errors.Is(err, context.Canceled) != c.canceled {
			t.Errorf("%v: %v has the wrong kind", c.cause, err)
		}
		if strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%v: the URL was said: %v", c.cause, err)
		}
	}
}

// A file is put with PUT at the route, its path in the query, its bytes and
// length as given, and the room's token; the room's answer says where.
func TestAFileIsPutWhole(t *testing.T) {
	t.Parallel()
	var method, path, auth, body string
	var length int64
	ep := room(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		method, path, auth, body, length = r.Method, r.URL.Query().Get("path"), r.Header.Get("Authorization"), string(b), r.ContentLength
		_, _ = w.Write([]byte(`{"path":"/workspace/in/a.png","size":4}`))
	})
	got, err := Put(t.Context(), testhttp.IsolatedClient(t), ep, "in/a.png", strings.NewReader("\x89PNG"), 4)
	if err != nil || got != (Placed{Path: "/workspace/in/a.png", Size: 4}) {
		t.Fatalf("Put = %+v, %v", got, err)
	}
	if method != http.MethodPut || path != "in/a.png" || auth != "Bearer tok" || body != "\x89PNG" || length != 4 {
		t.Errorf("room got %s %q %q %q %d", method, path, auth, body, length)
	}
}

// The room's answer is read for what it is: its own refusal, an image too
// old to take a file, no room there, anything else; and a file over Max is
// refused before it is sent.
func TestAPutTheRoomRefusesSaysWhy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		status  int
		problem bool
		size    int64
		check   func(error) bool
	}{
		{"the room's refusal", http.StatusUnprocessableEntity, true, 1, func(err error) bool {
			var p *Problem
			return errors.As(err, &p) && p.Msg == "dir is a directory"
		}},
		{"an old image", http.StatusMethodNotAllowed, false, 1, func(err error) bool { return errors.Is(err, ErrOld) }},
		{"no room", http.StatusNotFound, false, 1, func(err error) bool { return errors.Is(err, ErrGone) }},
		{"something else", http.StatusBadGateway, false, 1, func(err error) bool { return err != nil && strings.Contains(err.Error(), "502") }},
		{"too large", http.StatusOK, false, Max + 1, func(err error) bool {
			var p *Problem
			return errors.As(err, &p) && strings.Contains(p.Msg, "put up to")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			asked := false
			ep := room(t, func(w http.ResponseWriter, _ *http.Request) {
				asked = true
				if tc.problem {
					w.Header().Set(problemHeader, "1")
				}
				http.Error(w, "dir is a directory", tc.status)
			})
			_, err := Put(t.Context(), testhttp.IsolatedClient(t), ep, "dir", strings.NewReader("x"), tc.size)
			if !tc.check(err) {
				t.Errorf("err %v", err)
			}
			if tc.size > Max && asked {
				t.Error("a file over Max was sent")
			}
		})
	}
}

// A put is held to the sandbox's limit: 100 MiB, its MaxUpload, which lives
// in another module and is kept equal by hand.
func TestAPutIsHeldToTheSandboxsLimit(t *testing.T) {
	if Max != 100<<20 {
		t.Errorf("Max = %d; change the sandbox's MaxDownload and MaxUpload with it", Max)
	}
}
