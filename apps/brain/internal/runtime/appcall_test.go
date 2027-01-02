package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/testhttp"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// appFixture is a conversation whose run showed an app of a charts server:
// its person, the app's ref, and a caller for its calls.
type appFixture struct {
	store   *store.Store
	raw     *pgx.Conn
	team    uuid.UUID
	session uuid.UUID
	run     uuid.UUID
	seq     int32
	server  uuid.UUID
	person  uuid.UUID
	caller  *AppCaller
}

func newAppFixture(t *testing.T, url string) *appFixture {
	t.Helper()

	s, raw, _ := liveSchema(t)
	f := &appFixture{store: s, raw: raw}
	team, err := s.CreateTeam(t.Context(), "platform")
	if err != nil {
		t.Fatal(err)
	}
	f.team = team.ID
	// A new team asks about every write; these cases are about the app's
	// own yes, and the team's rules are turned back on where they are.
	f.exec(t, `UPDATE team_settings SET approval_mode = 'off' WHERE team_id = $1`, f.team)
	f.scan(t, `INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, &f.person, uuid.NewString())
	f.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`, f.team, f.person)
	f.scan(t, `INSERT INTO sessions (team_id, kind, user_id) VALUES ($1, 'direct', $2) RETURNING id`, &f.session, f.team, f.person)
	var agent uuid.UUID
	f.scan(t, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'charts', 'test/model', 1024, 'react', 10) RETURNING id`, &agent, f.team)
	run, err := s.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), TeamID: f.team, SessionID: f.session, AgentID: agent, Input: runInput,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.run = run.ID
	f.scan(t, `INSERT INTO mcp_servers (team_id, name, url, apps) VALUES ($1, 'charts', $2, true) RETURNING id`, &f.server, f.team, url)
	f.exec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, 'chart'), ($1, $2, 'broken')`, f.server, f.team)
	f.exec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name, ui_visibility) VALUES ($1, $2, 'model_only', '{model}')`, f.server, f.team)
	f.seq = f.showApp(t, f.run)
	f.caller = NewAppCaller(s, &fakeClients{client: testhttp.IsolatedClient(t)}, quietLogger())
	return f
}

func (f *appFixture) scan(t *testing.T, sql string, into any, args ...any) {
	t.Helper()
	if err := f.raw.QueryRow(t.Context(), sql, args...).Scan(into); err != nil {
		t.Fatalf("%s: %v", strings.Fields(sql)[2], err)
	}
}

func (f *appFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.raw.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// showApp writes the app event a run's call would have.
func (f *appFixture) showApp(t *testing.T, run uuid.UUID) int32 {
	t.Helper()
	payload, _ := json.Marshal(AppEvent{App: stream.App{Server: "charts", Tool: "chart", Page: strings.Repeat("a", 64)}, ServerID: f.server})
	var seq int32
	err := f.store.InTx(t.Context(), func(q *db.Queries) error {
		if _, err := q.LockRunSession(t.Context(), run); err != nil {
			return err
		}
		var err error
		seq, err = q.AppendBrainRunEvent(t.Context(), db.AppendBrainRunEventParams{RunID: run, Kind: "app", Payload: payload})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

// testCallTime bounds every call a test makes, so one that never ends
// fails its test rather than hangs it.
const testCallTime = 30 * time.Second

// request is a call of tool by the fixture's app, for its person.
func (f *appFixture) request(tool string, consent Consent) AppCall {
	return AppCall{
		TeamID: f.team, SessionID: f.session, RunID: f.run, Seq: f.seq, Ref: "ref", By: f.person,
		Tool: tool, Arguments: json.RawMessage(`{}`), Consent: consent,
	}
}

func (f *appFixture) call(t *testing.T, tool string, consent Consent) (json.RawMessage, error) {
	t.Helper()
	return callWithin(t, f.caller, f.request(tool, consent))
}

// callWithin makes call through c, bounded by testCallTime.
func callWithin(t *testing.T, c *AppCaller, call AppCall) (json.RawMessage, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testCallTime)
	defer cancel()
	return c.Call(ctx, call)
}

// called is every app_called event of the run.
func (f *appFixture) called(t *testing.T) []stream.AppCalled {
	t.Helper()
	rows, err := f.raw.Query(t.Context(), `SELECT payload FROM run_events WHERE run_id = $1 AND kind = 'app_called' ORDER BY seq`, f.run)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []stream.AppCalled
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var e stream.AppCalled
		if err := json.Unmarshal(raw, &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

// The first call of a tool asks; a yes for once is that call alone, and the
// next asks again; a yes for the conversation is kept. Each call made is an
// app_called event, and a refusal is none.
func TestAnAppsFirstCallOfAToolAsks(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t, serveApp(t).url)

	if _, err := f.call(t, "chart", ""); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("first call: %v, want consent_required", err)
	}
	if got := f.called(t); len(got) != 0 {
		t.Fatalf("a refused call was recorded: %+v", got)
	}
	raw, err := f.call(t, "chart", ConsentOnce)
	if err != nil || !strings.Contains(string(raw), "chart ran") || !strings.Contains(string(raw), `"rows":3`) {
		t.Fatalf("once: %s, %v; want the answer as sent", raw, err)
	}
	if _, err := f.call(t, "chart", ""); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("after once: %v, want consent_required again", err)
	}
	if _, err := f.call(t, "chart", ConsentConversation); err != nil {
		t.Fatalf("conversation: %v", err)
	}
	if _, err := f.call(t, "chart", ""); err != nil {
		t.Fatalf("after a yes for the conversation: %v, want the call made", err)
	}
	got := f.called(t)
	if len(got) != 3 {
		t.Fatalf("recorded %d calls, want 3", len(got))
	}
	if want := (stream.AppCalled{App: "ref", Tool: "chart", By: f.person.String(), Status: stream.AppDone}); got[0] != want {
		t.Errorf("recorded %+v, want %+v", got[0], want)
	}
}

// A yes is for this conversation alone.
func TestAYesIsKeptForItsConversationOnly(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t, serveApp(t).url)
	if _, err := f.call(t, "chart", ConsentConversation); err != nil {
		t.Fatal(err)
	}
	var other uuid.UUID
	f.scan(t, `INSERT INTO sessions (team_id, kind, user_id) VALUES ($1, 'direct', $2) RETURNING id`, &other, f.team, f.person)
	var agent uuid.UUID
	f.scan(t, `SELECT agent_id FROM runs WHERE id = $1`, &agent, f.run)
	run, err := f.store.CreateRun(t.Context(), db.CreateRunParams{ID: uuid.New(), TeamID: f.team, SessionID: other, AgentID: agent, Input: runInput})
	if err != nil {
		t.Fatal(err)
	}
	seq := f.showApp(t, run.ID)
	_, err = callWithin(t, f.caller, AppCall{
		TeamID: f.team, SessionID: other, RunID: run.ID, Seq: seq, Ref: "ref", By: f.person, Tool: "chart",
	})
	if !errors.Is(err, ErrConsentRequired) {
		t.Errorf("another conversation's call: %v, want consent_required", err)
	}
}

// What the page may not decide is refused before the server is asked: an
// app not in this conversation, a server whose apps are off or that is gone,
// a tool it does not offer to pages or does not have.
func TestAnAppsCallIsRefusedBeforeItsServerIsAsked(t *testing.T) {
	t.Parallel()
	srv := serveApp(t)
	for name, c := range map[string]struct {
		setup func(t *testing.T, f *appFixture, call *AppCall)
		want  error
	}{
		"another conversation's app": {func(t *testing.T, f *appFixture, c *AppCall) {
			f.scan(t, `INSERT INTO sessions (team_id, kind) VALUES ($1, 'group') RETURNING id`, &c.SessionID, f.team)
		}, ErrAppGone},
		"no such event": {func(_ *testing.T, _ *appFixture, c *AppCall) { c.Seq += 100 }, ErrAppGone},
		"its server deleted": {func(t *testing.T, f *appFixture, _ *AppCall) {
			f.exec(t, `DELETE FROM mcp_servers WHERE id = $1`, f.server)
		}, ErrAppGone},
		"apps turned off": {func(t *testing.T, f *appFixture, _ *AppCall) {
			f.exec(t, `UPDATE mcp_servers SET apps = false WHERE id = $1`, f.server)
		}, ErrAppsOff},
		"a tool for the model only": {func(_ *testing.T, _ *appFixture, c *AppCall) { c.Tool = "model_only" }, ErrNotForApps},
		"a tool it does not have":   {func(_ *testing.T, _ *appFixture, c *AppCall) { c.Tool = "delete_all" }, ErrNotForApps},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAppFixture(t, srv.url)
			call := AppCall{
				TeamID: f.team, SessionID: f.session, RunID: f.run, Seq: f.seq, Ref: "ref", By: f.person,
				Tool: "chart", Consent: ConsentConversation,
			}
			c.setup(t, f, &call)
			if _, err := callWithin(t, f.caller, call); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			var grants int
			f.scan(t, `SELECT count(*) FROM app_grants`, &grants)
			if got := f.called(t); len(got) != 0 || grants != 0 {
				t.Errorf("a refused call recorded %d calls and %d yeses, want none", len(got), grants)
			}
		})
	}
}

// The team's approval rules hold for an app's calls as for a run's: a deny
// is final, a rule that wants someone else cannot be met from a page, and a
// tool the rules ask about asks every time, its yes never kept.
func TestTheTeamsRulesHoldForAnAppsCalls(t *testing.T) {
	t.Parallel()
	srv := serveApp(t)
	rule := func(mode string, other bool) func(t *testing.T, f *appFixture) {
		return func(t *testing.T, f *appFixture) {
			f.exec(t, `UPDATE team_settings SET approval_mode = 'writes' WHERE team_id = $1`, f.team)
			f.exec(t, `INSERT INTO approval_rules (team_id, target_kind, target, mode, require_other)
				VALUES ($1, 'tool', 'charts__chart', $2, $3)`, f.team, mode, other)
		}
	}
	t.Run("denied", func(t *testing.T) {
		f := newAppFixture(t, srv.url)
		rule("deny", false)(t, f)
		if _, err := f.call(t, "chart", ConsentConversation); !errors.Is(err, ErrAppDenied) {
			t.Errorf("err = %v, want denied", err)
		}
	})
	t.Run("someone else approves", func(t *testing.T) {
		f := newAppFixture(t, srv.url)
		rule("ask", true)(t, f)
		if _, err := f.call(t, "chart", ConsentConversation); !errors.Is(err, ErrAppNeedsOther) {
			t.Errorf("err = %v, want needs another", err)
		}
	})
	for name, setup := range map[string]func(t *testing.T, f *appFixture){
		"a rule that asks": rule("ask", false),
		// A new team's mode: a tool with no hints is a write, asked about.
		"a write, as a new team asks": func(t *testing.T, f *appFixture) {
			f.exec(t, `UPDATE team_settings SET approval_mode = 'writes' WHERE team_id = $1`, f.team)
		},
	} {
		t.Run(name, func(t *testing.T) { askedEveryTime(t, srv, setup) })
	}
	t.Run("a read the team believes", func(t *testing.T) {
		f := newAppFixture(t, srv.url)
		f.exec(t, `UPDATE team_settings SET approval_mode = 'writes' WHERE team_id = $1`, f.team)
		f.exec(t, `UPDATE mcp_servers SET trust_hints = true WHERE id = $1`, f.server)
		f.exec(t, `UPDATE mcp_tools SET annotations = '{"readOnlyHint":true}' WHERE mcp_server_id = $1 AND name = 'chart'`, f.server)
		if _, err := f.call(t, "chart", ConsentConversation); err != nil {
			t.Fatal(err)
		}
		if _, err := f.call(t, "chart", ""); err != nil {
			t.Errorf("a read after a yes for the conversation: %v, want the call made", err)
		}
	})
}

func askedEveryTime(t *testing.T, srv *appServer, setup func(t *testing.T, f *appFixture)) {
	t.Helper()
	f := newAppFixture(t, srv.url)
	setup(t, f)
	if _, err := f.call(t, "chart", ConsentConversation); err != nil {
		t.Fatalf("with a yes: %v", err)
	}
	if _, err := f.call(t, "chart", ""); !errors.Is(err, ErrConsentRequired) {
		t.Errorf("after a yes for the conversation: %v, want asked again", err)
	}
	var grants int
	f.scan(t, `SELECT count(*) FROM app_grants`, &grants)
	if grants != 0 {
		t.Errorf("kept %d yeses for a tool the rules ask about", grants)
	}
}

// A tool's own error is the server's answer, handed to the page; a server
// that does not answer is a failed call, recorded as one.
func TestAnAppsCallIsRecordedHoweverItWent(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t, serveApp(t).url)
	raw, err := f.call(t, "broken", ConsentOnce)
	if err != nil || !strings.Contains(string(raw), `"isError":true`) {
		t.Fatalf("a tool's own error: %s, %v; want it handed back", raw, err)
	}
	f.exec(t, `UPDATE mcp_servers SET url = $2 WHERE id = $1`, f.server, unreachable(t))
	// unreachable accepts and never answers: the connection's own wait.
	f.caller.dial.timeout = 200 * time.Millisecond
	if _, err := f.call(t, "chart", ConsentOnce); !errors.Is(err, ErrAppCallFailed) {
		t.Fatalf("an unreachable server: %v, want a failed call", err)
	}
	got := f.called(t)
	if len(got) != 2 || got[0].Status != stream.AppDone || got[1].Status != stream.AppFailed {
		t.Errorf("recorded %+v, want done then failed", got)
	}
}

// stalledClients reach no server until the call is given up: a command
// server whose room never starts.
type stalledClients struct{}

func (stalledClients) Reach(ctx context.Context, _ db.McpServer) (string, *http.Client, error) {
	<-ctx.Done()
	return "", nil, ctx.Err()
}

// Reaching a server is held to the call's window with the rest, so a room
// that never starts ends the call while its answer is still held open.
func TestAnAppsCallIsHeldToItsWindowWhileItsServerIsReached(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t, serveApp(t).url)
	f.caller.dial.mcp = stalledClients{}
	f.caller.window = 200 * time.Millisecond
	began := time.Now()
	_, err := f.call(t, "chart", ConsentOnce)
	if !errors.Is(err, ErrAppCallFailed) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%v, want a failed call past its window", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("took %v, want about the window", took)
	}
	if n := f.caller.pace.inProgress(f.session); n != 0 {
		t.Errorf("%d calls still in progress, want the place given back", n)
	}
	if got := f.called(t); len(got) != 1 || got[0].Status != stream.AppFailed {
		t.Errorf("recorded %+v, want one failed call", got)
	}
}

// slowClients reach each server after delay: a command server whose room
// starts slowly.
type slowClients struct {
	next  MCPClients
	delay time.Duration
}

func (s slowClients) Reach(ctx context.Context, srv db.McpServer) (string, *http.Client, error) {
	select {
	case <-ctx.Done():
		return "", nil, ctx.Err()
	case <-time.After(s.delay):
	}
	return s.next.Reach(ctx, srv)
}

// A server reached slowly, within the window, is called as any other.
func TestAnAppsCallToAServerReachedSlowlyIsMade(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t, serveApp(t).url)
	f.caller.dial.mcp = slowClients{next: f.caller.dial.mcp, delay: 20 * time.Millisecond}
	f.caller.window = 10 * time.Second
	if _, err := f.call(t, "chart", ConsentOnce); err != nil {
		t.Fatalf("%v, want the call made", err)
	}
	if got := f.called(t); len(got) != 1 || got[0].Status != stream.AppDone {
		t.Errorf("recorded %+v, want one done call", got)
	}
}

// stalledRecord is the brain's store with a database that does not finish
// a transaction until it is given up, or stallFor passes, so a record never
// given up fails its test rather than hangs it. It counts the transactions
// begun.
type stalledRecord struct {
	*store.Store
	begun *atomic.Int32
}

const stallFor = 10 * time.Second

func (s stalledRecord) InTx(ctx context.Context, _ func(*db.Queries) error) error {
	s.begun.Add(1)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(stallFor):
		return errors.New("the transaction was never given up")
	}
}

// A record that does not finish is given up within its time, and logged;
// the call is answered all the same, its server's answer or its failure.
func TestAnAppsCallIsAnsweredThoughItsRecordStalls(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		server func(t *testing.T) string
		failed bool
	}{
		{"answered", func(t *testing.T) string { return serveApp(t).url }, false},
		{"not answered", unreachable, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newAppFixture(t, c.server(t))
			var log bytes.Buffer
			begun := &atomic.Int32{}
			caller := NewAppCaller(stalledRecord{f.store, begun}, &fakeClients{client: testhttp.IsolatedClient(t)}, slog.New(slog.NewTextHandler(&log, nil)))
			caller.recordTime = 200 * time.Millisecond
			caller.dial.timeout = 200 * time.Millisecond
			began := time.Now()
			raw, err := callWithin(t, caller, f.request("chart", ConsentOnce))
			if c.failed != errors.Is(err, ErrAppCallFailed) || (!c.failed && (err != nil || len(raw) == 0)) {
				t.Fatalf("%s, %v; want failed %v", raw, err, c.failed)
			}
			if took := time.Since(began); took > stallFor/2 {
				t.Errorf("took %v, want about the call and the record's time", took)
			}
			if n := begun.Load(); n != 1 {
				t.Errorf("began %d records, want 1", n)
			}
			if !strings.Contains(log.String(), "made but not recorded") || !strings.Contains(log.String(), "deadline exceeded") {
				t.Errorf("logged %q, want the record given up", log.String())
			}
		})
	}
}

// Reaching a server and calling its tool share the window: a slow start
// and a slow tool together end at the window, one failed call recorded.
func TestAnAppsSlowStartAndSlowToolEndAtTheWindow(t *testing.T) {
	t.Parallel()
	srv := serveApp(t)
	t.Cleanup(func() { close(srv.hold) })
	f := newAppFixture(t, srv.url)
	f.exec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, 'slow')`, f.server, f.team)
	f.caller.dial.mcp = slowClients{next: f.caller.dial.mcp, delay: 100 * time.Millisecond}
	// Wide enough that a busy machine reaches the tool within it.
	const window = 2 * time.Second
	f.caller.window = window
	began := time.Now()
	_, err := f.call(t, "slow", ConsentOnce)
	if !errors.Is(err, ErrAppCallFailed) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%v, want a failed call past its window", err)
	}
	if took := time.Since(began); took < window || took > 3*window {
		t.Errorf("took %v, want about the window", took)
	}
	if got := f.called(t); len(got) != 1 || got[0].Status != stream.AppFailed {
		t.Errorf("recorded %+v, want one failed call", got)
	}
}

// The window is what the spec tells clients: 5 minutes 30 seconds.
func TestTheWindowIsWhatTheSpecSays(t *testing.T) {
	t.Parallel()
	if got := AppCallWindow.String(); got != "5m30s" {
		t.Errorf("the window is %s, the spec says 5m30s", got)
	}
	if w := NewAppCaller(nil, nil, quietLogger()).Window(); w != AppCallWindow {
		t.Errorf("a caller's window is %v, want %v", w, AppCallWindow)
	}
}

// unrecorded is the brain's store with nothing it writes in a transaction
// committed.
type unrecorded struct{ *store.Store }

func (unrecorded) InTx(context.Context, func(*db.Queries) error) error {
	return errors.New("the database went read-only")
}

// A call made and not recorded is answered all the same, and the failure
// logged: told it failed, its person would make it twice.
func TestAnAppsCallMadeButNotRecordedIsAnswered(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t, serveApp(t).url)
	var log bytes.Buffer
	caller := NewAppCaller(unrecorded{f.store}, &fakeClients{client: testhttp.IsolatedClient(t)}, slog.New(slog.NewTextHandler(&log, nil)))

	raw, err := callWithin(t, caller, f.request("chart", ConsentOnce))
	if err != nil || !strings.Contains(string(raw), "chart ran") {
		t.Fatalf("answered %s, %v; want the server's answer", raw, err)
	}
	if !strings.Contains(log.String(), "made but not recorded") {
		t.Errorf("logged %q, want the failure", log.String())
	}
	if got := f.called(t); len(got) != 0 {
		t.Errorf("recorded %+v", got)
	}
}

// A conversation past its pace is refused before anything is read, its
// server asked or a yes kept, and told how long to wait; another
// conversation is not held by it.
func TestAnAppsCallsPastTheirPaceAreRefusedFirst(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t, serveApp(t).url)
	now := time.Now()
	f.caller.pace = newPaces(func() time.Time { return now })
	for range appCallBurst {
		done, _ := f.caller.pace.take(f.session)
		if done == nil {
			t.Fatal("refused within the burst")
		}
		done()
	}
	_, err := f.call(t, "chart", ConsentConversation)
	var busy *AppBusyError
	if !errors.As(err, &busy) || busy.Wait <= 0 || busy.Wait > appCallEvery {
		t.Fatalf("past the pace: %v, want to wait up to %v", err, appCallEvery)
	}
	// A ref naming no app is still refused for its pace: nothing was read.
	if _, err := callWithin(t, f.caller, AppCall{TeamID: f.team, SessionID: f.session, RunID: uuid.New(), Seq: 1, By: f.person, Tool: "chart"}); !errors.As(err, &busy) {
		t.Errorf("an unknown app past the pace: %v, want refused for its pace", err)
	}
	if got := f.called(t); len(got) != 0 {
		t.Errorf("recorded %+v", got)
	}
	var grants int
	f.scan(t, `SELECT count(*) FROM app_grants WHERE session_id = $1`, &grants, f.session)
	if grants != 0 {
		t.Errorf("kept %d yeses past the pace", grants)
	}
	if done, _ := f.caller.pace.take(uuid.New()); done == nil {
		t.Error("another conversation was refused")
	}
	now = now.Add(appCallEvery)
	if _, err := f.call(t, "chart", ConsentOnce); err != nil {
		t.Errorf("a second later: %v, want the call made", err)
	}
}

// A conversation has appCallsInProgress calls in progress at most, whatever
// its pace; one ending makes room.
func TestAnAppsCallsInProgressAreBounded(t *testing.T) {
	t.Parallel()
	p := newPaces(time.Now)
	session := uuid.New()
	var ends []func()
	for range appCallsInProgress {
		done, _ := p.take(session)
		if done == nil {
			t.Fatal("refused within the bound")
		}
		ends = append(ends, done)
	}
	done, busy := p.take(session)
	if done != nil || busy == nil || busy.Wait != appCallEvery || !busy.InProgress {
		t.Fatalf("one more in progress: taken %v, refused %+v; want refused as in progress for %v", done != nil, busy, appCallEvery)
	}
	ends[0]()
	if done, _ := p.take(session); done == nil {
		t.Error("refused once a call had ended")
	}
}

// A conversation's fifth call while four are in progress on a slow server
// is refused, told to wait a second, and reads nothing; once they end, it
// is made.
func TestAnAppsFifthCallInProgressIsRefused(t *testing.T) {
	t.Parallel()
	srv := serveApp(t)
	f := newAppFixture(t, srv.url)
	f.exec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, 'slow')`, f.server, f.team)
	var wg sync.WaitGroup
	for range appCallsInProgress {
		wg.Go(func() {
			if _, err := f.call(t, "slow", ConsentOnce); err != nil {
				t.Errorf("a slow call: %v", err)
			}
		})
	}
	waitFor(t, func() bool { return f.caller.pace.inProgress(f.session) == appCallsInProgress })

	_, err := f.call(t, "chart", ConsentConversation)
	var busy *AppBusyError
	if !errors.As(err, &busy) || busy.Wait != appCallEvery {
		t.Fatalf("a fifth call: %v, want told to wait %v", err, appCallEvery)
	}
	var grants int
	f.scan(t, `SELECT count(*) FROM app_grants WHERE session_id = $1`, &grants, f.session)
	if grants != 0 {
		t.Errorf("kept a yes for a refused call")
	}
	close(srv.hold)
	wg.Wait()
	if n := f.caller.pace.inProgress(f.session); n != 0 {
		t.Errorf("%d calls still in progress after all ended", n)
	}
	if _, err := f.call(t, "chart", ConsentOnce); err != nil {
		t.Errorf("once they ended: %v", err)
	}
}

// Every way a call ends gives its place back: refused, asked, failed, made.
func TestAnAppsCallGivesItsPlaceBackHoweverItEnds(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t, serveApp(t).url)
	for _, c := range []struct {
		name string
		call func() error
		want error
	}{
		{"gone", func() error {
			_, err := callWithin(t, f.caller, AppCall{TeamID: f.team, SessionID: f.session, RunID: uuid.New(), Seq: 1, By: f.person, Tool: "chart"})
			return err
		}, ErrAppGone},
		{"asked", func() error { _, err := f.call(t, "chart", ""); return err }, ErrConsentRequired},
		{"not for apps", func() error { _, err := f.call(t, "model_only", ConsentOnce); return err }, ErrNotForApps},
		{"made", func() error { _, err := f.call(t, "chart", ConsentOnce); return err }, nil},
	} {
		if err := c.call(); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if n := f.caller.pace.inProgress(f.session); n != 0 {
			t.Errorf("%s: %d calls left in progress", c.name, n)
		}
	}
	f.exec(t, `UPDATE mcp_servers SET url = $2 WHERE id = $1`, f.server, unreachable(t))
	f.caller.dial.timeout = 200 * time.Millisecond
	if _, err := f.call(t, "chart", ConsentOnce); !errors.Is(err, ErrAppCallFailed) {
		t.Fatalf("an unreachable server: %v", err)
	}
	if n := f.caller.pace.inProgress(f.session); n != 0 {
		t.Errorf("failed: %d calls left in progress", n)
	}
}

// An app whose event names another team's server is gone: the call never
// reaches it, and nothing is recorded. The schema keeps a server in its
// team, so only an event could name one elsewhere.
func TestAnAppNamingAnotherTeamsServerIsGone(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t, serveApp(t).url)
	other, err := f.store.CreateTeam(t.Context(), "elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	var theirs uuid.UUID
	f.scan(t, `INSERT INTO mcp_servers (team_id, name, url, apps) VALUES ($1, 'charts', 'https://charts.example/mcp', true) RETURNING id`, &theirs, other.ID)
	f.exec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, 'chart')`, theirs, other.ID)
	f.exec(t, `UPDATE run_events SET payload = jsonb_set(payload, '{server_id}', to_jsonb($3::text)) WHERE run_id = $1 AND seq = $2`,
		f.run, f.seq, theirs.String())
	if _, err := f.call(t, "chart", ConsentOnce); !errors.Is(err, ErrAppGone) {
		t.Fatalf("%v, want ErrAppGone", err)
	}
	if got := f.called(t); len(got) != 0 {
		t.Errorf("recorded %+v", got)
	}
}

// Many calls of one conversation at once never have more than
// appCallsInProgress in progress, and all end at none.
func TestAConversationsPaceHoldsUnderManyCallsAtOnce(t *testing.T) {
	t.Parallel()
	p := newPaces(time.Now)
	session := uuid.New()
	var most, now atomic.Int32
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			done, _ := p.take(session)
			if done == nil {
				return
			}
			n := now.Add(1)
			for {
				m := most.Load()
				if n <= m || most.CompareAndSwap(m, n) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			now.Add(-1)
			done()
		})
	}
	wg.Wait()
	if most.Load() > appCallsInProgress {
		t.Errorf("%d in progress at once, want %d at most", most.Load(), appCallsInProgress)
	}
	if n := p.inProgress(session); n != 0 {
		t.Errorf("%d left in progress", n)
	}
}

// A conversation's pace is forgotten once it is idle with nothing in
// progress and many are kept, looked over at most every paceSweep; one in
// use, or with a call in progress, is kept.
func TestAnIdleConversationsPaceIsForgotten(t *testing.T) {
	t.Parallel()
	now := time.Now()
	p := newPaces(func() time.Time { return now })
	used, open := uuid.New(), uuid.New()
	take := func(id uuid.UUID) func() {
		done, _ := p.take(id)
		if done == nil {
			t.Fatalf("refused %s", id)
		}
		return done
	}
	take(used)()
	_ = take(open) // never ends
	for range paceKept {
		take(uuid.New())()
	}
	now = now.Add(paceIdle / 2)
	take(used)()
	now = now.Add(paceIdle/2 + time.Second)
	take(uuid.New())()
	if len(p.bySession) != 3 {
		t.Errorf("kept %d paces, want the used, the open and the newest", len(p.bySession))
	}
	if _, ok := p.bySession[open]; !ok {
		t.Error("forgot a conversation with a call in progress")
	}
	// Within paceSweep of the last look, nothing is looked over, however
	// idle: here every pace is made long idle just after one.
	for range paceKept {
		take(uuid.New())()
	}
	now = now.Add(paceSweep / 2)
	for _, q := range p.bySession {
		q.used = now.Add(-2 * paceIdle)
	}
	kept := len(p.bySession)
	take(uuid.New())()
	if len(p.bySession) != kept+1 {
		t.Errorf("kept %d paces, want all %d until the next look", len(p.bySession), kept+1)
	}
	now = now.Add(paceSweep)
	take(uuid.New())()
	if len(p.bySession) != 3 {
		t.Errorf("kept %d paces after the look, want the open one, the one taken at the last look and the newest", len(p.bySession))
	}
}

// A call the server did not answer, and could not be recorded, is still the
// server's failure, and the record's is logged.
func TestAnAppsFailedCallNotRecordedIsAFailedCall(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t, unreachable(t))
	var log bytes.Buffer
	caller := NewAppCaller(unrecorded{f.store}, &fakeClients{client: testhttp.IsolatedClient(t)}, slog.New(slog.NewTextHandler(&log, nil)))
	caller.dial.timeout = 200 * time.Millisecond
	_, err := callWithin(t, caller, f.request("chart", ConsentOnce))
	if !errors.Is(err, ErrAppCallFailed) {
		t.Fatalf("%v, want a failed call", err)
	}
	if !strings.Contains(log.String(), "made but not recorded") {
		t.Errorf("logged %q, want the record's failure", log.String())
	}
}

// An app's call reads its answer as a run's does: a large one waits for
// the API's one slot, so one held elsewhere holds the call to its timeout.
func TestAnAppsLargeAnswerWaitsForTheSlot(t *testing.T) {
	t.Parallel()
	f := newAppFixture(t, serveApp(t).url)
	f.exec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, 'big')`, f.server, f.team)
	f.caller.callTimeout = time.Second
	f.caller.dial.large <- struct{}{}
	if _, err := f.call(t, "big", ConsentOnce); !errors.Is(err, ErrAppCallFailed) {
		t.Fatalf("with the slot held: %v, want the call to time out", err)
	}
	<-f.caller.dial.large
	f.caller.callTimeout = toolCallTimeout
	if raw, err := f.call(t, "big", ConsentOnce); err != nil || len(raw) <= largeAnswer {
		t.Errorf("with the slot free: %d bytes, %v; want the whole answer", len(raw), err)
	}
}

// The brain's store is what the caller is given in cmd/brain.
var _ AppCallStore = (*store.Store)(nil)

// inProgress is how many of session's calls are in progress.
func (p *paces) inProgress(session uuid.UUID) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if q, ok := p.bySession[session]; ok {
		return q.calls
	}
	return 0
}

// waitFor polls cond until it holds, or fails the test after 10 seconds.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("waited 10 s and it never held")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// An app's button is the person's who pressed it: one whose role may not use
// the tool is refused, with a yes or without, and nothing is called.
func TestAnAppsCallIsOfWhatItsPersonMayUse(t *testing.T) {
	srv := serveApp(t)
	f := newAppFixture(t, srv.url)
	f.exec(t, `UPDATE team_members SET role = 'guest' WHERE user_id = $1`, f.person)
	for _, consent := range []Consent{"", ConsentOnce, ConsentConversation} {
		if _, err := f.call(t, "chart", consent); !errors.Is(err, ErrAppNotTheirs) {
			t.Errorf("a guest's call with %q: %v, want refused as not theirs", consent, err)
		}
	}
	if got := f.called(t); len(got) != 0 {
		t.Errorf("it was called: %+v", got)
	}
	f.exec(t, `INSERT INTO mcp_tool_access VALUES ($1, 'chart', 'everyone')`, f.server)
	if _, err := f.call(t, "chart", ConsentOnce); err != nil {
		t.Errorf("a tool everyone can use: %v", err)
	}
}
