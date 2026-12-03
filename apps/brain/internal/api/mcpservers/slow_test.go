package mcpservers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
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
	New(discardLogger(), s, d, &s.vault, Ending{Secrets: &s.vault, Revoker: &s.revoker}).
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
