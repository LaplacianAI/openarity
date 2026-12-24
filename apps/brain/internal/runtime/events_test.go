package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

const (
	worker         = "w1"
	cleanupTimeout = 30 * time.Second
)

// liveSchema is a migrated database of the test's own, a plain connection
// into it for the statements no query is generated for, and its DSN.
func liveSchema(t *testing.T) (*store.Store, *pgx.Conn, string) {
	t.Helper()

	dsn := storetest.Migrated(t, migrateDSN)
	s, err := store.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect to the test database: %v", err)
	}
	t.Cleanup(s.Close)
	raw, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect to the test database: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.WithoutCancel(t.Context())) })
	return s, raw, dsn
}

func migrateDSN(ctx context.Context, dsn string) error {
	s, err := store.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer s.Close()
	_, err = s.Migrate(ctx)
	return err
}

// heldRun is a run this worker has claimed, in a schema of its own.
type heldRun struct {
	store *store.Store
	raw   *pgx.Conn
	id    uuid.UUID
}

func newHeldRun(t *testing.T) heldRun {
	t.Helper()

	s, raw, _ := liveSchema(t)
	team, err := s.CreateTeam(t.Context(), "platform")
	if err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}

	var agentID, sessionID uuid.UUID
	if err := raw.QueryRow(t.Context(), `
		INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'triage', 'test/model', 1024, 'react', 5) RETURNING id`, team.ID).Scan(&agentID); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	if err := raw.QueryRow(t.Context(),
		`INSERT INTO sessions (team_id, kind) VALUES ($1, 'group') RETURNING id`, team.ID).Scan(&sessionID); err != nil {
		t.Fatalf("insert session: %v", err)
	}

	run, err := s.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), TeamID: team.ID, SessionID: sessionID, AgentID: agentID, Input: "triage the bug reports",
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if _, err := s.ClaimRun(t.Context(), db.ClaimRunParams{ID: run.ID, Worker: worker, WallClockSeconds: 3600}); err != nil {
		t.Fatalf("ClaimRun: %v", err)
	}
	return heldRun{store: s, raw: raw, id: run.ID}
}

func (h heldRun) events(t *testing.T) []db.RunEvent {
	t.Helper()

	got, err := h.store.ListRunEvents(t.Context(), db.ListRunEventsParams{RunID: h.id, PageSize: 1000})
	if err != nil {
		t.Fatalf("ListRunEvents: %v", err)
	}
	return got
}

func kinds(events []db.RunEvent) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.Kind
	}
	return out
}

func payload[T any](t *testing.T, e db.RunEvent) T {
	t.Helper()

	var out T
	if err := json.Unmarshal(e.Payload, &out); err != nil {
		t.Fatalf("decode %s payload %s: %v", e.Kind, e.Payload, err)
	}
	return out
}

// stops records every cause record hands to stop.
type stops struct {
	mu     sync.Mutex
	causes []error
}

func (s *stops) stop(cause error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.causes = append(s.causes, cause)
}

func (s *stops) all() []error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.causes)
}

// feed sends events through record one by one, as the SDK does, and waits
// until record says it has drained them. A send or the wait that takes longer
// than five seconds is a recorder that stopped reading.
func feed(t *testing.T, s EventStore, runID uuid.UUID, events ...agent.Event) *stops {
	t.Helper()
	return feedWithin(t, s, runID, maxTokens, events...)
}

// feedWithin is feed for a run with a budget of its own.
func feedWithin(t *testing.T, s EventStore, runID uuid.UUID, budget int64, events ...agent.Event) *stops {
	t.Helper()
	return feedAs(t, s, runID, budget, false, events...)
}

// feedStreaming is feed for a run whose text is recorded, a builder's.
func feedStreaming(t *testing.T, s EventStore, runID uuid.UUID, events ...agent.Event) *stops {
	t.Helper()
	return feedAs(t, s, runID, maxTokens, true, events...)
}

func feedAs(t *testing.T, s EventStore, runID uuid.UUID, budget int64, streams bool, events ...agent.Event) *stops {
	t.Helper()

	st := &stops{}
	ch := make(chan agent.Event)
	done := record(t.Context(), s, runID, Lineage{Worker: worker}, newSoftLines(budget, 0, 0), streams, nil, ch, nil, st.stop, nil, nil)
	for _, e := range events {
		select {
		case ch <- e:
		case <-time.After(5 * time.Second):
			t.Fatalf("the recorder stopped reading at %T", e)
		}
	}
	close(ch)

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the recorder never said it had drained")
	}
	return st
}

func wantNoStop(t *testing.T, st *stops) {
	t.Helper()

	if got := st.all(); len(got) != 0 {
		t.Errorf("the run was stopped: %v", got)
	}
}

// --- what is stored ---

type toolResult struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Output     string `json:"output"`
	Error      string `json:"error"`
	Truncated  bool   `json:"truncated"`
	DurationMS int64  `json:"duration_ms"`
}

func TestEachSDKEventBecomesItsRow(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)

	st := feed(t, h.store, h.id,
		agent.StepEvent{Step: 1},
		agent.ToolCallEvent{ID: "call-1", Name: "web__fetch", Arguments: json.RawMessage(`{"url":"https://example.com"}`)},
		agent.ToolResultEvent{ID: "call-1", Name: "web__fetch", Output: "<html>", Err: "status 503", Duration: 1500 * time.Millisecond},
		agent.UsageEvent{Model: "claude-sonnet", Usage: agent.Usage{InputTokens: 120, OutputTokens: 30, CachedInputTokens: 100}},
	)
	wantNoStop(t, st)

	got := h.events(t)
	if want := []string{"step", "tool_call", "tool_result", "usage"}; !slices.Equal(kinds(got), want) {
		t.Fatalf("kinds = %v, want %v", kinds(got), want)
	}

	if step := payload[map[string]int](t, got[0]); step["step"] != 1 {
		t.Errorf("step payload = %s", got[0].Payload)
	}

	call := payload[map[string]any](t, got[1])
	if call["id"] != "call-1" || call["name"] != "web__fetch" ||
		call["arguments"] != `{"url":"https://example.com"}` || call["truncated"] != false {
		t.Errorf("tool_call payload = %s", got[1].Payload)
	}

	result := payload[toolResult](t, got[2])
	want := toolResult{ID: "call-1", Name: "web__fetch", Output: "<html>", Error: "status 503", DurationMS: 1500}
	if result != want {
		t.Errorf("tool_result = %+v, want %+v", result, want)
	}

	usage := payload[map[string]any](t, got[3])
	if usage["model"] != "claude-sonnet" || usage["input_tokens"] != 120.0 || usage["output_tokens"] != 30.0 ||
		usage["cached_input_tokens"] != 100.0 || usage["spent"] != 60.0 {
		// 20 fresh, 100 cached as 10, and 30 written.
		t.Errorf("usage payload = %s", got[3].Payload)
	}
	if _, ok := usage["cache_write_tokens"]; ok {
		t.Errorf("a call that wrote nothing to the cache says it did: %s", got[3].Payload)
	}
}

// A call that wrote to the provider's cache says how much on its row, and its
// writes, already in its input, count against the budget in full.
func TestACacheWriteIsOnTheUsageRowAndSpentInFull(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		usage agent.Usage
		spent float64
	}{
		// 40,337 read, none of it cached, and 7 written out.
		"a miss": {agent.Usage{InputTokens: 40_337, OutputTokens: 7, CacheWriteTokens: 40_188}, 40_344},
		// 8,354 fresh (the 8,299 written among them), 21,246 cached as
		// 2,124, and 7 out: the write is not counted a second time.
		"a hit that also wrote": {agent.Usage{
			InputTokens: 29_600, OutputTokens: 7, CachedInputTokens: 21_246, CacheWriteTokens: 8_299,
		}, 10_485},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHeldRun(t)
			st := feed(t, h.store, h.id, agent.UsageEvent{Model: "claude-sonnet", Usage: tc.usage})
			wantNoStop(t, st)

			usage := payload[map[string]any](t, h.events(t)[0])
			if usage["cache_write_tokens"] != float64(tc.usage.CacheWriteTokens) ||
				usage["input_tokens"] != float64(tc.usage.InputTokens) || usage["spent"] != tc.spent {
				t.Errorf("usage payload = %v, want %+v spent as %v", usage, tc.usage, tc.spent)
			}
		})
	}
}

// A pattern's own step left out is a row of its own, saying what and why, so
// the trace can show that the answer stood without its review. Against the
// real table, whose check names every kind a row may be.
func TestASkippedStepBecomesItsRow(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)
	long := strings.Repeat("x", maxEventText+100)
	st := feed(t, h.store, h.id,
		agent.SkippedEvent{Step: 2, What: "critique", Reason: "reflecting on cycle 1: the reflecting call did not submit a critique"},
		agent.SkippedEvent{Step: 1, What: "plan", Reason: long},
	)
	wantNoStop(t, st)

	got := h.events(t)
	if want := []string{"skipped", "skipped"}; !slices.Equal(kinds(got), want) {
		t.Fatalf("kinds = %v, want %v", kinds(got), want)
	}
	first := payload[map[string]any](t, got[0])
	if first["step"] != 2.0 || first["what"] != "critique" ||
		first["reason"] != "reflecting on cycle 1: the reflecting call did not submit a critique" {
		t.Errorf("skipped payload = %s", got[0].Payload)
	}
	// A reason is the model client's words, and may be long: it is cut as a
	// tool's output is.
	if reason, _ := payload[map[string]any](t, got[1])["reason"].(string); len(reason) >= len(long) {
		t.Errorf("a %d-byte reason was stored whole", len(reason))
	}
}

// Text arrives a token at a time; storing it would be a row per token for
// what the transcript already holds whole.
func TestTextIsNotStored(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)

	st := feed(t, h.store, h.id, agent.TextEvent{Delta: "Hel"}, agent.TextEvent{Delta: "lo"})
	wantNoStop(t, st)
	if got := h.events(t); len(got) != 0 {
		t.Errorf("events = %v, want none", kinds(got))
	}
}

func TestALargeToolResultIsCutAndSaysSo(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)
	// One byte, then two-byte runes, so 64 KiB falls inside a rune.
	output := "a" + strings.Repeat("é", 35<<10)

	st := feed(t, h.store, h.id, agent.ToolResultEvent{ID: "c", Name: "read", Output: output})
	wantNoStop(t, st)

	got := payload[toolResult](t, h.events(t)[0])
	switch {
	case !got.Truncated:
		t.Error("truncated = false for 70 KiB of output")
	case len(got.Output) > maxEventText || len(got.Output) < maxEventText-utf8.UTFMax:
		t.Errorf("stored %d bytes, want just under %d", len(got.Output), maxEventText)
	case !utf8.ValidString(got.Output) || !strings.HasPrefix(output, got.Output):
		t.Error("the stored output is not a clean prefix of the original")
	}
}

func TestAnOutputAtTheLimitIsNotCut(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)
	output := strings.Repeat("a", maxEventText)

	feed(t, h.store, h.id, agent.ToolResultEvent{ID: "c", Name: "read", Output: output})

	got := payload[toolResult](t, h.events(t)[0])
	if got.Truncated || got.Output != output {
		t.Errorf("truncated = %v, %d bytes; want the whole %d", got.Truncated, len(got.Output), maxEventText)
	}
}

func TestALargeErrorOrArgumentsAreCutToo(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)
	big := strings.Repeat("x", maxEventText+10)

	st := feed(t, h.store, h.id,
		agent.ToolCallEvent{ID: "c", Name: "write", Arguments: json.RawMessage(`"` + big + `"`)},
		agent.ToolResultEvent{ID: "c", Name: "write", Output: "ok", Err: big},
	)
	wantNoStop(t, st)

	got := h.events(t)
	call := payload[struct {
		Arguments string `json:"arguments"`
		Truncated bool   `json:"truncated"`
	}](t, got[0])
	if !call.Truncated || len(call.Arguments) > maxEventText {
		t.Errorf("tool_call: truncated %v, %d bytes", call.Truncated, len(call.Arguments))
	}
	result := payload[toolResult](t, got[1])
	if !result.Truncated || len(result.Error) > maxEventText || result.Output != "ok" {
		t.Errorf("tool_result: truncated %v, error %d bytes, output %q", result.Truncated, len(result.Error), result.Output)
	}
}

// Postgres refuses \u0000 in jsonb, so a tool that prints a NUL would fail
// the append and stop the run over a byte nobody needs.
func TestANULInAToolsOutputDoesNotStopTheRun(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)

	st := feed(t, h.store, h.id,
		agent.ToolCallEvent{ID: "c", Name: "read", Arguments: json.RawMessage("{\"path\":\"a\x00b\"}")},
		agent.ToolResultEvent{ID: "c", Name: "read", Output: "before\x00after", Err: "x\x00y"},
	)
	wantNoStop(t, st)

	got := h.events(t)
	if len(got) != 2 {
		t.Fatalf("events = %v, want both", kinds(got))
	}
	if result := payload[toolResult](t, got[1]); result.Output != "before�after" || result.Error != "x�y" {
		t.Errorf("tool_result = %+v, want each NUL as U+FFFD", result)
	}
}

// A model's arguments are whatever it wrote, and a half-written object is
// still worth seeing when working out why its call failed.
func TestArgumentsThatAreNotJSONAreStoredAsWritten(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)

	st := feed(t, h.store, h.id, agent.ToolCallEvent{ID: "c", Name: "read", Arguments: json.RawMessage(`{"path": "/tm`)})
	wantNoStop(t, st)

	if call := payload[map[string]any](t, h.events(t)[0]); call["arguments"] != `{"path": "/tm` {
		t.Errorf("arguments = %v", call["arguments"])
	}
}

// --- the budget ---

func usage(in, out int) agent.UsageEvent {
	return agent.UsageEvent{Model: "m", Usage: agent.Usage{InputTokens: in, OutputTokens: out}}
}

func TestUsagePastTheBudgetStopsTheRun(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)

	st := feed(t, h.store, h.id, usage(400_000, 200_000), usage(300_000, 100_001))

	if got := st.all(); len(got) != 1 || !errors.Is(got[0], ErrBudget) {
		t.Fatalf("stops = %v, want one ErrBudget", got)
	}
	// The usage that went over is recorded, so the run's history shows why.
	got := h.events(t)
	if last := payload[map[string]any](t, got[len(got)-1]); last["spent"] != 1_000_001.0 {
		t.Errorf("the last usage says spent %v, want 1000001", last["spent"])
	}
}

// A run that rereads its context from the provider's cache pays about a
// tenth for it, and its budget counts it so: 1.1M read and written, 800,000
// of it cached, is 380,000 spent, well inside the million.
func TestCachedInputCountsAsATenthAgainstTheBudget(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)
	cached := usage(900_000, 200_000)
	cached.Usage.CachedInputTokens = 800_000

	wantNoStop(t, feed(t, h.store, h.id, cached))
	got := h.events(t)
	last := payload[map[string]any](t, got[len(got)-1])
	if last["spent"] != 380_000.0 || last["cached_input_tokens"] != 800_000.0 {
		t.Errorf("the usage says spent %v and cached %v, want 380000 and 800000",
			last["spent"], last["cached_input_tokens"])
	}
}

func TestUsageExactlyAtTheBudgetDoesNotStopTheRun(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)

	wantNoStop(t, feed(t, h.store, h.id, usage(600_000, 400_000)))
}

// An agent's own budget replaces the default in both directions: a smaller
// one stops the run sooner, a larger one lets it carry on past a million.
func TestARunsOwnBudgetIsTheLimit(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		budget int64
		spend  agent.UsageEvent
		stops  bool
	}{
		"past a small budget": {1000, usage(600, 401), true},
		"exactly at it":       {1000, usage(600, 400), false},
		"past the default":    {2_000_000, usage(1_500_000, 0), false},
		"past a large budget": {2_000_000, usage(1_500_000, 500_001), true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHeldRun(t)
			st := feedWithin(t, h.store, h.id, tc.budget, tc.spend)
			if got := st.all(); tc.stops != (len(got) == 1 && errors.Is(got[0], ErrBudget)) {
				t.Errorf("budget %d, spent %d: stops = %v, want stopped %v",
					tc.budget, tc.spend.Usage.InputTokens+tc.spend.Usage.OutputTokens, got, tc.stops)
			}
		})
	}
}

// A resumed run is a new process with nothing in memory; what it has spent
// is the row's.
func TestUsageCarriesOnFromWhatWasSpentBeforeAResume(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)
	if _, err := h.raw.Exec(t.Context(),
		`UPDATE runs SET input_tokens = 900000, output_tokens = 99000 WHERE id = $1`, h.id); err != nil {
		t.Fatalf("spend before the resume: %v", err)
	}

	st := feed(t, h.store, h.id, usage(1500, 500))
	if got := st.all(); len(got) != 1 || !errors.Is(got[0], ErrBudget) {
		t.Errorf("stops = %v, want ErrBudget after 999000 + 2000", got)
	}
}

// Events still in flight when the budget runs out are recorded: the run is
// stopping, not lost.
func TestARunStoppedForItsBudgetStillRecordsWhatFollows(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)

	feed(t, h.store, h.id, usage(1_000_001, 0), agent.ToolResultEvent{ID: "c", Name: "read", Output: "late"})

	if got := kinds(h.events(t)); !slices.Equal(got, []string{"usage", "tool_result"}) {
		t.Errorf("events = %v, want the late result recorded", got)
	}
}

// --- a lost run ---

// counting is an EventStore that counts what reaches it.
type counting struct {
	EventStore
	mu      sync.Mutex
	appends int
	usages  int
}

func (c *counting) AppendRunEvent(ctx context.Context, arg db.AppendRunEventParams) (int32, error) {
	c.mu.Lock()
	c.appends++
	c.mu.Unlock()
	return c.EventStore.AppendRunEvent(ctx, arg)
}

func (c *counting) AddRunUsage(ctx context.Context, arg db.AddRunUsageParams) (int64, error) {
	c.mu.Lock()
	c.usages++
	c.mu.Unlock()
	return c.EventStore.AddRunUsage(ctx, arg)
}

func (h heldRun) takenOver(t *testing.T) {
	t.Helper()

	if _, err := h.raw.Exec(t.Context(), `UPDATE runs SET worker = 'w2' WHERE id = $1`, h.id); err != nil {
		t.Fatalf("take over: %v", err)
	}
}

func TestAnAppendForALostRunStopsWithErrLostRun(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)
	h.takenOver(t)
	c := &counting{EventStore: h.store}

	st := feed(t, c, h.id, agent.StepEvent{Step: 1}, agent.StepEvent{Step: 2}, usage(10, 10))

	if got := st.all(); len(got) != 1 || !errors.Is(got[0], ErrLostRun) {
		t.Errorf("stops = %v, want one ErrLostRun", got)
	}
	// Once lost, every write would be refused; the recorder reads on so the
	// SDK never blocks, and asks nothing more of the database.
	if c.appends != 1 || c.usages != 0 {
		t.Errorf("after losing the run: %d appends, %d usage writes; want 1 and 0", c.appends, c.usages)
	}
	if got := h.events(t); len(got) != 0 {
		t.Errorf("the lost worker wrote %v", kinds(got))
	}
}

func TestUsageForALostRunStopsWithErrLostRun(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)
	h.takenOver(t)

	st := feed(t, h.store, h.id, usage(10, 10))
	if got := st.all(); len(got) != 1 || !errors.Is(got[0], ErrLostRun) {
		t.Errorf("stops = %v, want ErrLostRun", got)
	}
	var spent int64
	if err := h.raw.QueryRow(t.Context(), `SELECT input_tokens + output_tokens FROM runs WHERE id = $1`, h.id).Scan(&spent); err != nil || spent != 0 {
		t.Errorf("spent = %d, %v; want nothing counted by the worker that lost it", spent, err)
	}
}

// --- failures of ours ---

type failing struct{ err error }

func (f failing) AppendRunEvent(context.Context, db.AppendRunEventParams) (int32, error) {
	return 0, f.err
}

func (f failing) AppendPostEvent(context.Context, db.AppendRunEventParams, string, string) (int32, error) {
	return 0, f.err
}

func (f failing) AddRunUsage(context.Context, db.AddRunUsageParams) (int64, error) {
	return 0, f.err
}

func (f failing) ConsumeSteer(context.Context, uuid.UUID) error { return f.err }

// A run whose history cannot be written is stopped with the reason, which is
// not a lost run: nothing else holds it.
func TestAFailedWriteStopsTheRunWithItsReason(t *testing.T) {
	down := errors.New("connection reset by peer")

	st := feed(t, failing{err: down}, uuid.New(), agent.StepEvent{Step: 1}, usage(1, 1))

	got := st.all()
	if len(got) != 2 {
		t.Fatalf("stops = %v, want one per failed write", got)
	}
	for _, cause := range got {
		if !errors.Is(cause, down) || errors.Is(cause, ErrLostRun) {
			t.Errorf("stop(%v), want %v and not a lost run", cause, down)
		}
	}
}

func TestTheRecorderDrainsEverythingBeforeItSaysDone(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)
	events := make([]agent.Event, 50)
	for i := range events {
		events[i] = agent.StepEvent{Step: i + 1}
	}

	feed(t, h.store, h.id, events...)

	if got := len(h.events(t)); got != 50 {
		t.Errorf("%d events stored when done closed, want 50", got)
	}
}

// steering records which runs took a steer, and nothing else.
type steering struct {
	failing
	mu   sync.Mutex
	took []uuid.UUID
}

func (s *steering) ConsumeSteer(_ context.Context, runID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.took = append(s.took, runID)
	return s.err
}

// A steer the run reads is the message behind it taken: one per steer, and
// nothing written for it beside.
func TestASteerTheRunReadsTakesItsMessage(t *testing.T) {
	t.Parallel()

	s := &steering{}
	run := uuid.New()
	st := feed(t, s, run, agent.SteerEvent{Text: "Asha: also check staging"}, agent.SteerEvent{Text: "Ben: and prod"})
	if got := st.all(); len(got) != 0 {
		t.Fatalf("stopped: %v", got)
	}
	if len(s.took) != 2 || s.took[0] != run || s.took[1] != run {
		t.Fatalf("took %v, want the run twice", s.took)
	}
}

func TestASteerThatCannotBeRecordedStopsTheRun(t *testing.T) {
	t.Parallel()

	down := errors.New("connection reset by peer")
	st := feed(t, &steering{failing: failing{err: down}}, uuid.New(), agent.SteerEvent{Text: "hi"})
	if got := st.all(); len(got) != 1 || !errors.Is(got[0], down) {
		t.Fatalf("stops = %v, want the failure", got)
	}
}

// A script's calls are stored with the run_code call that made them.
func TestAScriptsCallsAreStoredWithTheirParent(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)
	st := feed(t, h.store, h.id,
		agent.ToolCallEvent{ID: "c1", Name: agent.RunCodeToolName, Arguments: json.RawMessage(`{"source":"x"}`)},
		agent.ToolCallEvent{ID: "c1#1", Name: "crm", Arguments: json.RawMessage(`{}`), ParentID: "c1"},
		agent.ToolResultEvent{ID: "c1#1", Name: "crm", Output: "ok", ParentID: "c1"},
		agent.ToolResultEvent{ID: "c1", Name: agent.RunCodeToolName, Output: `{"status":"ok"}`},
	)
	wantNoStop(t, st)
	got := h.events(t)
	if len(got) != 4 {
		t.Fatalf("%d events", len(got))
	}
	for i, want := range []string{"", "c1", "c1", ""} {
		p := payload[map[string]any](t, got[i])
		if parent, _ := p["parent"].(string); parent != want {
			t.Errorf("event %d parent = %q, want %q: %s", i, parent, want, got[i].Payload)
		}
	}
}

// Work held outside the loop's calls, as a resume's catch-up is, counts as
// an open call until released, kept apart from the loop's calls whatever
// their ids: the oldest of all is when the run became busy.
func TestHeldWorkIsBusyUntilReleased(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	b := newBusyCalls(func() time.Time { return now })
	release := b.hold()
	held := now
	now = now.Add(time.Second)
	b.track(agent.ToolCallEvent{ID: "catch-up", Name: "crm"})
	if began, busy := b.oldest(); !busy || !began.Equal(held) {
		t.Errorf("oldest = %v, %v; want the held work's start", began, busy)
	}
	release()
	release()
	if began, busy := b.oldest(); !busy || !began.Equal(held.Add(time.Second)) {
		t.Errorf("after release, oldest = %v, %v; want the call's start", began, busy)
	}
	b.track(agent.ToolResultEvent{ID: "catch-up"})
	if _, busy := b.oldest(); busy {
		t.Error("busy with nothing open")
	}

	// Two held at once: each release ends its own.
	first, second := b.hold(), b.hold()
	first()
	first()
	if _, busy := b.oldest(); !busy {
		t.Error("the second hold ended with the first, released twice")
	}
	second()
	if _, busy := b.oldest(); busy {
		t.Error("busy with both released")
	}
}
