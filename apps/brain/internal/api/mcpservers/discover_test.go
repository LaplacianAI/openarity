package mcpservers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/access"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/discovery"
	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func discovered(names ...string) []discovery.Tool {
	out := make([]discovery.Tool, len(names))
	for i, n := range names {
		out[i] = discovery.Tool{Name: n, Description: "Does " + n, InputSchema: json.RawMessage(`{"type":"object"}`)}
	}
	return out
}

func storedNames(s *fakeStore, id uuid.UUID) []string {
	var out []string
	for _, t := range s.tools[id] {
		out = append(out, t.Name)
	}
	slices.Sort(out)
	return out
}

func discoverWith(t *testing.T, s *fakeStore, d *fakeDiscoverer, row db.McpServer) (int, string) {
	t.Helper()

	d.store = s
	rec := callWith(t, s, d, discardLogger(), &fakeAuthz{allowed: true}, memberOf(row.TeamID), http.MethodPost, discoverOf(row.TeamID, row.ID), nil)
	return rec.Code, rec.Body.String()
}

// One discovery adds what is new, rewrites what changed and removes what the
// server no longer offers — and the reply is what was found.
func TestDiscoveryAddsChangesAndRemovesTools(t *testing.T) {
	t.Parallel()

	row := aURLServer(uuid.New(), "github")
	s := newFakeStore(row)
	s.tools[row.ID] = []db.McpTool{
		{McpServerID: row.ID, Name: "search", Description: "old", InputSchema: []byte(`{"type":"object"}`)},
		{McpServerID: row.ID, Name: "retired", Description: "gone", InputSchema: []byte(`{"type":"object"}`)},
	}

	code, body := discoverWith(t, s, &fakeDiscoverer{tools: discovered("search", "create_issue")}, row)
	if code != http.StatusOK {
		t.Fatalf("status = %d (%s)", code, body)
	}

	if got, want := storedNames(s, row.ID), []string{"create_issue", "search"}; !slices.Equal(got, want) {
		t.Errorf("stored %v, want %v", got, want)
	}
	for _, tool := range s.tools[row.ID] {
		if tool.Name == "search" && tool.Description != "Does search" {
			t.Errorf("search's description is %q, want it rewritten", tool.Description)
		}
		if tool.TeamID != row.TeamID {
			t.Errorf("%s stored in team %s, want %s", tool.Name, tool.TeamID, row.TeamID)
		}
	}
	if s.servers[row.ID].DiscoveredAt == nil {
		t.Error("discovered_at was not set")
	}

	var got toolList
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("body: %v (%s)", err, body)
	}
	if len(got.Items) != 2 || got.Items[0].Name != "search" || got.Items[1].Name != "create_issue" ||
		string(got.Items[0].InputSchema) != `{"type":"object"}` {
		t.Errorf("reply = %+v, want the two tools in the order found", got.Items)
	}
}

// A server that now offers nothing loses every tool, and says so with [].
func TestDiscoveringNothingRemovesEverything(t *testing.T) {
	t.Parallel()

	row := aURLServer(uuid.New(), "github")
	s := newFakeStore(row)
	s.tools[row.ID] = []db.McpTool{{McpServerID: row.ID, Name: "search"}}

	code, body := discoverWith(t, s, &fakeDiscoverer{}, row)
	if code != http.StatusOK || body != "{\"items\":[]}\n" {
		t.Errorf("status %d, body %q; want 200 and []", code, body)
	}
	if len(s.tools[row.ID]) != 0 {
		t.Errorf("still stored %v", storedNames(s, row.ID))
	}
}

// Discovery is a network call of up to 15 seconds. It runs before the
// transaction opens, so no pooled connection is held while a server stalls.
func TestDiscoveryRunsOutsideTheTransaction(t *testing.T) {
	t.Parallel()

	row := aURLServer(uuid.New(), "github")
	s := newFakeStore(row)
	d := &fakeDiscoverer{tools: discovered("search")}
	discoverWith(t, s, d, row)

	if len(d.calls) != 1 {
		t.Fatalf("Discover was called %d times", len(d.calls))
	}
	if d.inTx {
		t.Error("Discover ran inside the transaction")
	}
	if d.calls[0].ID != row.ID || *d.calls[0].Url != *row.Url {
		t.Errorf("Discover was given %+v, want the stored row", d.calls[0])
	}
}

// Every failure of discovery leaves the tools exactly as they were: an agent
// granted this server keeps what it had.
func TestAFailedDiscoveryLeavesThePreviousTools(t *testing.T) {
	t.Parallel()

	for name, err := range map[string]error{
		"refused":    fmt.Errorf("connecting: %w: 10.0.0.5:443 is not an address discovery may reach", discovery.ErrRefused),
		"unusable":   fmt.Errorf("%w: search is offered twice", discovery.ErrUnusable),
		"timed out":  fmt.Errorf("connecting: %w", context.DeadlineExceeded),
		"no secret":  fmt.Errorf("reading the server's token: %w", secrets.ErrNotFound),
		"store down": fmt.Errorf("reading the server's token: %w", secrets.ErrUnavailable),
		"not MCP":    errors.New("connecting: unexpected status 404"),
		"command":    discovery.ErrCommandServer,
		"a room":     fmt.Errorf("%w: %w", discovery.ErrRoom, sandbox.ErrNotReady),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			row := aURLServer(uuid.New(), "github")
			s := newFakeStore(row)
			s.tools[row.ID] = []db.McpTool{{McpServerID: row.ID, Name: "kept"}}

			code, _ := discoverWith(t, s, &fakeDiscoverer{err: err}, row)
			if code == http.StatusOK {
				t.Fatal("a failed discovery answered 200")
			}
			if got := storedNames(s, row.ID); !slices.Equal(got, []string{"kept"}) {
				t.Errorf("tools are now %v, want [kept]", got)
			}
			if len(s.marked) != 0 || s.committed != 0 || s.servers[row.ID].DiscoveredAt != nil {
				t.Error("a failed discovery reached the transaction")
			}
		})
	}
}

// Each failure is answered by whose it is. The server's address and the
// brain's own errors never reach the body.
func TestEachDiscoveryFailureHasItsStatus(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		err  error
		code int
		says string
	}{
		"a refused address": {
			fmt.Errorf("connecting: Post \"https://vault.corp\": %w: 10.2.0.7:443 is not an address discovery may reach", discovery.ErrRefused),
			http.StatusUnprocessableEntity, "may not reach",
		},
		"unusable content":  {fmt.Errorf("%w: search is offered twice", discovery.ErrUnusable), http.StatusUnprocessableEntity, "search is offered twice"},
		"a missing secret":  {fmt.Errorf("reading the server's token: %w", secrets.ErrNotFound), http.StatusUnprocessableEntity, "auth_secret_ref"},
		"the deadline":      {fmt.Errorf("listing tools: %w", context.DeadlineExceeded), http.StatusGatewayTimeout, "in time"},
		"not an MCP server": {errors.New("connecting: broken pipe"), http.StatusBadGateway, "did not answer as an MCP server"},
		"the store is down": {fmt.Errorf("reading the server's token: %w", secrets.ErrUnavailable), http.StatusInternalServerError, "internal server error"},
		"a room that did not start": {
			fmt.Errorf("%w: %w: the room answered 503 from vault.corp", discovery.ErrRoom, sandbox.ErrNotReady),
			http.StatusGatewayTimeout, "sandbox room did not start in time",
		},
		"a room whose command exited": {
			fmt.Errorf("%w: making the room: %w", discovery.ErrRoom,
				&sandbox.ExitError{Exit: sandbox.Exit{Code: 1, Output: "No solution found for linkedin-api-mcp"}}),
			http.StatusBadGateway, "exited as it started (exit code 1). Its last output:\nNo solution found for linkedin-api-mcp",
		},
		"a sandbox still being prepared": {
			fmt.Errorf("%w: %w", discovery.ErrRoom, sandbox.ErrPreparing),
			http.StatusServiceUnavailable, "still being prepared",
		},
		"a room the provider refused": {
			fmt.Errorf("%w: making the room: %w", discovery.ErrRoom, sandbox.ErrRefused),
			http.StatusBadGateway, "check the sandbox in Settings",
		},
		"a room and a missing sandbox key": {
			fmt.Errorf("%w: reading the team's sandbox key: %w", discovery.ErrRoom, secrets.ErrNotFound),
			http.StatusBadGateway, "check the sandbox in Settings",
		},
		"a room and a secret store that is down": {
			fmt.Errorf("%w: reading the team's sandbox key: %w", discovery.ErrRoom, secrets.ErrUnavailable),
			http.StatusInternalServerError, "internal server error",
		},
		"deadline and refusal": {
			fmt.Errorf("%w: %w", context.DeadlineExceeded, discovery.ErrRefused), http.StatusGatewayTimeout, "in time",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			row := aURLServer(uuid.New(), "github")
			s := newFakeStore(row)
			code, body := discoverWith(t, s, &fakeDiscoverer{err: tc.err}, row)
			if code != tc.code || !strings.Contains(body, tc.says) {
				t.Errorf("status %d, body %q; want %d saying %q", code, body, tc.code, tc.says)
			}
			stored := s.servers[row.ID].LastDiscoveryError
			for _, leak := range []string{"10.2.0.7", "vault.corp", "broken pipe", "secret not found", "unavailable"} {
				if strings.Contains(body, leak) {
					t.Errorf("the reply leaks %q: %s", leak, body)
				}
				if stored != nil && strings.Contains(*stored, leak) {
					t.Errorf("the stored error leaks %q: %s", leak, *stored)
				}
			}

			// The brain's own failure is not the server's, so it is not
			// recorded; every other is, as the sentence the caller was given.
			if code == http.StatusInternalServerError {
				if len(s.failures) != 0 || stored != nil {
					t.Errorf("recorded %+v for the brain's own failure, want nothing", s.failures)
				}
				return
			}
			if stored == nil || *stored != strings.TrimSpace(body) {
				t.Errorf("stored %v, want the reply %q", stored, strings.TrimSpace(body))
			}
			if len(s.failures) != 1 || !s.failures[0].UpdatedAt.Equal(row.UpdatedAt) {
				t.Errorf("recorded %+v, want one write naming the version that was read", s.failures)
			}
		})
	}
}

// The detail a caller is not told is what an operator needs, so it goes to
// the log — the resolved address of a refusal most of all.
func TestARefusalIsLoggedWithTheDetailTheCallerIsNotGiven(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	row := aURLServer(uuid.New(), "github")
	s := newFakeStore(row)
	d := &fakeDiscoverer{store: s, err: fmt.Errorf("%w: 10.2.0.7:443 is not an address discovery may reach", discovery.ErrRefused)}
	callWith(t, s, d, logger, &fakeAuthz{allowed: true}, memberOf(row.TeamID), http.MethodPost, discoverOf(row.TeamID, row.ID), nil)

	if !strings.Contains(logs.String(), "10.2.0.7") || !strings.Contains(logs.String(), row.ID.String()) {
		t.Errorf("log = %s, want the address and the server", logs.String())
	}
}

// A server edited while discovery talked to the old one must not be marked
// discovered with the old one's tools. The versioned mark matches nothing, the
// transaction rolls back, and the caller is told to try again.
func TestAServerEditedDuringDiscoveryKeepsItsToolsAndIsAConflict(t *testing.T) {
	t.Parallel()

	row := aURLServer(uuid.New(), "github")
	s := newFakeStore(row)
	s.tools[row.ID] = []db.McpTool{{McpServerID: row.ID, Name: "kept"}}

	d := &fakeDiscoverer{tools: discovered("from_the_old_url"), during: func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		edited := s.servers[row.ID]
		elsewhere := "https://elsewhere.example.com"
		edited.Url, edited.UpdatedAt = &elsewhere, edited.UpdatedAt.Add(time.Millisecond)
		s.servers[row.ID] = edited
	}}

	code, body := discoverWith(t, s, d, row)
	if code != http.StatusConflict || !strings.Contains(body, "discover it again") {
		t.Errorf("status %d, body %q; want 409 asking to retry", code, body)
	}
	if got := storedNames(s, row.ID); !slices.Equal(got, []string{"kept"}) {
		t.Errorf("tools are now %v, want [kept]", got)
	}
	if s.servers[row.ID].DiscoveredAt != nil {
		t.Error("the edited server was marked discovered")
	}
	if len(s.marked) != 1 || !s.marked[0].UpdatedAt.Equal(row.UpdatedAt) {
		t.Errorf("marked %+v, want the version that was read", s.marked)
	}
}

// A write that fails part-way rolls the whole discovery back: no half list,
// no mark. It is ours, so a 500 that says nothing.
func TestAFailedWriteRecordsNothing(t *testing.T) {
	t.Parallel()

	for name, breakIt := range map[string]func(*fakeStore){
		"the mark":  func(s *fakeStore) { s.markErr = errAny },
		"an upsert": func(s *fakeStore) { s.upsertErr = errAny },
		"the prune": func(s *fakeStore) { s.pruneErr = errAny },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			row := aURLServer(uuid.New(), "github")
			s := newFakeStore(row)
			s.tools[row.ID] = []db.McpTool{{McpServerID: row.ID, Name: "kept"}}
			breakIt(s)

			code, body := discoverWith(t, s, &fakeDiscoverer{tools: discovered("new")}, row)
			if code != http.StatusInternalServerError || strings.Contains(body, "connection reset") {
				t.Errorf("status %d, body %q; want a 500 that leaks nothing", code, body)
			}
			if got := storedNames(s, row.ID); !slices.Equal(got, []string{"kept"}) || s.servers[row.ID].DiscoveredAt != nil {
				t.Errorf("tools %v, discovered_at %v; want nothing recorded", got, s.servers[row.ID].DiscoveredAt)
			}
		})
	}
}

// A command server whose team has no sandbox is never asked anything, so it
// is told to choose one in Settings, and nothing is recorded against it: it
// did not fail a discovery.
func TestACommandServerWithNoSandboxIsToldToChooseOneAndNotRecorded(t *testing.T) {
	t.Parallel()

	row := aCommandServer(uuid.New(), "fs")
	s := newFakeStore(row)
	code, body := discoverWith(t, s, &fakeDiscoverer{err: discovery.ErrCommandServer}, row)

	if code != http.StatusConflict || !strings.Contains(body, "choose one in Settings") {
		t.Errorf("status %d, body %q; want 409 telling the team to choose a sandbox", code, body)
	}
	if len(s.failures) != 0 || s.servers[row.ID].LastDiscoveryError != nil {
		t.Errorf("recorded %+v; a command server did not fail a discovery", s.failures)
	}
}

// Another team's server is not found, and discovery never runs: running it
// would dial an address this caller could not even read.
func TestAnotherTeamsServerCannotBeDiscovered(t *testing.T) {
	t.Parallel()

	theirs := aURLServer(uuid.New(), "github")
	mine := uuid.New()
	s := newFakeStore(theirs)
	d := &fakeDiscoverer{store: s, tools: discovered("x")}

	rec := callWith(t, s, d, discardLogger(), &fakeAuthz{allowed: true}, memberOf(mine), http.MethodPost, discoverOf(mine, theirs.ID), nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if len(d.calls) != 0 || s.wrote() {
		t.Error("another team's server was discovered")
	}
}

// The body is ignored rather than refused: discover takes no input, and a
// client sending {} should not have to learn that.
func TestDiscoverTakesNoBody(t *testing.T) {
	t.Parallel()

	row := aURLServer(uuid.New(), "github")
	s := newFakeStore(row)
	d := &fakeDiscoverer{store: s, tools: discovered("search")}
	rec := callWith(t, s, d, discardLogger(), &fakeAuthz{allowed: true}, memberOf(row.TeamID), http.MethodPost, discoverOf(row.TeamID, row.ID), "{}")

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d (%s)", rec.Code, rec.Body)
	}
}

// Recording the failure is bookkeeping. When it cannot be written the caller
// still hears what the server did, and the operator hears what the store did.
func TestAFailureThatCannotBeRecordedIsStillAnswered(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	row := aURLServer(uuid.New(), "github")
	s := newFakeStore(row)
	s.failErr = errors.New("connection reset")
	d := &fakeDiscoverer{store: s, err: fmt.Errorf("listing tools: %w", context.DeadlineExceeded)}
	rec := callWith(t, s, d, logger, &fakeAuthz{allowed: true}, memberOf(row.TeamID), http.MethodPost, discoverOf(row.TeamID, row.ID), nil)

	if rec.Code != http.StatusGatewayTimeout || !strings.Contains(rec.Body.String(), "in time") {
		t.Errorf("status %d, body %q; want the 504 the server earned", rec.Code, rec.Body.String())
	}
	if !strings.Contains(logs.String(), "connection reset") || !strings.Contains(logs.String(), row.ID.String()) {
		t.Errorf("log = %s, want the store's error and the server", logs.String())
	}
}

// A server edited while discovery talked to the old address keeps no error
// from it: the write names the version that was read, and matches nothing.
func TestAFailureOnAServerEditedDuringDiscoveryIsNotKept(t *testing.T) {
	t.Parallel()

	row := aURLServer(uuid.New(), "github")
	s := newFakeStore(row)
	d := &fakeDiscoverer{err: errors.New("connecting: broken pipe"), during: func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		edited := s.servers[row.ID]
		elsewhere := "https://elsewhere.example.com"
		edited.Url, edited.UpdatedAt = &elsewhere, edited.UpdatedAt.Add(time.Millisecond)
		s.servers[row.ID] = edited
	}}

	code, _ := discoverWith(t, s, d, row)
	if code != http.StatusBadGateway {
		t.Errorf("status %d, want 502: the caller still hears what the old address did", code)
	}
	if len(s.failures) != 1 || !s.failures[0].UpdatedAt.Equal(row.UpdatedAt) {
		t.Errorf("recorded %+v, want one write naming the version that was read", s.failures)
	}
	if got := s.servers[row.ID].LastDiscoveryError; got != nil {
		t.Errorf("the edited server carries %q from its old address", *got)
	}
}

// The last attempt is on the wire, null until there has been one.
func TestAServerShowsItsLastDiscoveryAttempt(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	failed := aURLServer(teamID, "github")
	msg, at := "the server did not answer in time", time.Date(2026, 11, 4, 9, 30, 0, 0, time.UTC)
	failed.LastDiscoveryError, failed.LastDiscoveryAt = &msg, &at
	never := aURLServer(teamID, "linear")
	s := newFakeStore(failed, never)

	rec := call(t, s, &fakeAuthz{}, memberOf(teamID), http.MethodGet, one(teamID, failed.ID), nil)
	got := decodeServer(t, rec)
	if got.LastDiscoveryError == nil || *got.LastDiscoveryError != msg || got.LastDiscoveryAt == nil || !got.LastDiscoveryAt.Equal(at) {
		t.Errorf("error %v at %v; want %q at %v", got.LastDiscoveryError, got.LastDiscoveryAt, msg, at)
	}

	rec = call(t, s, &fakeAuthz{}, memberOf(teamID), http.MethodGet, one(teamID, never.ID), nil)
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decoding: %v", err)
	}
	for _, k := range []string{"last_discovery_error", "last_discovery_at"} {
		if v, ok := raw[k]; !ok || v != nil {
			t.Errorf("%s = %v (present %v), want null and present", k, v, ok)
		}
	}
}

// A server that signs in and has no working sign-in was asked nothing: it is
// told to connect, and no failed discovery is recorded against it, so the
// list does not count it among the servers that failed.
func TestAServerNotSignedInIsToldToConnectAndNotMarkedFailed(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err  error
		says string
	}{
		"never connected": {fmt.Errorf("the MCP server: %w", discovery.ErrNotSignedIn), "nobody has connected it"},
		"signed out":      {fmt.Errorf("%w (revoked)", discovery.ErrNeedsSignIn), "reconnect it"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			row := aURLServer(uuid.New(), "gmail")
			row.AuthSecretRef, row.AuthKind = nil, "oauth"
			s := newFakeStore(row)

			code, body := discoverWith(t, s, &fakeDiscoverer{err: tc.err}, row)
			if code != http.StatusConflict || !strings.Contains(body, tc.says) {
				t.Errorf("status %d, body %q; want 409 saying %q", code, body, tc.says)
			}
			if len(s.failures) != 0 || s.servers[row.ID].LastDiscoveryError != nil {
				t.Errorf("recorded %+v; a server not signed in did not fail a discovery", s.failures)
			}
		})
	}
}

// A caller that gives up first leaves nothing recorded against the server:
// the room failing only because it was stopped is not the server's failure.
func TestADiscoveryTheCallerGivesUpOnRecordsNothingAgainstTheServer(t *testing.T) {
	t.Parallel()

	row := aURLServer(uuid.New(), "linkedin")
	s := newFakeStore(row)
	ctx, cancel := context.WithCancel(t.Context())
	d := &fakeDiscoverer{
		store:  s,
		during: cancel,
		err:    fmt.Errorf("%w: the server could not be run in its sandbox: %w", discovery.ErrRoom, context.Canceled),
	}
	var log bytes.Buffer
	rec := discoverCancelled(t, ctx, s, d, slog.New(slog.NewTextHandler(&log, nil)), row)

	if len(d.calls) != 1 {
		t.Fatalf("discovered %d times, want 1", len(d.calls))
	}
	if len(s.failures) != 0 {
		t.Errorf("recorded %+v against the server", s.failures)
	}
	if rec.Code != statusClientClosed || rec.Body.Len() != 0 {
		t.Errorf("replied %d %q; want %d with no body", rec.Code, rec.Body.String(), statusClientClosed)
	}
	if strings.Contains(log.String(), "level=ERROR") || strings.Contains(log.String(), "MCP server room failed") {
		t.Errorf("logged as a failure:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "level=INFO") || !strings.Contains(log.String(), "caller went away") || !strings.Contains(log.String(), row.ID.String()) {
		t.Errorf("log does not say, at info, that the caller left this server:\n%s", log.String())
	}
}

// A failure of the server's own that arrives after the caller left is still
// the server's, and is recorded on it.
func TestAServerFailureIsRecordedEvenWhenTheCallerHasLeft(t *testing.T) {
	t.Parallel()

	row := aURLServer(uuid.New(), "linkedin")
	s := newFakeStore(row)
	ctx, cancel := context.WithCancel(t.Context())
	d := &fakeDiscoverer{store: s, during: cancel, err: fmt.Errorf("%w: no tools listed", discovery.ErrUnusable)}
	discoverCancelled(t, ctx, s, d, discardLogger(), row)

	if len(s.failures) != 1 {
		t.Errorf("recorded %d failures, want the server's one", len(s.failures))
	}
}

// Through the Refresher alone, as blueprints and a sign-in call it.
func TestARefreshTheCallerGivesUpOnReturnsTheCallersError(t *testing.T) {
	t.Parallel()

	row := aURLServer(uuid.New(), "linkedin")
	s := newFakeStore(row)
	ctx, cancel := context.WithCancel(t.Context())
	d := &fakeDiscoverer{store: s, during: cancel, err: fmt.Errorf("%w: %w", discovery.ErrRoom, context.Canceled)}
	_, err := NewRefresher(discardLogger(), d, s).Refresh(ctx, row)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the caller's context.Canceled", err)
	}
	var f *Failure
	if errors.As(err, &f) {
		t.Errorf("a caller's cancellation became the server's failure: %v", err)
	}
	if len(s.failures) != 0 {
		t.Errorf("recorded %+v against the server", s.failures)
	}
}

// discoverCancelled asks the route to discover row under ctx, which the
// discoverer may end while it runs.
func discoverCancelled(t *testing.T, ctx context.Context, s *fakeStore, d *fakeDiscoverer, logger *slog.Logger, row db.McpServer) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	New(logger, s, d, &s.vault, Ending{Secrets: &s.vault, Revoker: &s.revoker}, access.NewGuard(discardLogger(), s, &fakeAuthz{allowed: true})).
		Register(mux, api.NewGuard(serverRoutes(t), &fakeAuthz{allowed: true}, liveTeams{}, discardLogger()))
	req := httptest.NewRequestWithContext(auth.WithUser(ctx, memberOf(row.TeamID)), http.MethodPost, discoverOf(row.TeamID, row.ID), http.NoBody)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// A tool's page and who may call it are stored as discovery read them: a
// tool with neither has neither, so a run is offered it as before.
func TestARefreshKeepsEachToolsPageAndVisibility(t *testing.T) {
	t.Parallel()

	row := aURLServer(uuid.New(), "charts")
	s := newFakeStore(row)
	d := &fakeDiscoverer{store: s, tools: []discovery.Tool{
		{Name: "view", InputSchema: []byte(`{"type":"object"}`), UI: &discovery.ToolUI{ResourceURI: "ui://charts/view"}},
		{Name: "refresh", InputSchema: []byte(`{"type":"object"}`), UI: &discovery.ToolUI{Visibility: []string{"app"}}},
		{Name: "plain", InputSchema: []byte(`{"type":"object"}`)},
	}}
	if _, err := NewRefresher(discardLogger(), d, s).Refresh(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	got := map[string]db.McpTool{}
	for _, tool := range s.tools[row.ID] {
		got[tool.Name] = tool
	}
	if v := got["view"]; v.UiResource == nil || *v.UiResource != "ui://charts/view" || v.UiVisibility != nil {
		t.Errorf("view kept %v %v, want its page, seen by both", v.UiResource, v.UiVisibility)
	}
	if r := got["refresh"]; r.UiResource != nil || !slices.Equal(r.UiVisibility, []string{"app"}) {
		t.Errorf("refresh kept %v %v, want no page, an app's alone", r.UiResource, r.UiVisibility)
	}
	if p := got["plain"]; p.UiResource != nil || p.UiVisibility != nil {
		t.Errorf("plain kept %v %v, want neither", p.UiResource, p.UiVisibility)
	}
}
