package mcpservers

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/access"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
)

// A discovery that outlasts the server's write timeout, as a command server's
// first start does, still reaches its caller.
func TestADiscoveryLongerThanTheWriteTimeoutIsStillAnswered(t *testing.T) {
	t.Parallel()

	row := aURLServer(uuid.New(), "linkedin")
	s := newFakeStore(row)
	d := &fakeDiscoverer{store: s, tools: discovered("search_people"), during: func() { time.Sleep(300 * time.Millisecond) }}
	mux := http.NewServeMux()
	New(discardLogger(), s, d, &s.vault, Ending{Secrets: &s.vault, Revoker: &s.revoker}, access.NewGuard(discardLogger(), s, &fakeAuthz{allowed: true})).
		Register(mux, api.NewGuard(serverRoutes(t), &fakeAuthz{allowed: true}, liveTeams{}, discardLogger()))
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), memberOf(row.TeamID))))
	}))
	srv.Config.WriteTimeout = 100 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+discoverOf(row.TeamID, row.ID), http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("the answer was cut off: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "search_people") {
		t.Fatalf("status %d, body %q, err %v; want the tools", resp.StatusCode, body, err)
	}
}

// refusingWriter cannot have its write deadline moved, as a connection
// already closing cannot.
type refusingWriter struct{ *httptest.ResponseRecorder }

func (refusingWriter) SetWriteDeadline(time.Time) error {
	return errors.New("the connection is closing")
}

// A write deadline that cannot be moved is said, for the answer may be cut
// at the server's write timeout; the discovery still goes ahead. A writer
// with no deadline at all, such as a recorder, is not worth saying.
func TestAWriteDeadlineThatCannotBeMovedIsLogged(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		writer func(*httptest.ResponseRecorder) http.ResponseWriter
		logged bool
	}{
		{"refused", func(r *httptest.ResponseRecorder) http.ResponseWriter { return refusingWriter{r} }, true},
		{"not supported", func(r *httptest.ResponseRecorder) http.ResponseWriter { return r }, false},
	} {
		row := aURLServer(uuid.New(), "linkedin")
		s := newFakeStore(row)
		var logs bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logs, nil))
		mux := http.NewServeMux()
		New(logger, s, &fakeDiscoverer{store: s, tools: discovered("search_people")}, &s.vault, Ending{Secrets: &s.vault, Revoker: &s.revoker}, access.NewGuard(discardLogger(), s, &fakeAuthz{allowed: true})).
			Register(mux, api.NewGuard(serverRoutes(t), &fakeAuthz{allowed: true}, liveTeams{}, discardLogger()))
		req := httptest.NewRequestWithContext(auth.WithUser(t.Context(), memberOf(row.TeamID)), http.MethodPost, discoverOf(row.TeamID, row.ID), http.NoBody)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(tc.writer(rec), req)

		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "search_people") {
			t.Errorf("%s: status %d, body %q; want the tools", tc.name, rec.Code, rec.Body.String())
		}
		if got := strings.Contains(logs.String(), "write timeout"); got != tc.logged {
			t.Errorf("%s: logged %v, want %v:\n%s", tc.name, got, tc.logged, logs.String())
		}
	}
}
