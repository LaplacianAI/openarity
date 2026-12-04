package blueprints

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/mcpservers"
	"github.com/LaplacianAI/openarity/apps/brain/internal/discovery"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// fakeRefresher answers for each server by name: its tools, or its error.
// A server in hang never answers, as a room that will not start; delay is
// how long every answer takes.
type fakeRefresher struct {
	mu    sync.Mutex
	seen  []db.McpServer
	tools map[string][]string
	errs  map[string]error
	hang  map[string]bool
	delay time.Duration
	asked atomic.Int32
}

func (f *fakeRefresher) Refresh(ctx context.Context, row db.McpServer) ([]discovery.Tool, error) {
	f.asked.Add(1)
	if f.hang[row.Name] {
		<-ctx.Done()
		return nil, fmt.Errorf("starting the room: %w", ctx.Err())
	}
	select {
	case <-time.After(f.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, row)
	if err := f.errs[row.Name]; err != nil {
		return nil, err
	}
	var out []discovery.Tool
	for _, n := range f.tools[row.Name] {
		out = append(out, discovery.Tool{Name: n})
	}
	return out, nil
}

func (f *fakeRefresher) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.seen))
	for i, r := range f.seen {
		out[i] = r.Name
	}
	slices.Sort(out)
	return out
}

func withServers(bp Blueprint, names ...string) Blueprint {
	for _, n := range names {
		url := "https://" + n + ".example/mcp"
		bp.MCPServers = append(bp.MCPServers, serverSpec{Name: n, URL: &url})
	}
	return bp
}

func appliedOf(t *testing.T, body []byte) applied {
	t.Helper()
	var out applied
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("applied: %v", err)
	}
	return out
}

func discoveredBy(out applied) map[string]Discovered {
	m := map[string]Discovered{}
	for _, d := range out.Discovered {
		m[d.Server] = d
	}
	return m
}

func TestAnApplyAsksEveryServerItWroteForItsTools(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.refresh.tools = map[string][]string{"helpdesk": {"create_ticket", "close_ticket"}, "billing": {"refund"}}

	rec := w.apply(t, withServers(supportTeam(), "billing"))
	if rec.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body)
	}
	out := appliedOf(t, rec.Body.Bytes())
	got := discoveredBy(out)
	if d := got["helpdesk"]; !slices.Equal(d.Tools, []string{"create_ticket", "close_ticket"}) || d.Error != "" {
		t.Errorf("helpdesk: %+v", d)
	}
	if d := got["billing"]; !slices.Equal(d.Tools, []string{"refund"}) || d.Error != "" {
		t.Errorf("billing: %+v", d)
	}

	// Each server is asked as it was committed: the row a discover records
	// against is the one the apply made.
	ids := map[string]uuid.UUID{}
	for _, c := range out.Changes {
		if c.Kind == KindMCPServer {
			ids[c.Name] = *c.ID
		}
	}
	for _, row := range w.refresh.seen {
		if row.ID != ids[row.Name] || row.UpdatedAt.IsZero() {
			t.Errorf("%s was discovered as %v, want the written row %v", row.Name, row.ID, ids[row.Name])
		}
	}
}

func TestAServerThatCannotBeDiscoveredIsReportedAndTheApplyStands(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.refresh.tools = map[string][]string{"billing": {"refund"}}
	w.refresh.errs = map[string]error{
		"helpdesk": &mcpservers.Failure{Message: "auth_secret_ref names a secret that is not in the secret store, or is empty", Status: 422},
		"crm":      errors.New("dial tcp 10.0.0.7:5432: secret internal detail"),
		"notes":    mcpservers.ErrChanged,
	}

	rec := w.apply(t, withServers(supportTeam(), "billing", "crm", "notes"))
	if rec.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body)
	}
	got := discoveredBy(appliedOf(t, rec.Body.Bytes()))

	if d := got["helpdesk"]; d.Error == "" || len(d.Tools) != 0 || d.Tools == nil {
		t.Errorf("helpdesk: %+v; want its reason and an empty list", d)
	}
	if d := got["crm"]; d.Error != "the brain could not discover it; discover it again" {
		t.Errorf("crm: %q; the brain's own error must not reach the caller", d.Error)
	}
	if d := got["notes"]; d.Error == "" {
		t.Errorf("notes: %+v; want discover it again", d)
	}
	if d := got["billing"]; !slices.Equal(d.Tools, []string{"refund"}) {
		t.Errorf("billing: %+v; one failure must not cost another its tools", d)
	}
	if n := w.written(t)["mcp_servers"]; n != 4 {
		t.Errorf("%d servers written, want all 4 kept", n)
	}
}

func TestAServerTheApplyLeftAloneIsNotAskedAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)

	if rec := w.apply(t, supportTeam()); rec.Code != http.StatusOK {
		t.Fatalf("first apply: %d %s", rec.Code, rec.Body)
	}
	w.refresh.mu.Lock()
	w.refresh.seen = nil
	w.refresh.mu.Unlock()

	rec := w.apply(t, supportTeam())
	if rec.Code != http.StatusOK {
		t.Fatalf("second apply: %d %s", rec.Code, rec.Body)
	}
	if got := w.refresh.names(); len(got) != 0 {
		t.Errorf("asked %v again, though nothing changed", got)
	}
	if out := appliedOf(t, rec.Body.Bytes()); out.Discovered == nil {
		t.Error("discovered is null; want an empty list")
	}
}

func TestARefusedApplyAsksNoServer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.authz.holds["agent:write"] = false

	rec := w.apply(t, supportTeam())
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("apply: %d %s, want 422", rec.Code, rec.Body)
	}
	if got := w.refresh.names(); len(got) != 0 {
		t.Errorf("asked %v for a plan that was refused", got)
	}
}

func TestAnApplyThatFailsAsksNoServer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.failOn = "delegates"

	if rec := w.apply(t, supportTeam()); rec.Code == http.StatusOK {
		t.Fatalf("apply: %d, want a failure", rec.Code)
	}
	if got := w.refresh.names(); len(got) != 0 {
		t.Errorf("asked %v for servers that were rolled back", got)
	}
}

// All an apply's discovery shares one window: a server still not answering
// when it ends is said to be not discovered in time, and recorded nowhere,
// while the others answer as ever.
func TestTheApplysWindowEndsDiscoveryAndSaysSo(t *testing.T) {
	t.Parallel()
	rf := &fakeRefresher{tools: map[string][]string{"billing": {"refund"}}, hang: map[string]bool{"crm": true}}
	rows := []db.McpServer{{Name: "billing"}, {Name: "crm"}}

	got := discoverWritten(t.Context(), slog.New(slog.NewTextHandler(io.Discard, nil)), rf, rows, 200*time.Millisecond)
	if !slices.Equal(got[0].Tools, []string{"refund"}) || got[0].Error != "" {
		t.Errorf("billing = %+v, want its tools", got[0])
	}
	if got[1].Error != notInTime || len(got[1].Tools) != 0 {
		t.Errorf("crm = %+v, want not discovered in time", got[1])
	}
}

// discoverer answers as discovery does: err after delay, or err once ctx
// ends when hang is set, wrapped as a room start wraps its caller's end.
type discoverer struct {
	err  error
	hang bool
}

func (d discoverer) Discover(ctx context.Context, _ db.McpServer) ([]discovery.Tool, error) {
	if d.hang {
		<-ctx.Done()
		return nil, fmt.Errorf("%w: %w", discovery.ErrRoom, ctx.Err())
	}
	return nil, d.err
}

// failures counts what Refresh records against a server.
type failures struct {
	mu       sync.Mutex
	recorded []string
}

func (f *failures) RecordMCPServerDiscoveryFailure(_ context.Context, arg db.RecordMCPServerDiscoveryFailureParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recorded = append(f.recorded, arg.Error)
	return 1, nil
}

func (f *failures) InTx(context.Context, func(mcpservers.Queries) error) error {
	return errors.New("no tools are recorded here")
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// A server's own timeout, with the window still open, is the server's: said
// and recorded as the server not answering in time, never as the window
// ending.
func TestAServersOwnTimeoutIsNotTheWindowEnding(t *testing.T) {
	t.Parallel()
	store := &failures{}
	rf := mcpservers.NewRefresher(discard(), discoverer{err: fmt.Errorf("listing: %w", context.DeadlineExceeded)}, store)

	got := discoverWritten(t.Context(), discard(), rf, []db.McpServer{{Name: "crm"}}, time.Minute)

	const want = "the server did not answer in time"
	if got[0].Error != want {
		t.Errorf("crm = %+v, want %q", got[0], want)
	}
	if !slices.Equal(store.recorded, []string{want}) {
		t.Errorf("recorded %q, want the server's own failure", store.recorded)
	}
}

// The window ending during a room start, through the real Refresher, is
// said as not in time and recorded nowhere: nothing was learned of the
// server.
func TestTheWindowEndingRecordsNothingAgainstTheServer(t *testing.T) {
	t.Parallel()
	store := &failures{}
	rf := mcpservers.NewRefresher(discard(), discoverer{hang: true}, store)

	got := discoverWritten(t.Context(), discard(), rf, []db.McpServer{{Name: "crm"}}, 100*time.Millisecond)

	if got[0].Error != notInTime {
		t.Errorf("crm = %+v, want not discovered in time", got[0])
	}
	if len(store.recorded) != 0 {
		t.Errorf("recorded %q against a server the window ended on", store.recorded)
	}
}

// A server that waited for its turn until the window ended is not asked at
// all: it is said as not in time with no Refresh begun on a dead window.
func TestAServerQueuedPastTheWindowIsNotAsked(t *testing.T) {
	t.Parallel()
	names := []string{"a", "b", "c", "d", "e", "f"}
	rf := &fakeRefresher{hang: map[string]bool{}}
	rows := make([]db.McpServer, len(names))
	for i, n := range names {
		rf.hang[n] = true
		rows[i] = db.McpServer{Name: n}
	}

	got := discoverWritten(t.Context(), discard(), rf, rows, 100*time.Millisecond)

	if n := rf.asked.Load(); n != discoverAtOnce {
		t.Errorf("%d servers asked, want the %d in flight when the window ended", n, discoverAtOnce)
	}
	for _, d := range got {
		if d.Error != notInTime || d.Tools == nil {
			t.Errorf("%s = %+v, want not discovered in time and an empty list", d.Server, d)
		}
	}
}

// The answer is written within the apply's window and its write budget,
// which oa's cli.SlowTimeout of 5 minutes must outlast.
func TestAnApplysAnswerComesBeforeOaGivesUp(t *testing.T) {
	t.Parallel()
	const slowTimeout = 5 * time.Minute // oa's cli.SlowTimeout
	if longest := applyWindow + api.WriteBudget; longest >= slowTimeout {
		t.Errorf("an apply may take %s, and oa gives up at %s", longest, slowTimeout)
	}
}

// oa reads these reasons: one ending in again is told to discover the
// server again with nothing to fix, and notInTime is printed as "not
// discovered in time". Rewording them changes what oa says.
func TestTheReasonsOaReadsAreFixed(t *testing.T) {
	t.Parallel()
	if notInTime != "it was not discovered in time; discover it again" {
		t.Errorf("notInTime = %q; oa matches the old text", notInTime)
	}
	for _, err := range []error{mcpservers.ErrChanged, errors.New("the brain's own")} {
		rf := &fakeRefresher{errs: map[string]error{"crm": err}}
		got := discoverWritten(t.Context(), discard(), rf, []db.McpServer{{Name: "crm"}}, time.Minute)
		if !strings.HasSuffix(got[0].Error, "; discover it again") {
			t.Errorf("%v: %q does not end as oa reads it", err, got[0].Error)
		}
	}
}
