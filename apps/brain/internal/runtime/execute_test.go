package runtime

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/LaplacianAI/openarity/apps/brain/internal/graph"
	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/runpanic"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/testhttp"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/models/openaicompat"
	"github.com/LaplacianAI/openarity/sdk/agent/stores/postgres"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// --- a scripted model ---

// turn is one answer the scripted model gives, in order.
type turn struct {
	resp agent.Response
	err  error
	// block waits for the run's context to end, as a model call in flight
	// does when the run is stopped under it.
	block bool
	// delay holds the answer back, so a run lasts long enough to heartbeat.
	delay time.Duration
	// release, when set, holds the answer back until it is closed.
	release chan struct{}
	// panic, when set, is raised in place of the answer, after release and
	// with no lock held.
	panic any
}

type scripted struct {
	mu     sync.Mutex
	turns  []turn
	calls  []agent.Request
	called chan struct{}
	// onCall, when set, runs as each request is taken, before it is
	// answered. It runs under mu, so it must not block.
	onCall func()
}

func newScripted(turns ...turn) *scripted {
	return &scripted{turns: turns, called: make(chan struct{}, 16)}
}

func (m *scripted) Complete(ctx context.Context, req agent.Request) (agent.Response, error) {
	m.mu.Lock()
	m.calls = append(m.calls, req)
	if m.onCall != nil {
		m.onCall()
	}
	if len(m.turns) == 0 {
		m.mu.Unlock()
		return agent.Response{}, errors.New("the run asked for more turns than the script has")
	}
	t := m.turns[0]
	m.turns = m.turns[1:]
	m.mu.Unlock()

	select {
	case m.called <- struct{}{}:
	default:
	}

	if t.block {
		<-ctx.Done()
		return agent.Response{}, ctx.Err()
	}
	if t.release != nil {
		select {
		case <-t.release:
		case <-ctx.Done():
			return agent.Response{}, ctx.Err()
		}
	}
	if t.delay > 0 {
		select {
		case <-time.After(t.delay):
		case <-ctx.Done():
			return agent.Response{}, ctx.Err()
		}
	}
	if t.panic != nil {
		panic(t.panic)
	}
	return t.resp, t.err
}

// takesRequest returns a channel closed when m takes its nth request. It
// sets m.onCall, replacing any set before; onCall runs under m.mu, which
// guards the count.
//
// A run's notes, its background delegates' reports, are taken just before
// each request reaches the model. A delegate whose turn has release set to
// this channel finishes after the root has read its notes for that request,
// so its report waits for the end of the root's turn rather than being read
// in it.
func takesRequest(m *scripted, nth int) chan struct{} {
	done := make(chan struct{})
	n := 0
	m.onCall = func() {
		if n++; n == nth {
			close(done)
		}
	}
	return done
}

func (*scripted) Stream(context.Context, agent.Request) (agent.Stream, error) {
	return nil, errors.New("these runs do not stream")
}

func (m *scripted) requests() []agent.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.calls)
}

// callWait is how long a test waits for a model to be called.
const callWait = 10 * time.Second

// waitForACall reports whether the run called the model within callWait,
// before ctx ended. It runs beside Execute, off the test goroutine, so it
// cannot fail the test.
func (m *scripted) waitForACall(ctx context.Context) bool {
	select {
	case <-m.called:
		return true
	case <-time.After(callWait):
		return false
	case <-ctx.Done():
		// A call already made still counts.
		select {
		case <-m.called:
			return true
		default:
			return false
		}
	}
}

func answer(text string, in, out int) turn {
	return turn{resp: agent.Response{
		Message: agent.Message{Role: agent.RoleAssistant, Content: []agent.Content{{Type: agent.ContentText, Text: text}}},
		Finish:  agent.FinishStop,
		Usage:   agent.Usage{InputTokens: in, OutputTokens: out},
	}}
}

func callTool(id, name, args string) turn {
	return turn{resp: agent.Response{
		Message: agent.Message{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{{ID: id, Name: name, Arguments: json.RawMessage(args)}}},
		Finish:  agent.FinishToolCalls,
		Usage:   agent.Usage{InputTokens: 10, OutputTokens: 5},
	}}
}

func blocked() turn { return turn{block: true} }

// --- the fixture ---

const runInput = "triage the bug reports"

type execFixture struct {
	store    *store.Store
	raw      *pgx.Conn
	sessions *postgres.Store
	pool     *pgxpool.Pool
	dsn      string
	model    *scripted
	exec     *Executor
	team     uuid.UUID
	agent    uuid.UUID
	run      uuid.UUID
	graph    *fakeSearcher
	search   *SearchDeps
	// objects holds the files' bytes, by object key.
	objects *fakeObjects
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// newExecFixture is a queued run of an agent named triage, on the react loop,
// with an executor whose runner reaches the scripted model.
func newExecFixture(t *testing.T, model *scripted) *execFixture {
	t.Helper()

	s, raw, dsn := liveSchema(t)
	team, err := s.CreateTeam(t.Context(), "platform")
	if err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}

	f := &execFixture{
		store: s, raw: raw, model: model, team: team.ID, graph: &fakeSearcher{},
		objects: &fakeObjects{data: map[string]string{}},
	}
	if err := raw.QueryRow(t.Context(), `
		INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'triage', 'test/model', 1024, 'react', 10) RETURNING id`, team.ID).Scan(&f.agent); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	var session uuid.UUID
	if err := raw.QueryRow(t.Context(),
		`INSERT INTO sessions (team_id, kind) VALUES ($1, 'group') RETURNING id`, team.ID).Scan(&session); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	run, err := s.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), TeamID: team.ID, SessionID: session, AgentID: f.agent, Input: runInput,
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	f.run = run.ID
	// For someone who may use the team's tools: with nobody behind it, a run
	// has a guest's.
	if _, err := raw.Exec(t.Context(), `WITH u AS (INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id),
		m AS (INSERT INTO team_members (team_id, user_id, role) SELECT $2, id, 'member' FROM u)
		UPDATE runs SET user_id = (SELECT id FROM u) WHERE id = $3`, "asker-"+uuid.NewString(), team.ID, run.ID); err != nil {
		t.Fatalf("insert who asked: %v", err)
	}

	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	f.pool, f.sessions, f.dsn = pool, postgres.New(pool), dsn

	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return model, nil },
		agent.Endpoint{BaseURL: "http://model.test"})
	return f
}

func (f *execFixture) executor(t *testing.T, clients agent.ClientFactory, endpoint agent.Endpoint) *Executor {
	t.Helper()

	// As cmd/brain wires it: each request carries the files it names.
	runner, err := agent.New(Resolving(clients, f.store, f.objects), Patterns()...)
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	builder := NewBuilder(f.store, f.objects, &fakeClients{client: testhttp.IsolatedClient(t)},
		&GraphDeps{Search: f.graph, Embed: &fakeEmbedder{}, Store: f.store}, f.search, nil).
		WithToolFiles(ToolFiles{Store: f.store, Objects: f.objects, Logger: quietLogger()})
	e := NewExecutor(f.store, builder, runner, endpoint, f.sessions, quietLogger()).WithClock(func() time.Time { return fixedNow })
	e.every = 20 * time.Millisecond
	return e
}

// execute runs Execute with a watchdog: a run that never ends fails the test
// rather than the package's timeout.
func (f *execFixture) execute(t *testing.T, ctx context.Context) error {
	t.Helper()

	done := make(chan error, 1)
	go func() { done <- f.exec.Execute(ctx, f.run, worker) }()
	select {
	case err := <-done:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("Execute had not returned after 20s")
		return nil
	}
}

// onFirstCall runs sql on the run once the model is first called, from beside
// Execute, and waits for it before the test cleans up.
func (f *execFixture) onFirstCall(t *testing.T, sql string) {
	t.Helper()

	var failed atomic.Value
	done := make(chan struct{})
	go func() {
		defer close(done)
		if !f.model.waitForACall(t.Context()) {
			failed.Store("the run never called the model")
			return
		}
		if _, err := f.pool.Exec(context.Background(), sql, f.run); err != nil {
			failed.Store(err.Error())
		}
	}()
	t.Cleanup(func() {
		<-done
		if msg, ok := failed.Load().(string); ok {
			t.Errorf("%s: %s", sql, msg)
		}
	})
}

func (f *execFixture) mustExecute(t *testing.T) {
	t.Helper()

	if err := f.execute(t, t.Context()); err != nil {
		t.Fatalf("Execute: %v", err)
	}
}

// resumes makes the fixture's run one that already did work: msgs in its
// transcript, and its place in it given, as a run's first start leaves it.
func (f *execFixture) resumes(t *testing.T, msgs []agent.Message) {
	t.Helper()
	if err := f.sessions.Save(t.Context(), transcriptOf(f.row(t)), msgs); err != nil {
		t.Fatalf("seed transcript: %v", err)
	}
	f.mustExec(t, `UPDATE runs SET transcript_from = 0 WHERE id = $1`, f.run)
}

func (f *execFixture) row(t *testing.T) db.Run {
	t.Helper()

	r, err := f.store.GetRun(t.Context(), f.run)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	return r
}

func (f *execFixture) events(t *testing.T) []db.RunEvent {
	t.Helper()

	got, err := f.store.ListRunEvents(t.Context(), db.ListRunEventsParams{RunID: f.run, PageSize: 1000})
	if err != nil {
		t.Fatalf("ListRunEvents: %v", err)
	}
	return got
}

func (f *execFixture) mustExec(t *testing.T, sql string, args ...any) {
	t.Helper()

	if _, err := f.raw.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func wantStatus(t *testing.T, r db.Run, status, errorSays string) {
	t.Helper()

	if r.Status != status {
		t.Fatalf("status = %s (error %v), want %s", r.Status, deref(r.Error), status)
	}
	if errorSays == "" {
		if r.Error != nil {
			t.Errorf("error = %q, want none", *r.Error)
		}
		return
	}
	if r.Error == nil || !strings.Contains(*r.Error, errorSays) {
		t.Errorf("error = %q, want it to say %q", deref(r.Error), errorSays)
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func textOf(msgs []agent.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Text())
		b.WriteString("\n")
	}
	return b.String()
}

// --- a run to its end ---

func TestARunThatAnswersSucceedsWithItsOutput(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("42", 100, 20)))

	f.mustExecute(t)

	r := f.row(t)
	wantStatus(t, r, "succeeded", "")
	if deref(r.Output) != "42" || r.InputTokens != 100 || r.OutputTokens != 20 || r.FinishedAt == nil {
		t.Errorf("output %q, tokens %d/%d, finished %v", deref(r.Output), r.InputTokens, r.OutputTokens, r.FinishedAt)
	}

	events := f.events(t)
	if got, want := kinds(events), []string{"started", "step", "usage", "finished"}; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	started := payload[startedPayload](t, events[0])
	if started.Agent != "triage" || started.Model != "test/model" || started.Pattern != "react" ||
		started.Tools == nil || started.Skills == nil {
		t.Errorf("started = %+v", started)
	}
	if fin := payload[finishedPayload](t, events[3]); fin.Status != "succeeded" || fin.Error != "" {
		t.Errorf("finished = %+v", fin)
	}

	first := f.model.requests()[0]
	if len(first.Messages) != 1 || first.Messages[0].Text() != dated(runInput) {
		t.Errorf("the first request carried %q, want today's date and the run's input", textOf(first.Messages))
	}
}

func TestARunThatCallsAToolRecordsTheCallAndTheResult(t *testing.T) {
	f := newExecFixture(t, newScripted(callTool("c1", "fetch", `{}`), answer("done", 10, 5)))
	server := serve(t, "fetch")
	var id uuid.UUID
	if err := f.raw.QueryRow(t.Context(),
		`INSERT INTO mcp_servers (team_id, name, url, bare) VALUES ($1, 'web', $2, true) RETURNING id`,
		f.team, server.url).Scan(&id); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	// As discovery records it, which is what the run binds.
	f.mustExec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, 'fetch')`, id, f.team)
	f.mustExec(t, `INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id) VALUES ($1, $2, $3)`, f.agent, id, f.team)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	events := f.events(t)
	want := []string{"started", "step", "usage", "tool_call", "tool_result", "step", "usage", "finished"}
	if got := kinds(events); !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	// A run with MCP tools whose files are kept can read them from its start.
	want = []string{"fetch", "graph", AttachmentsToolName, ReadAttachmentToolName}
	if tools := payload[startedPayload](t, events[0]).Tools; !slices.Equal(tools, want) {
		t.Errorf("started lists tools %v, want %v", tools, want)
	}
	if result := payload[toolResult](t, events[4]); result.ID != "c1" || result.Output != "fetch ran" {
		t.Errorf("tool_result = %+v", result)
	}
	server.waitClosed(t, 1)
}

// A tool's files are kept as the conversation's attachments, with the call
// as their source and their type read from their bytes: the model reads the
// image it returned, its bytes fetched for the request, and is told the zip
// by its id; the saved transcript names both and holds neither's bytes.
func TestAnMCPToolsFilesAreKeptAndTheImageReachesTheModel(t *testing.T) {
	model := newScripted(callTool("c1", "chart", `{}`), answer("a rising line", 10, 5))
	f := newExecFixture(t, model)
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	zip := []byte("PK\x03\x04the-bundle")
	server := serveAnswering(t, map[string][]sdk.Content{"chart": {
		&sdk.TextContent{Text: "the chart"},
		&sdk.ImageContent{Data: png, MIMEType: "image/png"},
		// Declared as a PNG; kept as what its bytes are.
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://plots/bundle.png", MIMEType: "image/png", Blob: zip}},
	}})
	var id uuid.UUID
	if err := f.raw.QueryRow(t.Context(),
		`INSERT INTO mcp_servers (team_id, name, url, bare) VALUES ($1, 'plots', $2, true) RETURNING id`,
		f.team, server.url).Scan(&id); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	f.mustExec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, 'chart')`, id, f.team)
	f.mustExec(t, `INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id) VALUES ($1, $2, $3)`, f.agent, id, f.team)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	rows, err := f.raw.Query(t.Context(), `
		SELECT id, filename, media_type, size_bytes, tool, call_id, message_id IS NULL, object_key
		FROM attachments WHERE run_id = $1 ORDER BY filename`, f.run)
	if err != nil {
		t.Fatalf("reading the kept files: %v", err)
	}
	type kept struct {
		id                          uuid.UUID
		name, kind, tool, call, key string
		size                        int64
		noMessage                   bool
	}
	var files []kept
	for rows.Next() {
		var k kept
		if err := rows.Scan(&k.id, &k.name, &k.kind, &k.size, &k.tool, &k.call, &k.noMessage, &k.key); err != nil {
			t.Fatal(err)
		}
		files = append(files, k)
	}
	if len(files) != 2 {
		t.Fatalf("kept %d files, want the image and the bundle", len(files))
	}
	bundle, image := files[0], files[1]
	if bundle.name != "bundle.png" || bundle.kind != "application/zip" || image.name != "image-1.png" || image.kind != "image/png" {
		t.Errorf("kept %+v and %+v, want each named and typed by its bytes", bundle, image)
	}
	for _, k := range files {
		if k.tool != "chart" || k.call != "c1" || !k.noMessage {
			t.Errorf("%s came from %q call %q (no message: %v), want the chart call", k.name, k.tool, k.call, k.noMessage)
		}
		if got := f.objects.data[k.key]; got == "" {
			t.Errorf("%s's bytes were not stored", k.name)
		}
	}

	reqs := f.model.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d model requests, want 2", len(reqs))
	}
	msgs := reqs[1].Messages
	var result, attached *agent.Message
	for i := range msgs {
		switch {
		case msgs[i].Role == agent.RoleTool && msgs[i].ToolCallID == "c1":
			result = &msgs[i]
		case result != nil && msgs[i].Role == agent.RoleUser:
			attached = &msgs[i]
		}
	}
	want := "the chart\n[attached image-1.png: image/png, 8 bytes, file " + image.id.String() + "]\n" +
		"[bundle.png: said to be image/png, but its bytes are application/zip, file " + bundle.id.String() + "]"
	if result == nil || result.Text() != want {
		t.Fatalf("the tool's result reached the model as %+v, want %q", result, want)
	}
	if attached == nil {
		t.Fatal("no turn after the tool's result carried its image")
	}
	var shown *agent.Content
	for i, c := range attached.Content {
		if c.Type == agent.ContentImage {
			shown = &attached.Content[i]
		}
	}
	if shown == nil || shown.Blob == nil || !bytes.Equal(shown.Blob.Data, png) {
		t.Errorf("the turn after the result carried %+v, want the image's bytes, fetched for the request", attached.Content)
	}

	var saved string
	f.mustScan(t, `SELECT coalesce(string_agg(body::text, ''), '') FROM agent_messages`, nil, &saved)
	if !strings.Contains(saved, "attachment:"+image.id.String()) || strings.Contains(saved, `"data"`) {
		t.Errorf("the transcript does not name the image by reference, or holds a file's bytes: %.400s", saved)
	}
	server.waitClosed(t, 1)
}

// A run whose MCP tools are too many to send finds one with graph, reads what
// it takes and runs it through call_tool, and its record names the tool it
// ran, not call_tool.
func TestARunPastTheThresholdFindsDescribesAndCallsItsTool(t *testing.T) {
	f := newExecFixture(t, newScripted(
		callTool("c1", GraphToolName, `{"query":"read a web page"}`),
		callTool("c2", agent.DescribeToolsName, `{"names":["fetch"]}`),
		callTool("c3", agent.CallToolName, `{"name":"fetch","arguments":{}}`),
		answer("done", 10, 5),
	))
	server := serve(t, "fetch")
	var serverID, toolID uuid.UUID
	if err := f.raw.QueryRow(t.Context(),
		`INSERT INTO mcp_servers (team_id, name, url, bare) VALUES ($1, 'web', $2, true) RETURNING id`,
		f.team, server.url).Scan(&serverID); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	// Past agent.DiscoverAbove on its own.
	description := strings.Repeat("Reads a web page and returns it as markdown. ", 500)
	if err := f.raw.QueryRow(t.Context(),
		`INSERT INTO mcp_tools (mcp_server_id, team_id, name, description) VALUES ($1, $2, 'fetch', $3) RETURNING id`,
		serverID, f.team, description).Scan(&toolID); err != nil {
		t.Fatalf("insert tool: %v", err)
	}
	f.mustExec(t, `INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id) VALUES ($1, $2, $3)`, f.agent, serverID, f.team)
	f.graph.hits = []graph.Hit{{Kind: graph.KindTool, ID: toolID, Name: "fetch", Description: "Reads a web page", Score: 0.9}}

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	var sent []string
	for _, tl := range f.model.requests()[0].Tools {
		sent = append(sent, tl.Name)
	}
	if !slices.Contains(sent, agent.CallToolName) || !slices.Contains(sent, agent.DescribeToolsName) || slices.Contains(sent, "fetch") {
		t.Fatalf("the first request offered %v; fetch must be found, not sent", sent)
	}

	var called []string
	results := map[string]toolResult{}
	for _, e := range f.events(t) {
		switch e.Kind {
		case "tool_call":
			called = append(called, payload[toolCallPayload](t, e).Name)
		case "tool_result":
			r := payload[toolResult](t, e)
			results[r.ID] = r
		}
	}
	if !slices.Equal(called, []string{GraphToolName, agent.DescribeToolsName, "fetch"}) {
		t.Errorf("the run recorded calls to %v, want graph, describe_tools, then fetch by its own name", called)
	}
	if !strings.Contains(results["c1"].Output, `"use_as":"fetch"`) {
		t.Errorf("graph answered %s, want the name to call the tool by", results["c1"].Output)
	}
	if !strings.Contains(results["c2"].Output, `"input_schema"`) {
		t.Errorf("describe_tools answered %s", results["c2"].Output)
	}
	if r := results["c3"]; r.Name != "fetch" || r.Output != "fetch ran" {
		t.Errorf("the call through call_tool = %+v", r)
	}
	if server.opened.Load() != 1 {
		t.Errorf("the server was opened %d times, want once", server.opened.Load())
	}
}

// A file sent with a run's message reaches the model with its bytes, while
// the transcript the run saves names it and never holds them.
func TestAFileSentWithTheMessageReachesTheModelAndNotTheTranscript(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("a crash in the parser", 10, 5)))
	var session, channel, user, message uuid.UUID
	f.mustScan(t, `SELECT session_id FROM runs WHERE id = $1`, []any{f.run}, &session)
	f.mustScan(t, `INSERT INTO users (issuer, subject) VALUES ('dev', 'ann') RETURNING id`, nil, &user)
	f.mustScan(t, `SELECT id FROM channels WHERE team_id = $1 AND provider = 'dashboard'`, []any{f.team}, &channel)
	f.mustScan(t, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text)
		VALUES ($1, $2, $3, 'ext-1', 'why does it crash?') RETURNING id`, []any{channel, session, user}, &message)
	f.mustExec(t, `UPDATE runs SET message_id = $1 WHERE id = $2`, message, f.run)

	const png = "\x89PNG-the-screenshot-bytes"
	shot, err := f.store.CreateAttachment(t.Context(), db.CreateAttachmentParams{
		MessageID: &message, SessionID: session, TeamID: f.team, ObjectKey: "teams/x/objects/shot", KeyVersion: 1,
		MediaType: "image/png", SizeBytes: int64(len(png)), Filename: "screen.png",
	})
	if err != nil {
		t.Fatalf("CreateAttachment: %v", err)
	}
	f.objects.data[shot.ObjectKey] = png

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	first := f.model.requests()[0]
	var sentImage bool
	for _, c := range first.Messages[0].Content {
		if c.Blob != nil && string(c.Blob.Data) == png {
			sentImage = true
		}
	}
	if !sentImage || !strings.Contains(first.Messages[0].Text(), "screen.png (image/png") {
		t.Fatalf("the first request was %+v", first.Messages[0].Content)
	}
	var names []string
	for _, tl := range first.Tools {
		names = append(names, tl.Name)
	}
	if !slices.Contains(names, ReadAttachmentToolName) || !slices.Contains(names, AttachmentsToolName) {
		t.Errorf("offered %v, want the file tools", names)
	}

	var saved string
	f.mustScan(t, `SELECT coalesce(string_agg(body::text, ''), '') FROM agent_messages`, nil, &saved)
	if !strings.Contains(saved, "attachment:"+shot.ID.String()) {
		t.Fatalf("the transcript does not name the file: %s", saved)
	}
	if strings.Contains(saved, "PNG-the-screenshot") || strings.Contains(saved, base64.StdEncoding.EncodeToString([]byte(png))) {
		t.Fatalf("the transcript holds the file's bytes: %s", saved)
	}
}

// A command server is offered like any other, so one never discovered is
// unavailable for that reason, and not because it is a command.
func TestACommandServerNeverDiscoveredIsReportedAsUnavailable(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("ok", 1, 1)))
	var id uuid.UUID
	if err := f.raw.QueryRow(t.Context(),
		`INSERT INTO mcp_servers (team_id, name, command) VALUES ($1, 'files', ARRAY['npx', 'files']) RETURNING id`,
		f.team).Scan(&id); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	f.mustExec(t, `INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id) VALUES ($1, $2, $3)`, f.agent, id, f.team)

	f.mustExecute(t)

	events := f.events(t)
	if got := kinds(events); len(got) < 2 || got[1] != "tool_unavailable" {
		t.Fatalf("events = %v, want tool_unavailable after started", got)
	}
	if u := payload[unavailablePayload](t, events[1]); u.Name != "files" || u.Reason != "no tools of it have been discovered" {
		t.Errorf("tool_unavailable = %+v", u)
	}
}

func TestAGrantedSkillCanBeLoaded(t *testing.T) {
	f := newExecFixture(t, newScripted(callTool("c1", agent.SkillToolName, `{"name":"writing"}`), answer("ok", 1, 1)))
	var id uuid.UUID
	if err := f.raw.QueryRow(t.Context(), `
		INSERT INTO skills (team_id, name, description, body)
		VALUES ($1, 'writing', 'House style.', 'Write plainly.') RETURNING id`, f.team).Scan(&id); err != nil {
		t.Fatalf("insert skill: %v", err)
	}
	f.mustExec(t, `INSERT INTO agent_skills (agent_id, skill_id, team_id) VALUES ($1, $2, $3)`, f.agent, id, f.team)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	requests := f.model.requests()
	if len(requests) != 2 || !strings.Contains(textOf(requests[1].Messages), "Write plainly.") {
		t.Errorf("the request after loading the skill did not carry its body: %d requests", len(requests))
	}
	if skills := payload[startedPayload](t, f.events(t)[0]).Skills; !slices.Equal(skills, []string{"writing"}) {
		t.Errorf("started lists skills %v", skills)
	}
}

func TestTheTranscriptIsSavedUnderTheSession(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("42", 1, 1)))

	f.mustExecute(t)

	row := f.row(t)
	if row.AgentID == nil || transcriptOf(row) != "session:"+row.SessionID.String()+":agent:"+row.AgentID.String() {
		t.Fatalf("the run's transcript is %q, want its agent's in its session", transcriptOf(row))
	}
	msgs, err := f.sessions.Messages(t.Context(), transcriptOf(row))
	if err != nil || len(msgs) != 2 || msgs[0].Text() != dated(runInput) || msgs[1].Text() != "42" {
		t.Errorf("transcript = %q, %v; want the input and the answer", textOf(msgs), err)
	}
}

// A run whose worker died part-way is picked up by another, which has only
// the database: what was said so far is the transcript, not the input.
func TestAResumedRunContinuesFromItsTranscript(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("carried on", 1, 1)))
	earlier := []agent.Message{
		{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: "the question asked before"}}},
	}
	f.resumes(t, earlier)

	f.mustExecute(t)

	first := textOf(f.model.requests()[0].Messages)
	if !strings.Contains(first, "the question asked before") || strings.Contains(first, runInput) {
		t.Errorf("the first request carried %q, want the transcript and not the input", first)
	}
	events := f.events(t)
	if got := kinds(events); got[0] != "resumed" || slices.Contains(got, "started") {
		t.Errorf("events = %v, want resumed and no started", got)
	}
	if p := payload[resumedPayload](t, events[0]); p.Messages != 1 {
		t.Errorf("resumed = %+v, want 1 message", p)
	}
}

// --- stopping ---

func TestACancelRequestStopsTheRunAtTheNextHeartbeat(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	f.onFirstCall(t, `UPDATE runs SET cancel_requested_at = now() WHERE id = $1`)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "cancelled", "")
	events := f.events(t)
	if fin := payload[finishedPayload](t, events[len(events)-1]); fin.Status != "cancelled" {
		t.Errorf("the last event is %s %+v, want finished cancelled", events[len(events)-1].Kind, fin)
	}
}

// Who says "stop" at their computer goes on hearing the run until it ends, so
// it does not wait for a heartbeat.
func TestALiveRunStopsBetweenTwoHeartbeats(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	f.channelRun(t)
	f.answersAtAComputer(t)
	f.exec.every, f.exec.stopEvery = time.Hour, 10*time.Millisecond
	f.onFirstCall(t, `UPDATE runs SET cancel_requested_at = now() WHERE id = $1`)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "cancelled", "")
}

func TestADequeuedRunThatWasCancelledDoesNothing(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("never", 1, 1)))
	w := f.spy()
	f.mustExec(t, `UPDATE runs SET status = 'cancelled', cancel_requested_at = now(), finished_at = now() WHERE id = $1`, f.run)

	f.mustExecute(t)

	if r := f.row(t); r.Status != "cancelled" || r.Worker != nil {
		t.Errorf("status %s, worker %v; want it untouched", r.Status, r.Worker)
	}
	if n := len(f.model.requests()); n != 0 {
		t.Errorf("the model was called %d times", n)
	}
	if got := f.events(t); len(got) != 0 {
		t.Errorf("events = %v, want none", kinds(got))
	}
	if w.finishes.Load() != 0 || w.appends.Load() != 0 {
		t.Errorf("%d finishes and %d appends tried for a run that was not ours", w.finishes.Load(), w.appends.Load())
	}
}

func TestAWorkerThatLostItsRunStopsAndWritesNothing(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	w := f.spy()
	f.onFirstCall(t, `UPDATE runs SET worker = 'w2' WHERE id = $1`)

	f.mustExecute(t)

	r := f.row(t)
	if r.Status != "running" || deref(r.Worker) != "w2" || r.Error != nil || r.FinishedAt != nil {
		t.Errorf("status %s, worker %s, error %s; want it left running for w2", r.Status, deref(r.Worker), deref(r.Error))
	}
	if got := kinds(f.events(t)); slices.Contains(got, "finished") {
		t.Errorf("events = %v; the worker that lost the run wrote its end", got)
	}
	// FinishRun would refuse it anyway; not asking is what keeps a lost worker
	// out of the way if that guard ever changes.
	if n := w.finishes.Load(); n != 0 {
		t.Errorf("the worker that lost the run tried to finish it %d times", n)
	}
}

// A deploy stops every worker. The runs they held are not failures: they stay
// running, and the heartbeat going stale hands them to a worker still up.
func TestAWorkerShuttingDownLeavesItsRunToBeTakenOver(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	ctx, shutdown := context.WithCancel(t.Context())
	go func() {
		if !f.model.waitForACall(t.Context()) {
			return
		}
		shutdown()
	}()

	if err := f.execute(t, ctx); err == nil {
		t.Error("Execute = nil for a worker that stopped mid-run")
	}

	if r := f.row(t); r.Status != "running" || r.FinishedAt != nil {
		t.Errorf("status %s, finished %v; want it left running", r.Status, r.FinishedAt)
	}
	if got := kinds(f.events(t)); slices.Contains(got, "finished") {
		t.Errorf("events = %v, want no finished", got)
	}
}

// writeSpy counts the writes Execute tries, which the database's own guards
// would otherwise refuse without anyone seeing.
type writeSpy struct {
	Store
	finishes atomic.Int32
	appends  atomic.Int32
}

func (s *writeSpy) FinishRun(ctx context.Context, arg db.FinishRunParams) (int64, error) {
	s.finishes.Add(1)
	return s.Store.FinishRun(ctx, arg)
}

// A finish writes its event in the same call, so it counts as both.
func (s *writeSpy) FinishRunWithEvent(
	ctx context.Context, finish db.FinishRunParams, event db.AppendRunEventParams,
) (int64, uuid.UUID, error) {
	s.finishes.Add(1)
	s.appends.Add(1)
	return s.Store.FinishRunWithEvent(ctx, finish, event)
}

func (s *writeSpy) AppendRunEvent(ctx context.Context, arg db.AppendRunEventParams) (int32, error) {
	s.appends.Add(1)
	return s.Store.AppendRunEvent(ctx, arg)
}

func (f *execFixture) spy() *writeSpy {
	w := &writeSpy{Store: f.exec.store}
	f.exec.store = w
	return w
}

// flakyBeat fails the first heartbeat, as a database blip would.
type flakyBeat struct {
	*store.Store
	failed atomic.Bool
}

func (f *flakyBeat) HeartbeatRun(ctx context.Context, arg db.HeartbeatRunParams) (*time.Time, error) {
	if f.failed.CompareAndSwap(false, true) {
		return nil, errors.New("connection reset by peer")
	}
	return f.Store.HeartbeatRun(ctx, arg)
}

func TestAHeartbeatThatFailsOnceDoesNotStopTheRun(t *testing.T) {
	ok := answer("42", 1, 1)
	ok.delay = 200 * time.Millisecond
	f := newExecFixture(t, newScripted(ok))
	flaky := &flakyBeat{Store: f.store}
	f.exec.store = flaky

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if !flaky.failed.Load() {
		t.Error("no heartbeat ran during a 200ms call at a 20ms period")
	}
}

// --- failing ---

func TestARunWhoseAgentWasDeletedFailsNamingIt(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("never", 1, 1)))
	f.mustExec(t, `DELETE FROM agents WHERE id = $1`, f.agent)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "failed", `the agent "triage" was deleted`)
	if n := len(f.model.requests()); n != 0 {
		t.Errorf("the model was called %d times", n)
	}
	if got := kinds(f.events(t)); !slices.Equal(got, []string{"finished"}) {
		t.Errorf("events = %v, want only finished", got)
	}
}

func TestAnUnknownLoopFailsNamingTheKnownOnes(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("never", 1, 1)))
	f.mustExec(t, `UPDATE agents SET pattern = 'critic-pass' WHERE id = $1`, f.agent)

	f.mustExecute(t)

	r := f.row(t)
	wantStatus(t, r, "failed", "critic-pass")
	for _, loop := range Loops() {
		if !strings.Contains(deref(r.Error), loop) {
			t.Errorf("error = %q, which does not name %q", deref(r.Error), loop)
		}
	}
}

// The run's error is read by everyone in its session, so it names the part
// that failed and no setting: the setting is the operator's, in the logs.
func TestAnUnreachableModelFailsNamingTheModel(t *testing.T) {
	f := newExecFixture(t, newScripted())
	// Port 0 can never be dialled: a closed test server's port can be taken
	// by another test's server meanwhile, which then answers.
	f.exec = f.executor(t, openaicompat.Factory(), agent.Endpoint{BaseURL: "http://127.0.0.1:0/v1", APIKey: "test"})

	f.mustExecute(t)

	r := f.row(t)
	wantStatus(t, r, "failed", "the model endpoint could not be reached")
	if strings.Contains(deref(r.Error), "OPENARITY_") {
		t.Errorf("error = %q, which names a setting", deref(r.Error))
	}
}

// A server a call could not open is named, and its address, which can carry a
// key, is left out: the call's error is read by the model and the session.
func TestAServerThatCannotBeReachedIsNamedWithoutItsAddress(t *testing.T) {
	t.Parallel()

	dial := &url.Error{
		Op:  "Post",
		URL: "https://statuspage.mcp.invalid/key-abc123/mcp",
		Err: errors.New("dial tcp: lookup statuspage.mcp.invalid: no such host"),
	}

	got := (&serverDown{name: "statuspage", err: dial}).Error()

	want := `the MCP server "statuspage" could not be reached: dial tcp: lookup statuspage.mcp.invalid: no such host`
	if got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestARunPastItsTokenBudgetFailsNamingIt(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("expensive", maxTokens, 1)))

	f.mustExecute(t)

	wantStatus(t, f.row(t), "failed", "token budget")
}

// The executor takes the budget from the run's row, not the default.
func TestARunStopsAtItsOwnBudget(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("modest", 40, 20)))
	f.mustExec(t, `UPDATE runs SET token_budget = 50 WHERE id = $1`, f.run)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "failed", "token budget")
}

// A run taken over five hours in has one hour left, not six. The clock is
// started_at's, read on the database.
func TestTheWallClockIsTheOneLeftNotAFreshSixHours(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	f.mustExec(t, `
		UPDATE runs SET status = 'running', worker = $2, heartbeat_at = now(),
		    started_at = now() - interval '6 hours' + interval '1 second'
		WHERE id = $1`, f.run, worker)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "failed", "wall clock")
}

// --- what the security review found ---

// beats fails or passes each heartbeat by its own rule, as a database that
// is down, or coming and going, would.
type beats struct {
	Store
	fail func(n int) bool
	n    atomic.Int32
}

func (b *beats) HeartbeatRun(ctx context.Context, arg db.HeartbeatRunParams) (*time.Time, error) {
	if b.fail(int(b.n.Add(1))) {
		return nil, errors.New("connection refused")
	}
	return b.Store.HeartbeatRun(ctx, arg)
}

// A worker that cannot reach the database for longer than a sweep waits
// before taking its run over has to assume it was: two workers on one run
// pay for every token twice and run every tool twice.
func TestHeartbeatsFailingTooLongStopTheRunAsLost(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	f.exec.store = &beats{Store: f.exec.store, fail: func(int) bool { return true }}
	f.exec.lostAfter = 100 * time.Millisecond
	w := f.spy()

	f.mustExecute(t)

	if r := f.row(t); r.Status != "running" || r.FinishedAt != nil {
		t.Errorf("status %s; want it left running for whoever takes it over", r.Status)
	}
	if n := w.finishes.Load(); n != 0 {
		t.Errorf("tried to finish a run it had lost contact with %d times", n)
	}
}

func TestHeartbeatsThatRecoverKeepTheRun(t *testing.T) {
	slow := answer("42", 1, 1)
	slow.delay = 800 * time.Millisecond
	f := newExecFixture(t, newScripted(slow))
	f.exec.store = &beats{Store: f.exec.store, fail: func(n int) bool { return n%2 == 1 }}
	f.exec.lostAfter = 300 * time.Millisecond

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
}

// The run's error is shown to everyone who can read its session, and some
// endpoints carry their key in the URL.
func TestAnUnreachableModelsURLIsNotStored(t *testing.T) {
	f := newExecFixture(t, newScripted())
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	f.exec = f.executor(t, openaicompat.Factory(), agent.Endpoint{BaseURL: gone.URL + "/key-abc123/v1", APIKey: "test"})

	f.mustExecute(t)

	r := f.row(t)
	wantStatus(t, r, "failed", "the model endpoint could not be reached")
	if strings.Contains(deref(r.Error), "key-abc123") {
		t.Errorf("error = %q, which carries the endpoint's URL", deref(r.Error))
	}
	for _, e := range f.events(t) {
		if strings.Contains(string(e.Payload), "key-abc123") {
			t.Errorf("the %s event carries the endpoint's URL: %s", e.Kind, e.Payload)
		}
	}
}

// A model that answers with an error status fails the run with the status and
// the provider's code, and nothing of the URL, the body or the setting: the SDK
// hands the brain a ModelError and nothing more.
func TestAModelThatAnswersAnErrorFailsWithItsStatus(t *testing.T) {
	f := newExecFixture(t, newScripted())
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"Incorrect API key provided: sk-live-HUNTER2","code":"invalid_api_key"}}`)
	}))
	t.Cleanup(refusing.Close)
	f.exec = f.executor(t, openaicompat.Factory(), agent.Endpoint{BaseURL: refusing.URL + "/key-abc123/v1", APIKey: "test"})

	f.mustExecute(t)

	r := f.row(t)
	want := "the model endpoint answered 401 Unauthorized (invalid_api_key)"
	if r.Status != "failed" || deref(r.Error) != want {
		t.Errorf("run is %s, %q; want failed, %q", r.Status, deref(r.Error), want)
	}
	for _, e := range f.events(t) {
		for _, leak := range []string{"key-abc123", "HUNTER2"} {
			if strings.Contains(string(e.Payload), leak) {
				t.Errorf("the %s event carries %q: %s", e.Kind, leak, e.Payload)
			}
		}
	}
}

// A failed run says so in the worker's log, naming the model: a provider's own
// words are never kept, so a model the gateway cannot route is otherwise only
// a status in the run's row, and nothing in the logs at all.
func TestAFailedRunIsLoggedNamingItsModel(t *testing.T) {
	f := newExecFixture(t, newScripted())
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"Unable to determine provider; key sk-live-HUNTER2","code":"bad_model"}}`)
	}))
	t.Cleanup(refusing.Close)
	f.exec = f.executor(t, openaicompat.Factory(), agent.Endpoint{BaseURL: refusing.URL + "/v1", APIKey: "test"})
	var logged bytes.Buffer
	f.exec.logger = slog.New(slog.NewJSONHandler(&logged, nil))

	f.mustExecute(t)

	var line map[string]any
	for _, raw := range bytes.Split(logged.Bytes(), []byte("\n")) {
		var l map[string]any
		if json.Unmarshal(raw, &l) == nil && l["msg"] == "Run failed" {
			line = l
		}
	}
	if line == nil {
		t.Fatalf("no Run failed line in the log:\n%s", logged.String())
	}
	if line["level"] != "WARN" || line["run"] != f.run.String() || line["model"] != "test/model" || line["agent"] != "triage" {
		t.Errorf("logged %v; want a warning naming the run, the agent and the model", line)
	}
	if !strings.Contains(fmt.Sprint(line["error"]), "400") || strings.Contains(logged.String(), "HUNTER2") {
		t.Errorf("error = %v; want the status, and never the provider's words", line["error"])
	}
}

// panickingModel is a model client that panics with value on every request,
// once before has run, or ends its goroutine instead when goexit is set.
type panickingModel struct {
	value  any
	before func()
	goexit bool
	// late waits for the run's context to end before panicking, as a panic
	// past a cap does.
	late bool
}

func (m panickingModel) Complete(ctx context.Context, _ agent.Request) (agent.Response, error) {
	if m.late {
		<-ctx.Done()
	}
	if m.before != nil {
		m.before()
	}
	if m.goexit {
		runtime.Goexit()
	}
	panic(m.value)
}

func (m panickingModel) Stream(ctx context.Context, req agent.Request) (agent.Stream, error) {
	_, err := m.Complete(ctx, req)
	return nil, err
}

// panicLines is how many "Run panicked" lines the log holds.
func panicLines(logged *bytes.Buffer) int {
	return strings.Count(logged.String(), `"msg":"Run panicked"`)
}

// panicLine is the log's "Run panicked" line, or nil.
func panicLine(logged *bytes.Buffer) map[string]any {
	var line map[string]any
	for _, raw := range bytes.Split(logged.Bytes(), []byte("\n")) {
		var l map[string]any
		if json.Unmarshal(raw, &l) == nil && l["msg"] == "Run panicked" {
			line = l
		}
	}
	return line
}

// A model client that panics fails its run, not the worker: the run says only
// that it stopped on an internal error, and the log alone keeps what it
// panicked with and where.
func TestARunWhoseModelPanicsFailsAndItsStackIsLogged(t *testing.T) {
	f := newExecFixture(t, newScripted())
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return panickingModel{value: "model broke"}, nil }, agent.Endpoint{})
	var logged bytes.Buffer
	f.exec.logger = slog.New(slog.NewJSONHandler(&logged, nil))

	f.mustExecute(t)

	r := f.row(t)
	if r.Status != "failed" || deref(r.Error) != runpanic.ErrPanicked.Error() {
		t.Errorf("run is %s, %q; want failed, %q", r.Status, deref(r.Error), runpanic.ErrPanicked.Error())
	}
	line := panicLine(&logged)
	if line == nil {
		t.Fatalf("no Run panicked line in the log:\n%s", logged.String())
	}
	if line["level"] != "ERROR" || line["run"] != f.run.String() || line["panic"] != "model broke" ||
		line["agent"] != "triage" || !strings.Contains(fmt.Sprint(line["stack"]), "execute_test.go") {
		t.Errorf("logged %v; want an error naming the run, the agent, the panic and the frame that raised it", line)
	}
	if strings.Contains(logged.String(), `"msg":"Run failed"`) {
		t.Errorf("the panic was logged twice, as Run failed too:\n%s", logged.String())
	}
}

// A panic that carries one of the run's own errors is still a panic: the run
// fails, rather than parking as one with nothing new to do would, or ending
// as one cut short at its step limit.
func TestARunThatPanicsWithItsOwnErrorStillFails(t *testing.T) {
	for name, value := range map[string]error{"nothing new": errNothingNew, "max steps": agent.ErrMaxSteps} {
		t.Run(name, func(t *testing.T) {
			f := newExecFixture(t, newScripted())
			f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) {
				return panickingModel{value: value}, nil
			}, agent.Endpoint{})

			f.mustExecute(t)

			if r := f.row(t); r.Status != "failed" || deref(r.Error) != runpanic.ErrPanicked.Error() {
				t.Errorf("run is %s, %q; want failed, %q", r.Status, deref(r.Error), runpanic.ErrPanicked.Error())
			}
		})
	}
}

// A run stopped as its model panics, cancelled, lost to another worker or
// with the worker itself stopping, still logs its panic once, and keeps it
// out of what it says.
func TestARunStoppedAsItPanicsLogsThePanicOnce(t *testing.T) {
	errWorkerStops := errors.New("the worker stops")
	for name, cause := range map[string]error{"cancelled": ErrCancelled, "lost": ErrLostRun, "worker stops": errWorkerStops} {
		t.Run(name, func(t *testing.T) {
			f := newExecFixture(t, newScripted())
			ctx, stop := context.WithCancelCause(t.Context())
			defer stop(nil)
			f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) {
				return panickingModel{value: "secret", before: func() { stop(cause) }}, nil
			}, agent.Endpoint{})
			var logged bytes.Buffer
			f.exec.logger = slog.New(slog.NewJSONHandler(&logged, nil))

			err := f.execute(t, ctx)

			switch {
			case errors.Is(cause, errWorkerStops):
				if err == nil || strings.Contains(err.Error(), "secret") {
					t.Errorf("Execute() = %v; want the worker's stop, and nothing of the panic", err)
				}
			case err != nil:
				t.Fatalf("Execute() = %v", err)
			}
			if r := f.row(t); (errors.Is(cause, ErrCancelled) && r.Status != "cancelled") || strings.Contains(deref(r.Error), "secret") {
				t.Errorf("run is %s, %q; want nothing of the panic on it", r.Status, deref(r.Error))
			}
			if n := panicLines(&logged); n != 1 {
				t.Errorf("%d Run panicked lines, want 1:\n%s", n, logged.String())
			}
		})
	}
}

// stoppingModel stops the run's life with cause as it is first asked, then
// answers nothing, as a request cut off does.
type stoppingModel struct{ stop func() }

func (m stoppingModel) Complete(ctx context.Context, _ agent.Request) (agent.Response, error) {
	m.stop()
	<-ctx.Done()
	return agent.Response{}, ctx.Err()
}

func (m stoppingModel) Stream(ctx context.Context, r agent.Request) (agent.Stream, error) {
	_, err := m.Complete(ctx, r)
	return nil, err
}

// A worker that stops leaves its run, and a delegate's, to be carried on at
// once; one stopped for a reason of its own, or lost, is not left.
func TestAStoppingWorkerLetsGoOfItsRuns(t *testing.T) {
	for name, c := range map[string]struct {
		cause error
		left  bool
	}{"the worker stops": {context.Canceled, true}, "cancelled": {ErrCancelled, false}, "lost": {ErrLostRun, false}} {
		t.Run(name, func(t *testing.T) {
			f := newExecFixture(t, newScripted())
			ctx, stop := context.WithCancelCause(t.Context())
			defer stop(nil)
			f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) {
				return stoppingModel{stop: func() { stop(c.cause) }}, nil
			}, agent.Endpoint{})

			if err := f.execute(t, ctx); (err != nil) != c.left {
				t.Errorf("Execute() = %v", err)
			}
			taken, err := f.store.TakeOverStaleRuns(t.Context(), staleAfter.Seconds())
			if err != nil || slices.Contains(taken, db.TakeOverStaleRunsRow{ID: f.run}) != c.left {
				t.Errorf("taken over at once: %v, %v; want it %t", taken, err, c.left)
			}
		})
	}
	t.Run("a delegate's", func(t *testing.T) {
		f := newExecFixture(t, newScripted())
		child := f.orphan(t, f.run, f.agent, "call_1", 0)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) {
			return stoppingModel{stop: stop}, nil
		}, agent.Endpoint{})

		_, _ = f.exec.held(ctx, child, Lineage{Worker: "w-dead"})
		left, err := f.store.ListOrphanedChildren(t.Context(), db.ListOrphanedChildrenParams{ParentID: f.run, StaleSeconds: staleAfter.Seconds()})
		if err != nil || len(left) != 1 {
			t.Errorf("its parent's resume finds %d of it, %v; want it", len(left), err)
		}
	})
}

// A model client that ends the run's goroutine fails the run rather than
// succeeding with nothing, and the worker carries on.
func TestARunWhoseGoroutineIsEndedFails(t *testing.T) {
	f := newExecFixture(t, newScripted())
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) {
		return panickingModel{goexit: true}, nil
	}, agent.Endpoint{})

	f.mustExecute(t)

	if r := f.row(t); r.Status != "failed" || deref(r.Error) != agent.ErrRunEnded.Error() {
		t.Errorf("run is %s, %q; want failed, %q", r.Status, deref(r.Error), agent.ErrRunEnded.Error())
	}
}

// A tool that panics fails its run the same way, and the log keeps the tool's
// own stack, not where the run raised it again.
func TestARunWhoseToolPanicsFailsAndTheToolsStackIsLogged(t *testing.T) {
	f := newExecFixture(t, newScripted(
		callTool("g1", GraphToolName, `{"query":"who reconciles invoices","kinds":["agents"],"hops":1}`),
		answer("ok", 1, 1)))
	f.graph.onSearch = func() { panic("graph broke") }
	var logged bytes.Buffer
	f.exec.logger = slog.New(slog.NewJSONHandler(&logged, nil))

	f.mustExecute(t)

	if r := f.row(t); r.Status != "failed" || deref(r.Error) != runpanic.ErrPanicked.Error() {
		t.Errorf("run is %s, %q; want failed, %q", r.Status, deref(r.Error), runpanic.ErrPanicked.Error())
	}
	line := panicLine(&logged)
	if line == nil || line["panic"] != "graph broke" || !strings.Contains(fmt.Sprint(line["stack"]), "graphtool_test.go") {
		t.Errorf("logged %v; want the tool's panic with the tool's stack", line)
	}
}

func TestASucceededRunLogsNoFailure(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("done", 1, 1)))
	var logged bytes.Buffer
	f.exec.logger = slog.New(slog.NewJSONHandler(&logged, nil))

	f.mustExecute(t)

	if strings.Contains(logged.String(), "Run failed") {
		t.Errorf("a run that succeeded was logged as failed:\n%s", logged.String())
	}
}

// The evaluation record the orchestrator spec asks for: a graph call and what
// came back, scores and paths included, read back from run_events.
func TestAGraphCallIsRecordedWithWhatItFound(t *testing.T) {
	f := newExecFixture(t, newScripted(
		callTool("g1", GraphToolName, `{"query":"who reconciles invoices","kinds":["agents"],"hops":1}`),
		answer("ok", 1, 1)))
	f.graph.hits = []graph.Hit{{
		Kind: graph.KindAgent, ID: uuid.New(), Name: "clerk", Description: "Reconciles invoices", Score: 0.91234,
		Path: []graph.Step{{Kind: graph.KindAgent, Name: "clerk"}, {Kind: graph.KindSkill, Name: "invoices"}},
	}}

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	events := f.events(t)
	call := payload[toolCallPayload](t, events[3])
	if call.Name != "graph" || !strings.Contains(call.Arguments, "who reconciles invoices") {
		t.Errorf("tool_call = %+v, want the graph call and its query", call)
	}
	result := payload[toolResult](t, events[4])
	want := `{"results":[{"kind":"agent","name":"clerk","description":"Reconciles invoices","score":0.912,` +
		`"path":[{"kind":"agent","name":"clerk"},{"kind":"skill","name":"invoices"}]}]}`
	if result.Name != "graph" || result.Output != want {
		t.Errorf("tool_result = %+v, want the output %s", result, want)
	}
	if s := f.graph.asked; len(s) != 1 || s[0].Hops != 1 || s[0].Reach.Agents != nil {
		t.Errorf("searched %+v, want hops 1 and a reach with no other agents in this team", s)
	}
}

// --- a child run ---

const childBrief = "Objective: refund the duplicate charge on order 4411\n\nReturn: the refund id"

type delegatedEvent struct {
	CallID string    `json:"call_id"`
	Agent  string    `json:"agent"`
	RunID  uuid.UUID `json:"run_id"`
	Depth  int32     `json:"depth"`
}

// delegation is the fixture's run as a worker holds it mid-step, handing a
// brief to a second agent, billing.
func (f *execFixture) delegation(t *testing.T, callID string) Delegation {
	t.Helper()

	f.mustExec(t, `UPDATE runs SET status = 'running', worker = $2, heartbeat_at = now(), started_at = now()
		WHERE id = $1`, f.run, worker)
	var billing uuid.UUID
	if err := f.raw.QueryRow(t.Context(), `
		INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'billing', 'test/model', 1024, 'react', 5) RETURNING id`, f.team).Scan(&billing); err != nil {
		t.Fatalf("insert billing: %v", err)
	}
	a, err := f.store.GetAgent(t.Context(), billing)
	if err != nil {
		t.Fatalf("GetAgent: %v", err)
	}
	return Delegation{
		Parent: f.row(t), Agent: a, Brief: childBrief, CallID: callID,
		Lineage: Lineage{Worker: worker, Chain: []uuid.UUID{f.agent}}, Budget: maxTokens,
	}
}

// delegate runs Delegate with the same watchdog execute has.
func (f *execFixture) delegate(t *testing.T, ctx context.Context, d Delegation) (db.Run, error) {
	t.Helper()

	type result struct {
		row db.Run
		err error
	}
	done := make(chan result, 1)
	go func() {
		row, err := f.exec.Delegate(ctx, d)
		done <- result{row, err}
	}()
	select {
	case r := <-done:
		return r.row, r.err
	case <-time.After(20 * time.Second):
		t.Fatal("Delegate had not returned after 20s")
		return db.Run{}, nil
	}
}

func (f *execFixture) children(t *testing.T, parent uuid.UUID) []db.Run {
	t.Helper()

	rows, err := f.raw.Query(t.Context(), `SELECT id FROM runs WHERE parent_run_id = $1 ORDER BY created_at, id`, parent)
	if err != nil {
		t.Fatalf("children: %v", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		t.Fatalf("children: %v", err)
	}
	out := make([]db.Run, len(ids))
	for i, id := range ids {
		if out[i], err = f.store.GetRun(t.Context(), id); err != nil {
			t.Fatalf("GetRun %s: %v", id, err)
		}
	}
	return out
}

func (f *execFixture) eventsOf(t *testing.T, run uuid.UUID) []db.RunEvent {
	t.Helper()

	got, err := f.store.ListRunEvents(t.Context(), db.ListRunEventsParams{RunID: run, PageSize: 1000})
	if err != nil {
		t.Fatalf("ListRunEvents: %v", err)
	}
	return got
}

// stopOnFirstCall ends ctx with cause once the model is first called, as the
// parent's heartbeat or clock would end the parent's run under the child.
func (f *execFixture) stopOnFirstCall(t *testing.T, cause error) context.Context {
	t.Helper()

	ctx, stop := context.WithCancelCause(t.Context())
	go func() {
		if f.model.waitForACall(t.Context()) {
			stop(cause)
		}
	}()
	return ctx
}

func TestAChildRunsAndItsRowIsFinished(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("refund re_118 issued", 3, 2)))
	d := f.delegation(t, "call_7")

	child, err := f.delegate(t, t.Context(), d)
	if err != nil {
		t.Fatalf("Delegate: %v", err)
	}

	wantStatus(t, child, "succeeded", "")
	if deref(child.Output) != "refund re_118 issued" {
		t.Errorf("output = %q", deref(child.Output))
	}
	if child.ParentRunID == nil || *child.ParentRunID != f.run || child.RootRunID != d.Parent.RootRunID ||
		child.SessionID != d.Parent.SessionID || child.Depth != 1 {
		t.Errorf("child parent %v root %s session %s depth %d; want under the parent at depth 1",
			child.ParentRunID, child.RootRunID, child.SessionID, child.Depth)
	}
	if child.AgentID == nil || *child.AgentID != d.Agent.ID || child.AgentName != "billing" || child.Input != childBrief {
		t.Errorf("child agent %v %q input %q; want billing with the brief", child.AgentID, child.AgentName, child.Input)
	}
	// The call id alone repeats (ReWOO numbers its steps per plan, and some
	// providers reuse ids), so the child's own id makes the key unique.
	if want := "call_7#" + child.ID.String(); deref(child.ParentToolCall) != want {
		t.Errorf("parent_tool_call = %q, want %q", deref(child.ParentToolCall), want)
	}
	if child.InputTokens != 3 || child.OutputTokens != 2 {
		t.Errorf("tokens %d/%d, want 3/2 counted on the child", child.InputTokens, child.OutputTokens)
	}
	if got := f.row(t); got.Status != "running" || got.FinishedAt != nil {
		t.Errorf("the parent is %s; a child finishing must leave its parent running", got.Status)
	}

	events := f.eventsOf(t, child.ID)
	if got := kinds(events); got[0] != "started" || got[len(got)-1] != "finished" {
		t.Errorf("child events = %v, want started … finished, as a root's", got)
	}
	if p := payload[startedPayload](t, events[0]); p.Agent != "billing" {
		t.Errorf("started = %+v, want billing", p)
	}
	first := textOf(f.model.requests()[0].Messages)
	if !strings.Contains(first, childBrief) || strings.Contains(first, runInput) {
		t.Errorf("the child's first request carried %q; want the brief and nothing of the parent's", first)
	}
}

// The parent's event is what lets the dashboard open the child while it works,
// so it must be written before the child does anything.
func TestTheParentRecordsTheChildBeforeItStarts(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("done", 1, 1)))
	d := f.delegation(t, "call_7")

	child, err := f.delegate(t, t.Context(), d)
	if err != nil {
		t.Fatalf("Delegate: %v", err)
	}

	parent := f.eventsOf(t, f.run)
	if len(parent) != 1 || parent[0].Kind != "delegated" {
		t.Fatalf("parent events = %v, want one delegated", kinds(parent))
	}
	want := delegatedEvent{CallID: "call_7", Agent: "billing", RunID: child.ID, Depth: 1}
	if got := payload[delegatedEvent](t, parent[0]); got != want {
		t.Errorf("delegated = %+v, want %+v", got, want)
	}
	started := f.eventsOf(t, child.ID)[0]
	if parent[0].CreatedAt.After(started.CreatedAt) {
		t.Errorf("delegated at %s, after the child started at %s", parent[0].CreatedAt, started.CreatedAt)
	}
}

// The agent is chosen within the parent's team, so a row from another team
// writes nothing, records nothing and calls no model.
func TestAChildWhoseAgentIsNotInTheTeamNeverRuns(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("never", 1, 1)))
	d := f.delegation(t, "call_7")
	other, err := f.store.CreateTeam(t.Context(), "elsewhere")
	if err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	f.mustExec(t, `UPDATE agents SET team_id = $2 WHERE id = $1`, d.Agent.ID, other.ID)

	if _, err := f.delegate(t, t.Context(), d); err == nil {
		t.Error("Delegate = nil for an agent outside the team")
	}
	if got := f.children(t, f.run); len(got) != 0 {
		t.Errorf("%d children written", len(got))
	}
	if got := f.eventsOf(t, f.run); len(got) != 0 {
		t.Errorf("parent events = %v, want none", kinds(got))
	}
	if n := len(f.model.requests()); n != 0 {
		t.Errorf("the model was called %d times", n)
	}
}

// Cancelling the parent ends the parent's context, with ErrCancelled as its
// cause; the child's context is the parent's, so the child ends cancelled too.
func TestAParentsCancelReachesTheChild(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	d := f.delegation(t, "call_7")
	ctx := f.stopOnFirstCall(t, ErrCancelled)

	child, err := f.delegate(t, ctx, d)
	if err != nil {
		t.Fatalf("Delegate: %v", err)
	}

	wantStatus(t, child, "cancelled", "")
	if got := kinds(f.eventsOf(t, child.ID)); got[len(got)-1] != "finished" {
		t.Errorf("child events = %v, want it to end finished", got)
	}
}

// POST /runs/{child}/cancel flags the child alone; the child's own heartbeat
// sees it, and the parent is handed a cancelled report and carries on.
func TestCancellingOnlyTheChildLetsTheParentCarryOn(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	d := f.delegation(t, "call_7")
	f.onFirstCall(t, `UPDATE runs SET cancel_requested_at = now() WHERE parent_run_id = $1`)
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)

	child, err := f.delegate(t, ctx, d)
	if err != nil {
		t.Fatalf("Delegate: %v", err)
	}

	wantStatus(t, child, "cancelled", "")
	if ctx.Err() != nil {
		t.Errorf("the parent's context ended: %v", context.Cause(ctx))
	}
	if r := f.row(t); r.Status != "running" || r.CancelRequestedAt != nil {
		t.Errorf("parent %s, cancel %v; want it running and unflagged", r.Status, r.CancelRequestedAt)
	}
}

// The root's six hours bound the whole tree: the child has no clock of its
// own, so the parent's deadline is the child's.
func TestAChildIsBoundByTheRootsClock(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	d := f.delegation(t, "call_7")
	ctx, cancel := context.WithTimeoutCause(t.Context(), 200*time.Millisecond, errWallClock)
	defer cancel()

	child, err := f.delegate(t, ctx, d)
	if err != nil {
		t.Fatalf("Delegate: %v", err)
	}

	wantStatus(t, child, "failed", "wall clock")
}

// A parent whose worker lost it will be resumed elsewhere, and the resumed
// parent reaps this child. Finishing it here would race that.
func TestALostParentLeavesItsChildUnfinished(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	d := f.delegation(t, "call_7")
	w := f.spy()
	ctx := f.stopOnFirstCall(t, ErrLostRun)

	// The child did run, so this is not the error that means it never ran.
	if _, err := f.delegate(t, ctx, d); err != nil {
		t.Errorf("Delegate = %v for a child that ran; a lost parent is not a child that never started", err)
	}

	children := f.children(t, f.run)
	if len(children) != 1 {
		t.Fatalf("%d children, want 1", len(children))
	}
	if c := children[0]; c.Status != "running" || c.FinishedAt != nil || c.Error != nil {
		t.Errorf("child %s, error %s; want it left running for the resumed parent", c.Status, deref(c.Error))
	}
	if got := kinds(f.eventsOf(t, children[0].ID)); slices.Contains(got, "finished") {
		t.Errorf("child events = %v; a lost parent's child wrote its end", got)
	}
	if n := w.finishes.Load(); n != 0 {
		t.Errorf("FinishRun was tried %d times", n)
	}
}

// A child that still beats, as one just started does, is another worker's: a
// resumed parent reaps it, at any depth, and its model asks again; what had
// finished is left as it was. One its worker left is carried on instead
// (answers_test.go).
func TestAResumedParentReapsItsChildren(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("carried on", 1, 1)))
	start := func(parent uuid.UUID, call string) db.Run {
		t.Helper()
		r, err := f.store.StartChildRun(t.Context(), db.StartChildRunParams{
			ID: uuid.New(), ParentID: parent, AgentID: f.agent, TeamID: f.team,
			ParentToolCall: call, Input: "the work asked for before", Worker: "w-dead", TokenBudget: maxTokens,
		})
		if err != nil {
			t.Fatalf("StartChildRun: %v", err)
		}
		return r
	}
	running := start(f.run, "call_1#a")
	grandchild := start(running.ID, "call_9#b")
	done := start(f.run, "call_2#c")
	f.mustExec(t, `UPDATE runs SET status = 'succeeded', output = 'kept', finished_at = now() WHERE id = $1`, done.ID)
	f.resumes(t, []agent.Message{
		{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: runInput}}},
	})

	f.mustExecute(t)

	const sentence = "its parent was resumed after the worker stopped; the work was asked for again"
	for _, id := range []uuid.UUID{running.ID, grandchild.ID} {
		r, err := f.store.GetRun(t.Context(), id)
		if err != nil {
			t.Fatalf("GetRun: %v", err)
		}
		wantStatus(t, r, "failed", sentence)
		if r.FinishedAt == nil {
			t.Errorf("reaped run %s has no finished_at", id)
		}
	}
	if r, _ := f.store.GetRun(t.Context(), done.ID); r.Status != "succeeded" || deref(r.Output) != "kept" {
		t.Errorf("the finished child became %s %q; want it left as it was", r.Status, deref(r.Output))
	}
	wantStatus(t, f.row(t), "succeeded", "")
}

// anotherAgent is a second agent of the fixture's team, whose run may work
// beside the fixture's in one conversation: each keeps a transcript of its own.
func (f *execFixture) anotherAgent(t *testing.T) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := f.raw.QueryRow(t.Context(), `
		INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'auditor', 'test/model', 1024, 'react', 10) RETURNING id`, f.team).Scan(&id); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	return id
}

// A fresh run has nothing beneath it to reap, and must not reach for a
// sibling's: the reap is the resumed run's own subtree.
func TestAFreshRunReapsNothing(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("first time", 1, 1)))
	mine := f.row(t)
	otherRun, err := f.store.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), TeamID: f.team, SessionID: mine.SessionID, AgentID: f.anotherAgent(t), Input: "elsewhere",
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	other := otherRun.ID
	f.mustExec(t, `UPDATE runs SET status = 'running', worker = 'w-other', heartbeat_at = now(), started_at = now()
		WHERE id = $1`, other)
	sibling, err := f.store.StartChildRun(t.Context(), db.StartChildRunParams{
		ID: uuid.New(), ParentID: other, AgentID: f.agent, TeamID: f.team,
		ParentToolCall: "call_1#x", Input: "not ours", Worker: "w-other", TokenBudget: maxTokens,
	})
	if err != nil {
		t.Fatalf("StartChildRun: %v", err)
	}

	f.mustExecute(t)

	if r, _ := f.store.GetRun(t.Context(), sibling.ID); r.Status != "running" {
		t.Errorf("another run's child became %s", r.Status)
	}
}

// The same call id twice, as a ReWOO plan's #E1 in two plans, or a provider
// reusing ids, starts two children and hands each its own report.
func TestTheSameCallTwiceMakesTwoChildren(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("first", 1, 1), answer("second", 1, 1)))
	d := f.delegation(t, "#E1")

	one, err := f.delegate(t, t.Context(), d)
	if err != nil {
		t.Fatalf("Delegate 1: %v", err)
	}
	two, err := f.delegate(t, t.Context(), d)
	if err != nil {
		t.Fatalf("Delegate 2: %v", err)
	}

	if one.ID == two.ID || deref(one.Output) != "first" || deref(two.Output) != "second" {
		t.Errorf("children %s %q and %s %q; want two, each with its own answer",
			one.ID, deref(one.Output), two.ID, deref(two.Output))
	}
}

// A deploy stops the worker under the parent and the child alike. DBOS ends
// the worker's context with a cause of its own, not context.Canceled, so the
// child must tell "the worker stopped" from the brain's own causes by those.
func TestAWorkerShuttingDownLeavesTheChildRunning(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	d := f.delegation(t, "call_7")
	w := f.spy()
	ctx := f.stopOnFirstCall(t, errors.New("dbos: the executor is shutting down"))

	if _, err := f.delegate(t, ctx, d); err == nil {
		t.Error("Delegate = nil for a worker that stopped mid-child")
	}

	children := f.children(t, f.run)
	if len(children) != 1 || children[0].Status != "running" || children[0].FinishedAt != nil {
		t.Fatalf("children = %+v, want one left running", children)
	}
	if n := w.finishes.Load(); n != 0 {
		t.Errorf("FinishRun was tried %d times", n)
	}
}

// refusesDelegated fails the parent's delegated event, as a database that
// went away between writing the child and recording it would.
type refusesDelegated struct{ Store }

func (s *refusesDelegated) AppendRunEvent(ctx context.Context, arg db.AppendRunEventParams) (int32, error) {
	if arg.Kind == "delegated" {
		return 0, errors.New("the database went away")
	}
	return s.Store.AppendRunEvent(ctx, arg)
}

// Children are never swept, so one written and then abandoned would stay
// running for as long as its parent lives. It is finished instead.
func TestAnUnrecordedChildIsNotLeftRunning(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("never", 1, 1)))
	d := f.delegation(t, "call_7")
	f.exec.store = &refusesDelegated{Store: f.exec.store}

	if _, err := f.delegate(t, t.Context(), d); err == nil {
		t.Error("Delegate = nil when the delegation could not be recorded")
	}

	children := f.children(t, f.run)
	if len(children) != 1 {
		t.Fatalf("%d children, want 1", len(children))
	}
	wantStatus(t, children[0], "failed", "could not record")
	if n := len(f.model.requests()); n != 0 {
		t.Errorf("the model was called %d times for a child nobody can see", n)
	}
}

// A parent that spends its budget ends its own context with ErrBudget; that
// is the brain's own stop, so the child ends and says why.
func TestAParentOutOfBudgetEndsTheChild(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	d := f.delegation(t, "call_7")
	ctx := f.stopOnFirstCall(t, ErrBudget)

	child, err := f.delegate(t, ctx, d)
	if err != nil {
		t.Fatalf("Delegate: %v", err)
	}

	wantStatus(t, child, "failed", "token budget")
}

// --- delegating, end to end ---

// teamLead sets the fixture's triage to delegate to its team and adds billing.
func (f *execFixture) teamLead(t *testing.T) uuid.UUID {
	t.Helper()

	f.mustExec(t, `UPDATE agents SET delegation = 'team' WHERE id = $1`, f.agent)
	var billing uuid.UUID
	if err := f.raw.QueryRow(t.Context(), `
		INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'billing', 'test/model', 1024, 'react', 5) RETURNING id`, f.team).Scan(&billing); err != nil {
		t.Fatalf("insert billing: %v", err)
	}
	return billing
}

const delegateArgs = `{"agent":"billing","objective":"Refund the duplicate charge on order 4411.","output":"The refund id."}`

// The model calls delegate; the executor the worker builds runs billing as a
// child, and the report comes back as the tool's result in the parent's next
// request.
func TestADelegateCallIsRecordedEndToEnd(t *testing.T) {
	f := newExecFixture(t, newScripted(
		callTool("call_1", "delegate", delegateArgs),
		answer("re_118", 2, 2),
		answer("refunded: re_118", 1, 1),
	))
	f.teamLead(t)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if got := deref(f.row(t).Output); got != "refunded: re_118" {
		t.Errorf("output = %q", got)
	}

	children := f.children(t, f.run)
	if len(children) != 1 {
		t.Fatalf("%d children, want 1", len(children))
	}
	child := children[0]
	wantStatus(t, child, "succeeded", "")
	if deref(child.Output) != "re_118" || child.Depth != 1 ||
		child.Input != "Objective: Refund the duplicate charge on order 4411.\n\nReturn: The refund id." {
		t.Errorf("child output %q depth %d input %q", deref(child.Output), child.Depth, child.Input)
	}
	if !strings.HasPrefix(deref(child.ParentToolCall), "call_1#") {
		t.Errorf("parent_tool_call = %q, want the call's id first", deref(child.ParentToolCall))
	}

	parent := f.events(t)
	at := func(kind string) int {
		return slices.IndexFunc(parent, func(e db.RunEvent) bool { return e.Kind == kind })
	}
	if c, d, r := at("tool_call"), at("delegated"), at("tool_result"); c < 0 || c >= d || d >= r {
		t.Fatalf("parent events = %v, want tool_call, delegated, tool_result in order", kinds(parent))
	}
	result := payload[toolResultPayload](t, parent[at("tool_result")])
	if result.Error != "" || !strings.HasPrefix(result.Output, `<report agent="billing" run="`+child.ID.String()+`" status="succeeded" end="`) ||
		!strings.Contains(result.Output, "\nre_118\n</report end=\"") {
		t.Errorf("tool_result = %+v, want billing's report in its envelope", result)
	}
	if got := kinds(f.eventsOf(t, child.ID)); got[0] != "started" || got[len(got)-1] != "finished" {
		t.Errorf("child events = %v, want started … finished", got)
	}

	requests := f.model.requests()
	if last := textOf(requests[len(requests)-1].Messages); !strings.Contains(last, "re_118\n</report end=") {
		t.Errorf("the parent's next request did not carry the report:\n%s", last)
	}
}

// A refusal is the tool's result, an error the model can act on; the run goes
// on and nothing is started.
func TestARefusedDelegationIsAToolErrorAndTheRunGoesOn(t *testing.T) {
	f := newExecFixture(t, newScripted(
		callTool("call_1", "delegate", `{"agent":"nobody","objective":"x","output":"y"}`),
		answer("I will do it myself", 1, 1),
	))
	f.teamLead(t)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if got := f.children(t, f.run); len(got) != 0 {
		t.Errorf("%d children for a refused call", len(got))
	}
	events := f.events(t)
	i := slices.IndexFunc(events, func(e db.RunEvent) bool { return e.Kind == "tool_result" })
	if i < 0 {
		t.Fatalf("events = %v, want a tool_result", kinds(events))
	}
	if r := payload[toolResultPayload](t, events[i]); r.Error != `no agent in this team is named "nobody"` {
		t.Errorf("tool_result error = %q", r.Error)
	}
}

// Review Focus 3: the root's cancel reaches the child at its next heartbeat
// through the child's context, and then ends the root.
func TestCancellingTheRootCancelsTheChildThenTheRoot(t *testing.T) {
	f := newExecFixture(t, newScripted(callTool("call_1", "delegate", delegateArgs), blocked()))
	f.teamLead(t)
	var failed atomic.Value
	done := make(chan struct{})
	go func() {
		defer close(done)
		// The second call is the child's: by then it is running under the root.
		for range 2 {
			if !f.model.waitForACall(t.Context()) {
				failed.Store("the child never called the model")
				return
			}
		}
		if err := flagCancel(context.Background(), f.pool, f.run); err != nil {
			failed.Store(err.Error())
		}
	}()
	t.Cleanup(func() {
		<-done
		if msg, ok := failed.Load().(string); ok {
			t.Error(msg)
		}
	})

	f.mustExecute(t)

	children := f.children(t, f.run)
	if len(children) != 1 {
		t.Fatalf("%d children, want 1", len(children))
	}
	wantStatus(t, children[0], "cancelled", "")
	wantStatus(t, f.row(t), "cancelled", "")
	if children[0].FinishedAt == nil || f.row(t).FinishedAt == nil || children[0].FinishedAt.After(*f.row(t).FinishedAt) {
		t.Errorf("child finished %v, root %v; want the child first", children[0].FinishedAt, f.row(t).FinishedAt)
	}
}

// A child built from its own row gets delegate only if its own setting allows
// it, whatever its parent's.
func TestAChildGetsDelegateOnlyIfItsOwnSettingAllows(t *testing.T) {
	f := newExecFixture(t, newScripted(
		callTool("call_1", "delegate", delegateArgs),
		answer("re_118", 1, 1),
		answer("done", 1, 1),
	))
	f.teamLead(t)

	f.mustExecute(t)

	requests := f.model.requests()
	has := func(r agent.Request) bool {
		return slices.ContainsFunc(r.Tools, func(d agent.Tool) bool { return d.Name == DelegateToolName })
	}
	if !has(requests[0]) {
		t.Error("the root, set to team, was not offered delegate")
	}
	if has(requests[1]) {
		t.Error("the child, set to none, was offered delegate")
	}
}

// The budget a delegate call works out is the child's, and holds it.
func TestAChildIsHeldToTheBudgetItWasGiven(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("refund re_118 issued", 3, 2)))
	d := f.delegation(t, "call_7")
	d.Budget = 4

	child, err := f.delegate(t, t.Context(), d)
	if err != nil {
		t.Fatalf("Delegate: %v", err)
	}
	if child.TokenBudget == nil || *child.TokenBudget != 4 {
		t.Errorf("token_budget = %v, want 4", child.TokenBudget)
	}
	wantStatus(t, child, "failed", "token budget")
}

// startUnder starts a child the way a dead worker's delegate call left it.
func (f *execFixture) startUnder(t *testing.T, parent uuid.UUID, call, holder string) db.Run {
	t.Helper()

	r, err := f.store.StartChildRun(t.Context(), db.StartChildRunParams{
		ID: uuid.New(), ParentID: parent, AgentID: f.agent, TeamID: f.team,
		ParentToolCall: call, Input: "the work asked for before", Worker: holder, TokenBudget: maxTokens,
	})
	if err != nil {
		t.Fatalf("StartChildRun: %v", err)
	}
	return r
}

const endedSentence = "its parent ended before it did"

// Once a run has ended nothing beneath it is waited on, so whatever is still
// running there fails, at any depth; a finished child keeps its answer.
func TestAFinishedRunFailsWhatItLeftRunning(t *testing.T) {
	f := newExecFixture(t, newScripted())
	f.mustExec(t, `UPDATE runs SET status = 'running', worker = $2, heartbeat_at = now(), started_at = now()
		WHERE id = $1`, f.run, worker)
	running := f.startUnder(t, f.run, "call_1#a", worker)
	deeper := f.startUnder(t, running.ID, "call_9#b", worker)
	done := f.startUnder(t, f.run, "call_2#c", worker)
	f.mustExec(t, `UPDATE runs SET status = 'succeeded', output = 'kept', finished_at = now() WHERE id = $1`, done.ID)

	if _, err := f.exec.finish(t.Context(), f.run, worker, "succeeded", "done", ""); err != nil {
		t.Fatalf("finish: %v", err)
	}

	for _, id := range []uuid.UUID{running.ID, deeper.ID} {
		r, _ := f.store.GetRun(t.Context(), id)
		wantStatus(t, r, "failed", endedSentence)
	}
	if r, _ := f.store.GetRun(t.Context(), done.ID); r.Status != "succeeded" || deref(r.Output) != "kept" {
		t.Errorf("the finished child became %s %q", r.Status, deref(r.Output))
	}
	wantStatus(t, f.row(t), "succeeded", "")
}

// A finish that found the run no longer this worker's ends nothing: the run's
// new owner decides what happens beneath it.
func TestAFinishOnALostRunLeavesItsChildren(t *testing.T) {
	f := newExecFixture(t, newScripted())
	f.mustExec(t, `UPDATE runs SET status = 'running', worker = 'w-new', heartbeat_at = now(), started_at = now()
		WHERE id = $1`, f.run)
	child := f.startUnder(t, f.run, "call_1#a", "w-new")

	if _, err := f.exec.finish(t.Context(), f.run, worker, "failed", "", "lost"); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if r, _ := f.store.GetRun(t.Context(), child.ID); r.Status != "running" {
		t.Errorf("child is %s, want running for the run's new owner", r.Status)
	}
}

// Postgres text cannot hold a NUL; an answer or a reason carrying one is
// still recorded, with the NUL replaced, rather than leaving the run running.
func TestAFinishWithANULIsRecorded(t *testing.T) {
	for _, c := range []struct{ status, output, failure, wantOutput, wantError string }{
		{"succeeded", "a\x00b", "", "a\uFFFDb", "<nil>"},
		{"failed", "", "bad\x00byte", "<nil>", "bad\uFFFDbyte"},
	} {
		t.Run(c.status, func(t *testing.T) {
			f := newExecFixture(t, newScripted())
			f.mustExec(t, `UPDATE runs SET status = 'running', worker = $2, heartbeat_at = now(), started_at = now()
				WHERE id = $1`, f.run, worker)

			if _, err := f.exec.finish(t.Context(), f.run, worker, c.status, c.output, c.failure); err != nil {
				t.Fatalf("finish: %v", err)
			}
			r := f.row(t)
			if r.Status != c.status || deref(r.Output) != c.wantOutput || deref(r.Error) != c.wantError {
				t.Errorf("run is %s, output %q, error %q", r.Status, deref(r.Output), deref(r.Error))
			}
		})
	}
}

// A follower ends its stream once the run reads as finished, after one last
// read of the events. So the run must never read as finished before its
// finished event is there to be read: a stream caught between the two ends
// without it, and a failed run's reason with it. The event's write is held on
// a lock, and the run is looked at from outside while it waits.
func TestAFinishedRunIsNeverSeenWithoutItsFinishedEvent(t *testing.T) {
	f := newExecFixture(t, newScripted())
	f.mustExec(t, `UPDATE runs SET status = 'running', worker = $2, heartbeat_at = now(), started_at = now()
		WHERE id = $1`, f.run, worker)

	holder, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = holder.Rollback(context.WithoutCancel(t.Context())) }()
	// SHARE lets the events be read and stops any being written.
	if _, err := holder.Exec(t.Context(), `LOCK TABLE run_events IN SHARE MODE`); err != nil {
		t.Fatalf("lock run_events: %v", err)
	}

	done := make(chan error, 1)
	go func() { _, err := f.exec.finish(t.Context(), f.run, worker, "succeeded", "done", ""); done <- err }()

	// The finished event's write is waiting on the lock: this schema's
	// run_events, by its oid, since other packages' schemas have one too.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := f.raw.QueryRow(t.Context(), `
			SELECT count(*) FROM pg_locks
			WHERE relation = 'run_events'::regclass AND NOT granted`).Scan(&waiting); err != nil {
			t.Fatalf("pg_locks: %v", err)
		}
		if waiting > 0 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("finish returned (%v) without writing an event", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("finish never reached the finished event")
		}
		time.Sleep(10 * time.Millisecond)
	}

	var finished bool
	if err := f.raw.QueryRow(t.Context(),
		`SELECT finished_at IS NOT NULL FROM runs WHERE id = $1`, f.run).Scan(&finished); err != nil {
		t.Fatalf("read the run: %v", err)
	}
	if finished {
		t.Error("the run reads as finished while its finished event is unwritten; a follower ends its stream without it")
	}

	if err := holder.Rollback(t.Context()); err != nil {
		t.Fatalf("release the lock: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("finish: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("finish never completed once the lock was released")
	}

	wantStatus(t, f.row(t), "succeeded", "")
	events := f.events(t)
	if len(events) == 0 || events[len(events)-1].Kind != "finished" {
		t.Errorf("events = %v, want finished last", kinds(events))
	}
}

// A resume that fails before it reaches its own reap, here because its agent
// was deleted while no worker held it, still ends what it left running.
func TestAResumeThatCannotStartStillEndsItsChildren(t *testing.T) {
	f := newExecFixture(t, newScripted())
	child := f.startUnder(t, f.run, "call_1#a", "w-dead")
	f.resumes(t, []agent.Message{
		{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: runInput}}},
	})
	f.mustExec(t, `DELETE FROM agents WHERE id = $1`, f.agent)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "failed", "deleted")
	r, _ := f.store.GetRun(t.Context(), child.ID)
	if r.Status != "failed" || r.FinishedAt == nil {
		t.Errorf("the child is %s, want failed with its parent", r.Status)
	}
}

// slowToolCalls holds each tool_call write back, as a busy database does, so
// anything else writing the run's events meanwhile shows up.
type slowToolCalls struct {
	*store.Store
	delay time.Duration
}

func (s slowToolCalls) AppendRunEvent(ctx context.Context, p db.AppendRunEventParams) (int32, error) {
	if p.Kind == "tool_call" || p.Kind == "usage" {
		time.Sleep(s.delay)
	}
	return s.Store.AppendRunEvent(ctx, p)
}

// A run's events have one writer. The delegated event is written after the
// call it belongs to, however slowly that call is written, and never races it
// for the next seq. Found on staging: "duplicate key value violates unique
// constraint run_events_pkey".
func TestTheDelegatedEventWaitsForItsCall(t *testing.T) {
	f := newExecFixture(t, newScripted(
		callTool("call_1", "delegate", delegateArgs),
		answer("re_118", 2, 2),
		callTool("call_2", "delegate", delegateArgs),
		answer("re_119", 2, 2),
		callTool("call_3", "delegate", delegateArgs),
		answer("re_120", 2, 2),
		answer("refunded all three", 1, 1),
	))
	f.teamLead(t)
	runner, err := agent.New(func(agent.Endpoint) (agent.ModelClient, error) { return f.model, nil }, Patterns()...)
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	slow := slowToolCalls{Store: f.store, delay: 150 * time.Millisecond}
	builder := NewBuilder(f.store, &fakeObjects{data: map[string]string{}}, &fakeClients{client: testhttp.IsolatedClient(t)},
		&GraphDeps{Search: f.graph, Embed: &fakeEmbedder{}, Store: f.store}, nil, nil)
	f.exec = NewExecutor(slow, builder, runner, agent.Endpoint{BaseURL: "http://model.test"}, f.sessions, quietLogger())
	f.exec.every = 20 * time.Millisecond

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	// Each call's own three events, in order, and every call succeeded.
	var calls []string
	for _, e := range f.events(t) {
		switch e.Kind {
		case "tool_call", "delegated":
			calls = append(calls, e.Kind)
		case "tool_result":
			calls = append(calls, e.Kind)
			if r := payload[toolResultPayload](t, e); r.Error != "" {
				t.Errorf("a delegate call failed: %s", r.Error)
			}
		}
	}
	want := slices.Repeat([]string{"tool_call", "delegated", "tool_result"}, 3)
	if !slices.Equal(calls, want) {
		t.Errorf("the parent's call events = %v, want each tool_call, delegated, tool_result in turn", calls)
	}
}

// --- the reply ---

// kicks records the runs whose replies the executor asked to have sent.
type kicks struct {
	mu   sync.Mutex
	runs []uuid.UUID
	err  error
}

func (k *kicks) kick(id uuid.UUID) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.runs = append(k.runs, id)
	return k.err
}

func (k *kicks) got() []uuid.UUID {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.runs)
}

func (f *execFixture) answersAChannel(t *testing.T) *kicks {
	t.Helper()
	f.mustExec(t, `UPDATE runs SET reply_to_channel = true WHERE id = $1`, f.run)
	k := &kicks{}
	f.exec.kickReply = k.kick
	return k
}

// A channel run's reply is sent as soon as its finish commits, not at the
// next sweep. Failing is still a reply: the apology.
func TestAChannelRunKicksItsReply(t *testing.T) {
	for name, model := range map[string]*scripted{
		"ok":     newScripted(answer("42", 1, 1)),
		"failed": newScripted(turn{err: errors.New("model down")}),
	} {
		t.Run(name, func(t *testing.T) {
			f := newExecFixture(t, model)
			k := f.answersAChannel(t)

			f.mustExecute(t)

			if got := k.got(); len(got) != 1 || got[0] != f.run {
				t.Errorf("kicked %v, want [%s]", got, f.run)
			}
		})
	}
}

// Someone stopped it on purpose, and a cancelled run writes no reply.
func TestACancelledChannelRunKicksNothing(t *testing.T) {
	f := newExecFixture(t, newScripted(blocked()))
	k := f.answersAChannel(t)
	f.onFirstCall(t, `UPDATE runs SET cancel_requested_at = now() WHERE id = $1`)

	f.mustExecute(t)

	if got := k.got(); len(got) != 0 {
		t.Errorf("a cancelled run kicked %v", got)
	}
}

// A run started from the dashboard answers there, not in a conversation.
func TestARunThatAnswersNoChannelKicksNothing(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("42", 1, 1)))
	k := &kicks{}
	f.exec.kickReply = k.kick

	f.mustExecute(t)

	if got := k.got(); len(got) != 0 {
		t.Errorf("a dashboard run kicked %v", got)
	}
}

// The kick is a shortcut. Failing it leaves the reply to the sweep and the
// run succeeded all the same.
func TestAFailedKickDoesNotFailTheRun(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("42", 1, 1)))
	k := f.answersAChannel(t)
	k.err = errors.New("dbos unavailable")

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
}

func (f *execFixture) mustScan(t *testing.T, sql string, args []any, into ...any) {
	t.Helper()
	if err := f.raw.QueryRow(t.Context(), sql, args...).Scan(into...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// The whole of send_file on the dashboard: a run hands its person a file of
// the conversation, the model is told it went, and the run's file_sent event
// names it as the stream does. Nothing is queued for a channel: the
// dashboard's answer is its stream.
func TestARunSendsAFileOfItsConversation(t *testing.T) {
	f := newExecFixture(t, nil)
	var session, channel, user, message uuid.UUID
	f.mustScan(t, `SELECT session_id FROM runs WHERE id = $1`, []any{f.run}, &session)
	f.mustScan(t, `INSERT INTO users (issuer, subject) VALUES ('dev', 'ann') RETURNING id`, nil, &user)
	f.mustScan(t, `SELECT id FROM channels WHERE team_id = $1 AND provider = 'dashboard'`, []any{f.team}, &channel)
	f.mustExec(t, `UPDATE sessions SET channel_id = $1, provider_ref = 'dash-1' WHERE id = $2`, channel, session)
	f.mustScan(t, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text)
		VALUES ($1, $2, $3, 'ext-1', 'send me the export') RETURNING id`, []any{channel, session, user}, &message)
	export, err := f.store.CreateAttachment(t.Context(), db.CreateAttachmentParams{
		MessageID: &message, SessionID: session, TeamID: f.team, ObjectKey: "teams/x/objects/export", KeyVersion: 1,
		MediaType: "text/csv", SizeBytes: 4, Filename: "export.csv",
	})
	if err != nil {
		t.Fatalf("CreateAttachment: %v", err)
	}
	f.objects.data[export.ObjectKey] = "a,b\n"
	f.model = newScripted(
		callTool("c1", SendFileToolName, `{"id":"`+export.ID.String()+`","caption":"The export"}`),
		answer("Sent.", 10, 5),
	)
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return f.model, nil },
		agent.Endpoint{BaseURL: "http://model.test"})
	f.exec.builder.WithFileSends(FileSends{Store: f.store, MaxFile: func(string) int64 { return 0 }, Logger: quietLogger()})

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	var output string
	f.mustScan(t, `SELECT payload->>'output' FROM run_events WHERE run_id = $1 AND kind = 'tool_result'`, []any{f.run}, &output)
	if !strings.HasPrefix(output, "Sent export.csv (text/csv") {
		t.Errorf("the model was told %q", output)
	}
	var payload []byte
	f.mustScan(t, `SELECT payload FROM run_events WHERE run_id = $1 AND kind = 'file_sent'`, []any{f.run}, &payload)
	var got stream.FileSent
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	want := stream.FileSent{
		ToolCallID: "c1", Caption: "The export",
		File: stream.File{ID: export.ID.String(), Filename: "export.csv", MediaType: "text/csv", Size: 4},
	}
	if got != want {
		t.Errorf("file_sent = %+v, want %+v", got, want)
	}
	var replies int
	f.mustScan(t, `SELECT count(*) FROM replies WHERE run_id = $1`, []any{f.run}, &replies)
	if replies != 0 {
		t.Errorf("%d replies queued for the dashboard", replies)
	}
}

// The started event says which tools and skills the model finds by search
// rather than is sent: every Discovery tool and skill past the SDK's line,
// none under it.
func TestTheStartedEventSaysWhatIsFoundBySearch(t *testing.T) {
	t.Parallel()

	big := agent.Tool{Name: "github__get_me", Description: strings.Repeat("x", 4*agent.DiscoverAbove), Schema: json.RawMessage(`{}`)}
	small := agent.Tool{Name: "github__get_me", Description: "who I am", Schema: json.RawMessage(`{}`)}
	spec := func(t agent.Tool) agent.Spec {
		return agent.Spec{
			Tools:     []agent.Tool{{Name: "graph"}},
			Skills:    []agent.Skill{{Name: "pr-review"}},
			Discovery: &agent.Discovery{Search: "graph", Tools: []agent.Tool{t}},
		}
	}
	if got := startedOf("a", spec(big)); !slices.Equal(got.Found, []string{"github__get_me", "pr-review"}) ||
		!slices.Equal(got.Tools, []string{"github__get_me", "graph"}) {
		t.Errorf("large: tools %v, found %v", got.Tools, got.Found)
	}
	if got := startedOf("a", spec(small)); got.Found != nil {
		t.Errorf("small: found %v, want none", got.Found)
	}
}

// The whole of reply: a run tells its person something and carries on to its
// answer. Its said event comes before the answer; on a channel the words are
// also a step named by that event and kicked at once, and the answer follows
// them out; on the dashboard the event is the delivery.
func TestARunTellsItsPersonSomethingAndCarriesOn(t *testing.T) {
	for _, onChannel := range []bool{true, false} {
		t.Run(map[bool]string{true: "a channel", false: "the dashboard"}[onChannel], func(t *testing.T) {
			f := newExecFixture(t, nil)
			var session, channel uuid.UUID
			f.mustScan(t, `SELECT session_id FROM runs WHERE id = $1`, []any{f.run}, &session)
			provider := "dashboard"
			if onChannel {
				provider = "telegram"
				f.mustScan(t, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'telegram', 'bot') RETURNING id`,
					[]any{f.team}, &channel)
			} else {
				f.mustScan(t, `SELECT id FROM channels WHERE team_id = $1 AND provider = 'dashboard'`, []any{f.team}, &channel)
			}
			f.mustExec(t, `UPDATE sessions SET channel_id = $1, provider_ref = '42' WHERE id = $2`, channel, session)
			f.model = newScripted(
				callTool("c1", ReplyToolName, `{"text":"v0.4.0 is tagged; writing the notes"}`),
				answer("Released v0.4.0.", 10, 5),
			)
			f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return f.model, nil },
				agent.Endpoint{BaseURL: "http://model.test"})
			f.exec.builder.WithReplies(f.store)
			steps := &stepKicks{}
			f.exec.kickEvent = steps.kick
			if onChannel {
				f.answersAChannel(t)
			}

			f.mustExecute(t)

			wantStatus(t, f.row(t), "succeeded", "")
			var seq int32
			var payload []byte
			f.mustScan(t, `SELECT seq, payload FROM run_events WHERE run_id = $1 AND kind = 'said'`, []any{f.run}, &seq, &payload)
			var got stream.Said
			if err := json.Unmarshal(payload, &got); err != nil {
				t.Fatal(err)
			}
			if want := (stream.Said{ToolCallID: "c1", Agent: f.row(t).AgentName, Text: "v0.4.0 is tagged; writing the notes"}); got != want {
				t.Errorf("said = %+v, want %+v", got, want)
			}
			var finished int32
			f.mustScan(t, `SELECT seq FROM run_events WHERE run_id = $1 AND kind = 'finished'`, []any{f.run}, &finished)
			if seq >= finished {
				t.Errorf("said at %d, finished at %d; want it said first", seq, finished)
			}

			var kinds []string
			rows, err := f.store.Pool().Query(t.Context(), `SELECT kind || ':' || text FROM replies WHERE run_id = $1 ORDER BY id`, f.run)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var k string
				if err := rows.Scan(&k); err != nil {
					t.Fatal(err)
				}
				kinds = append(kinds, k)
			}
			rows.Close()
			want := []string{"event:v0.4.0 is tagged; writing the notes", "answer:Released v0.4.0."}
			if !onChannel {
				want = nil
			}
			if !slices.Equal(kinds, want) {
				t.Errorf("%s replies %q, want %q", provider, kinds, want)
			}
			if onChannel != slices.Equal(steps.seqs, []int32{seq}) {
				t.Errorf("kicked %v for said at %d", steps.seqs, seq)
			}
		})
	}
}

// A resumed run's soft lines count from what it spent: its side answers
// are not asked for out of a budget it no longer has.
func TestAResumedRunsLinesCountWhatItSpent(t *testing.T) {
	budget := int64(1_000_000)
	row := db.Run{TokenBudget: &budget, InputTokens: 900_000, CachedInputTokens: 100_000, OutputTokens: 20_000}
	l := linesFor(row, 4096)
	want := budget - harness.Spent(900_000, 100_000, 20_000) - l.reserve()
	if got := l.left.Load(); got != want {
		t.Errorf("left = %d, want %d", got, want)
	}
}

// Two delegate calls in one turn run their children side by side, each
// answers its own call, and the parent reads both reports in call order.
func TestDelegatesAskedForInOneTurnRunTogether(t *testing.T) {
	const (
		first  = `{"agent":"billing","objective":"Refund order 4411.","output":"The refund id."}`
		second = `{"agent":"billing","objective":"Refund order 5522.","output":"The refund id."}`
	)
	both := turn{resp: agent.Response{
		Message: agent.Message{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{
			{ID: "call_1", Name: DelegateToolName, Arguments: json.RawMessage(first)},
			{ID: "call_2", Name: DelegateToolName, Arguments: json.RawMessage(second)},
		}},
		Finish: agent.FinishToolCalls,
		Usage:  agent.Usage{InputTokens: 10, OutputTokens: 5},
	}}
	f := newExecFixture(t, newScripted(both, answer("re_1", 1, 1), answer("re_2", 1, 1), answer("refunded both", 1, 1)))
	f.teamLead(t)
	met := newMeeting(f.model, "order 4411", "order 5522")
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return met, nil },
		agent.Endpoint{BaseURL: "http://model.test"})

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if n := met.met.Load(); n != 2 {
		t.Errorf("%d requests met the other delegate's at work, want 2: one for each", n)
	}
	children := f.children(t, f.run)
	if len(children) != 2 {
		t.Fatalf("%d children, want 2", len(children))
	}
	byCall := map[string]db.Run{}
	for _, c := range children {
		wantStatus(t, c, "succeeded", "")
		byCall[startingCall(c)] = c
	}
	reqs := f.model.requests()
	last := reqs[len(reqs)-1].Messages
	var order []string
	for _, m := range last {
		if m.Role == agent.RoleTool {
			order = append(order, m.ToolCallID)
		}
	}
	if !slices.Equal(order, []string{"call_1", "call_2"}) {
		t.Errorf("results in order %q, want the calls'", order)
	}
	for call, brief := range map[string]string{"call_1": "4411", "call_2": "5522"} {
		c := byCall[call]
		if !strings.Contains(c.Input, brief) || !strings.Contains(resultOf(last, call), c.ID.String()) {
			t.Errorf("%s: child input %q, result %q; want its own child's report", call, c.Input, resultOf(last, call))
		}
	}
}

// A delegation into a tree that has started its 50 runs starts nothing and
// says why, where the child would start, under the session's lock.
func TestADelegationIntoAFullTreeStartsNothing(t *testing.T) {
	f := newExecFixture(t, newScripted())
	d := f.delegation(t, "call_full")
	for i := range maxTreeRuns - 1 {
		f.mustExec(t, `INSERT INTO runs (id, team_id, session_id, parent_run_id, root_run_id, parent_tool_call, depth,
			agent_id, agent_name, user_id, status, input, token_budget, started_at, finished_at)
			SELECT gen_random_uuid(), p.team_id, p.session_id, p.id, p.root_run_id, $2, 1,
			       p.agent_id, p.agent_name, p.user_id, 'succeeded', 'earlier', 1000, now(), now()
			FROM runs p WHERE p.id = $1`, f.run, fmt.Sprintf("early_%d", i))
	}

	_, err := f.delegate(t, t.Context(), d)
	if !errors.Is(err, errTreeFull) {
		t.Fatalf("err = %v, want the tree's runs used", err)
	}
	if n := len(f.children(t, f.run)); n != maxTreeRuns-1 {
		t.Errorf("%d children, want the %d there were: nothing started", n, maxTreeRuns-1)
	}
	if reqs := f.model.requests(); len(reqs) != 0 {
		t.Errorf("the model was asked %d times; want no child to have run", len(reqs))
	}
}

// peaking counts the requests at work at once whose messages hold when. Each
// waits until together of them have arrived, or meetWithin passes, and then a
// while longer, so as many as can be at work at once are: most is together
// when the limit is together, more when it is more, and less, after
// meetWithin, when it is less. It counts Complete only: a loop that streamed
// would leave most at 0, and the tests that read it fail.
type peaking struct {
	agent.ModelClient
	when     string
	together int
	holdFor  time.Duration
	running  atomic.Int32
	most     atomic.Int32

	mu      sync.Mutex
	arrived int
	all     chan struct{}
}

func newPeaking(inner agent.ModelClient, when string, together int, holdFor time.Duration) *peaking {
	return &peaking{ModelClient: inner, when: when, together: together, holdFor: holdFor, all: make(chan struct{})}
}

func (p *peaking) Complete(ctx context.Context, req agent.Request) (agent.Response, error) {
	if strings.Contains(textOf(req.Messages), p.when) {
		n := p.running.Add(1)
		defer p.running.Add(-1)
		for {
			m := p.most.Load()
			if n <= m || p.most.CompareAndSwap(m, n) {
				break
			}
		}
		p.mu.Lock()
		if p.arrived++; p.arrived == p.together {
			close(p.all)
		}
		p.mu.Unlock()
		t := time.NewTimer(meetWithin)
		select {
		case <-p.all:
		case <-t.C:
		case <-ctx.Done():
		}
		t.Stop()
		time.Sleep(p.holdFor)
	}
	return p.ModelClient.Complete(ctx, req)
}

// More delegate calls in one turn than delegatesAtOnce, the SDK's batch, run
// that many at a time, and each answers its own call, in call order.
func TestMoreDelegatesInOneTurnThanRunAtOnceWaitForASlot(t *testing.T) {
	asked := delegatesAtOnce + 2
	var calls []agent.ToolCall
	turns := []turn{}
	for i := range asked {
		calls = append(calls, agent.ToolCall{
			ID: fmt.Sprintf("call_%d", i+1), Name: DelegateToolName,
			Arguments: json.RawMessage(fmt.Sprintf(`{"agent":"billing","objective":"Refund order %d.","output":"The refund id."}`, 4410+i)),
		})
	}
	turns = append(turns, turn{resp: agent.Response{
		Message: agent.Message{Role: agent.RoleAssistant, ToolCalls: calls},
		Finish:  agent.FinishToolCalls,
		Usage:   agent.Usage{InputTokens: 10, OutputTokens: 5},
	}})
	for range asked {
		turns = append(turns, answer("re_1", 1, 1))
	}
	turns = append(turns, answer("refunded all", 1, 1))
	f := newExecFixture(t, newScripted(turns...))
	f.teamLead(t)
	peak := newPeaking(f.model, "Refund order", delegatesAtOnce, 50*time.Millisecond)
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return peak, nil },
		agent.Endpoint{BaseURL: "http://model.test"})

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if m := peak.most.Load(); m != delegatesAtOnce {
		t.Errorf("at most %d delegates worked at once, want %d", m, delegatesAtOnce)
	}
	byCall := map[string]db.Run{}
	for _, c := range f.children(t, f.run) {
		byCall[startingCall(c)] = c
	}
	reqs := f.model.requests()
	last := reqs[len(reqs)-1].Messages
	var order []string
	for _, m := range last {
		if m.Role == agent.RoleTool {
			order = append(order, m.ToolCallID)
		}
	}
	var want []string
	for _, c := range calls {
		want = append(want, c.ID)
	}
	if !slices.Equal(order, want) {
		t.Errorf("results in order %q, want the calls' %q", order, want)
	}
	for i, call := range want {
		c, ok := byCall[call]
		if !ok || !strings.Contains(c.Input, fmt.Sprint(4410+i)) || !strings.Contains(resultOf(last, call), c.ID.String()) {
			t.Errorf("%s: want its own child's report", call)
		}
	}
}
