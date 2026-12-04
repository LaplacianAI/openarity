package blueprints

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/middleware"
)

// slowServer is the routes behind a server whose write timeout is shorter
// than the discovery an apply does after it commits, as a command server's
// first room start is.
func (w *world) slowServer(t *testing.T) *httptest.Server {
	t.Helper()
	w.refresh.delay = 300 * time.Millisecond
	// Through the request log, as server.New mounts the routes: its writer
	// must let the deadline through.
	srv := httptest.NewUnstartedServer(middleware.LogRequests(discard())(w.handler(t)))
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

// deadlines records when an answer's write deadline was moved, and how far:
// each move's length from when it was made. err, when set, is its refusal.
type deadlines struct {
	*httptest.ResponseRecorder
	at    []time.Time
	moves []time.Duration
	err   error
}

func (d *deadlines) SetWriteDeadline(to time.Time) error {
	now := time.Now()
	d.at = append(d.at, now)
	d.moves = append(d.moves, to.Sub(now))
	return d.err
}

// about is whether a move of got is want, measured a moment after it was
// asked for: at most want, and less by under a second.
func about(got, want time.Duration) bool { return got > want-time.Second && got <= want }

// The answer's deadline is moved once the apply has written, so the skill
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
	if !about(rec.moves[0], applyWindow+api.WriteBudget) {
		t.Errorf("moved by %s, want the window and the time to write", rec.moves[0])
	}
}

// Only an apply that reached its write moves the deadline: one refused
// before it (no digest, refusals) keeps the server's own, as a stale plan
// does above. One
// whose write failed, which may itself have taken long, is answered on a
// moved deadline too, only as long as writing the answer takes: there is no
// discovery to wait for.
func TestTheDeadlineIsMovedOnlyOnceTheApplyHasWritten(t *testing.T) {
	t.Parallel()
	bp := withServers(Blueprint{}, "helpdesk")
	fromPlan := func(bp Blueprint) func(*testing.T, *world) applyRequest {
		return func(t *testing.T, w *world) applyRequest {
			return applyRequest{Blueprint: bp, PlanDigest: w.plan(t, bp).Digest}
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(*world)
		body  func(*testing.T, *world) applyRequest
		code  int
		moved []time.Duration
	}{
		{"no digest", func(*world) {}, func(*testing.T, *world) applyRequest { return applyRequest{Blueprint: bp} }, http.StatusBadRequest, nil},
		{"refused", func(w *world) { w.authz.holds["tool:write"] = false }, fromPlan(bp), http.StatusUnprocessableEntity, nil},
		{
			"the write failed", func(w *world) { w.failOn = "delegates" }, fromPlan(supportTeam()), http.StatusInternalServerError,
			[]time.Duration{api.WriteBudget},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			body := tc.body(t, w)
			tc.setup(w)
			rec := &deadlines{ResponseRecorder: httptest.NewRecorder()}
			w.handler(t).ServeHTTP(rec, w.request(t, "/teams/"+w.team.String()+"/blueprints/apply", body))
			moved(t, rec, tc.code, tc.moved)
		})
	}
}

// moved fails unless rec answered code, its deadline moved by each of want.
func moved(t *testing.T, rec *deadlines, code int, want []time.Duration) {
	t.Helper()
	if rec.Code != code || len(rec.moves) != len(want) {
		t.Fatalf("status %d, deadline moved %v; want %d and %v: %s", rec.Code, rec.moves, code, want, rec.Body)
	}
	for i := range want {
		if !about(rec.moves[i], want[i]) {
			t.Errorf("moved by %s, want %s", rec.moves[i], want[i])
		}
	}
}

// A proposal applied moves the deadline as an apply does: not for a stale
// plan; by the window and the time to write once it has committed; and only
// by the time to write when its write failed, or found the proposal taken
// meanwhile.
func TestAProposalsDeadlineIsMovedOnlyOnceItHasWritten(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		stale  bool
		failOn string
		code   int
		moved  []time.Duration
	}{
		{"a stale plan", true, "", http.StatusConflict, nil},
		{"applied", false, "", http.StatusOK, []time.Duration{applyWindow + api.WriteBudget}},
		{"the write failed", false, "delegates", http.StatusInternalServerError, []time.Duration{api.WriteBudget}},
		{"taken meanwhile", false, "superseded", http.StatusConflict, []time.Duration{api.WriteBudget}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			got, err := w.propose(t, w.builderRun(t, "group", nil), delegatingTeam())
			if err != nil {
				t.Fatalf("propose: %v", err)
			}
			p, code := w.proposal(t, got.ID)
			if code != http.StatusOK || p.Plan == nil {
				t.Fatalf("proposal %d %+v has no plan", code, p)
			}
			digest := p.Plan.Digest
			if tc.stale {
				digest = "stale"
			}
			w.failOn = tc.failOn
			rec := &deadlines{ResponseRecorder: httptest.NewRecorder()}
			w.handler(t).ServeHTTP(rec, w.request(t, "/teams/"+w.team.String()+"/proposals/"+got.ID.String()+"/apply",
				applyProposal{PlanDigest: digest}))
			moved(t, rec, tc.code, tc.moved)
		})
	}
}

// A deadline the connection will not move is logged on both apply routes,
// and the apply goes ahead: the answer may be cut, the write is not undone.
func TestARefusedDeadlineIsLoggedAndTheApplyStands(t *testing.T) {
	t.Parallel()
	closing := errors.New("the connection is closing")
	for _, tc := range []struct {
		name string
		path func(*testing.T, *world) (string, any)
	}{
		{"apply", func(t *testing.T, w *world) (string, any) {
			bp := withServers(Blueprint{}, "helpdesk")
			return "/teams/" + w.team.String() + "/blueprints/apply", applyRequest{Blueprint: bp, PlanDigest: w.plan(t, bp).Digest}
		}},
		{"proposal", func(t *testing.T, w *world) (string, any) {
			got, err := w.propose(t, w.builderRun(t, "group", nil), builtTeam())
			if err != nil {
				t.Fatalf("propose: %v", err)
			}
			p, _ := w.proposal(t, got.ID)
			return "/teams/" + w.team.String() + "/proposals/" + got.ID.String() + "/apply", applyProposal{PlanDigest: p.Plan.Digest}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.logs = &syncBuffer{}
			path, body := tc.path(t, w)
			rec := &deadlines{ResponseRecorder: httptest.NewRecorder(), err: closing}
			w.handler(t).ServeHTTP(rec, w.request(t, path, body))
			if rec.Code != http.StatusOK || !strings.Contains(w.logs.String(), "write timeout") {
				t.Errorf("status %d, logs %q; want 200 and the refusal logged", rec.Code, w.logs.String())
			}
		})
	}
}

func (w *world) request(t *testing.T, path string, body any) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, bytes.NewReader(raw(t, body)))
	req.Header.Set("Content-Type", "application/json")
	return req
}

// delegatingTeam is the builder's team with a delegate, so a failOn of
// "delegates" fails its write.
func delegatingTeam() map[string]any {
	team := builtTeam()
	agent := func(name string) map[string]any {
		return map[string]any{
			"name": name, "instructions": "Help.", "pattern": "react", "max_steps": 10,
			"model": map[string]any{"name": "m", "max_tokens": 1024},
		}
	}
	triage := agent("triage")
	triage["skills"] = []string{"support-faq"}
	triage["delegation"] = "listed"
	triage["delegates"] = []string{"writer"}
	team["agents"] = []any{triage, agent("writer")}
	return team
}
