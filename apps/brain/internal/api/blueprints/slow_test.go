package blueprints

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// slowServer is the routes behind a server whose write timeout is shorter
// than the discovery an apply does after it commits, as a command server's
// first room start is.
func (w *world) slowServer(t *testing.T) *httptest.Server {
	t.Helper()
	w.refresh.delay = 300 * time.Millisecond
	srv := httptest.NewUnstartedServer(w.handler(t))
	srv.Config.WriteTimeout = 100 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func post(t *testing.T, srv *httptest.Server, path string, body any) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+path, bytes.NewReader(raw(t, body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("the answer was cut off: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("the answer was cut off: %v", err)
	}
	return resp.StatusCode, string(got)
}

// An apply whose discovery outlasts the server's write timeout still
// answers, with the servers' tools.
func TestAnApplyLongerThanTheWriteTimeoutIsStillAnswered(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.refresh.tools = map[string][]string{"helpdesk": {"create_ticket"}}
	srv := w.slowServer(t)
	bp := withServers(Blueprint{}, "helpdesk")

	code, body := post(t, srv, "/teams/"+w.team.String()+"/blueprints/apply", applyRequest{Blueprint: bp, PlanDigest: w.plan(t, bp).Digest})
	if code != http.StatusOK || !strings.Contains(body, "create_ticket") {
		t.Fatalf("status %d, body %q; want the applied answer with the tools", code, body)
	}
}

// A proposal applied answers past the write timeout too.
func TestAProposalAppliedLongerThanTheWriteTimeoutIsStillAnswered(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.refresh.tools = map[string][]string{"helpdesk": {"create_ticket"}}
	srv := w.slowServer(t)
	team := builtTeam()
	team["mcp_servers"] = []any{map[string]any{"name": "helpdesk", "url": "https://helpdesk.example/mcp"}}
	got, err := w.propose(t, w.builderRun(t, "group", nil), team)
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	p, _ := w.proposal(t, got.ID)
	if p.Plan == nil {
		t.Fatalf("proposal %+v has no plan", p)
	}

	code, body := post(t, srv, "/teams/"+w.team.String()+"/proposals/"+got.ID.String()+"/apply", applyProposal{PlanDigest: p.Plan.Digest})
	if code != http.StatusOK || !strings.Contains(body, "create_ticket") {
		t.Fatalf("status %d, body %q; want the applied answer with the tools", code, body)
	}
}

// deadlines records when an answer's write deadline was moved.
type deadlines struct {
	*httptest.ResponseRecorder
	at []time.Time
}

func (d *deadlines) SetWriteDeadline(time.Time) error {
	d.at = append(d.at, time.Now())
	return nil
}

// The answer's deadline is moved once the apply has committed, so the skill
// files and the transaction before it do not spend the time to write the
// answer; an apply refused before it writes keeps the server's own.
func TestTheAnswersDeadlineIsMovedAfterTheCommit(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	bp := withServers(Blueprint{}, "helpdesk")
	path := "/teams/" + w.team.String() + "/blueprints/apply"

	stale := &deadlines{ResponseRecorder: httptest.NewRecorder()}
	w.handler(t).ServeHTTP(stale, w.request(t, path, applyRequest{Blueprint: bp, PlanDigest: "stale"}))
	if stale.Code != http.StatusConflict || len(stale.at) != 0 {
		t.Fatalf("a stale plan: status %d, deadline moved %d times; want 409 and the server's own", stale.Code, len(stale.at))
	}

	rec := &deadlines{ResponseRecorder: httptest.NewRecorder()}
	w.handler(t).ServeHTTP(rec, w.request(t, path, applyRequest{Blueprint: bp, PlanDigest: w.plan(t, bp).Digest}))
	if rec.Code != http.StatusOK || len(rec.at) != 1 {
		t.Fatalf("status %d, deadline moved %d times; want 200 and once", rec.Code, len(rec.at))
	}
	if committed := time.Unix(0, w.committed.Load()); rec.at[0].Before(committed) {
		t.Errorf("the deadline was moved at %s, before the commit at %s", rec.at[0], committed)
	}
}

func (w *world) request(t *testing.T, path string, body any) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, bytes.NewReader(raw(t, body)))
	req.Header.Set("Content-Type", "application/json")
	return req
}
