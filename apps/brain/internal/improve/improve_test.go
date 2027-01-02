package improve

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

func TestMain(m *testing.M) { os.Exit(storetest.Main(m)) }

// fakeModel answers every call with the next reply in line, and records
// what it was asked.
type fakeModel struct {
	mu      sync.Mutex
	replies []reply
	asked   []agent.Request
	// onAsk runs inside a call, for a test that changes the world meanwhile.
	onAsk func()
	// usage is what each call spends; zero is 120 in and 30 out.
	usage agent.Usage
}

type reply struct {
	text  string
	err   error
	calls []agent.ToolCall
}

func (f *fakeModel) Complete(_ context.Context, req agent.Request) (agent.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, req)
	if f.onAsk != nil {
		f.onAsk()
	}
	if len(f.replies) == 0 {
		return agent.Response{}, errors.New("the fake model has no reply left")
	}
	r := f.replies[0]
	f.replies = f.replies[1:]
	if r.err != nil {
		return agent.Response{}, r.err
	}
	return agent.Response{
		Message: agent.Message{Role: agent.RoleAssistant, Content: []agent.Content{{Type: agent.ContentText, Text: r.text}}, ToolCalls: r.calls},
		Usage:   f.spends(),
	}, nil
}

func (f *fakeModel) spends() agent.Usage {
	if f.usage == (agent.Usage{}) {
		return agent.Usage{InputTokens: 120, OutputTokens: 30}
	}
	return f.usage
}

func (*fakeModel) Stream(context.Context, agent.Request) (agent.Stream, error) {
	return nil, errors.New("not streamed")
}

type world struct {
	store   *store.Store
	raw     *pgx.Conn
	team    uuid.UUID
	user    uuid.UUID
	channel uuid.UUID
	agent   uuid.UUID
	model   *fakeModel
	checker *Checker
}

func newWorld(t *testing.T) *world {
	t.Helper()
	dsn := storetest.Migrated(t, func(ctx context.Context, dsn string) error {
		s, err := store.New(ctx, dsn)
		if err != nil {
			return err
		}
		defer s.Close()
		_, err = s.Migrate(ctx)
		return err
	})
	s, err := store.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(s.Close)
	raw, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.WithoutCancel(t.Context())) })

	w := &world{store: s, raw: raw, model: &fakeModel{}}
	w.scan(t, &w.team, `INSERT INTO teams (name) VALUES ('support') RETURNING id`)
	w.scan(t, &w.user, `INSERT INTO users (issuer, subject) VALUES ('dev', 'someone') RETURNING id`)
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin')`, w.team, w.user)
	w.scan(t, &w.channel, `SELECT id FROM channels WHERE team_id = $1 LIMIT 1`, w.team)
	w.scan(t, &w.agent, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'support-bot', 'test/model', 1024, 'react', 5) RETURNING id`, w.team)
	w.exec(t, `INSERT INTO team_settings (team_id, model_name, model_max_tokens, improvement, improvement_since)
		VALUES ($1, 'team/model', 2000, true, now() - interval '1 day')`, w.team)

	judge := NewJudge(func(agent.Endpoint) (agent.ModelClient, error) { return w.model, nil }, agent.Endpoint{})
	w.checker = NewChecker(s, judge, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return w
}

func (w *world) scan(t *testing.T, dst any, sql string, args ...any) {
	t.Helper()
	if err := w.raw.QueryRow(t.Context(), sql, args...).Scan(dst); err != nil {
		t.Fatalf("%s: %v", strings.Fields(sql)[0:3], err)
	}
}

func (w *world) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := w.raw.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (w *world) session(t *testing.T) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	w.scan(t, &id, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, $3, 'group') RETURNING id`,
		w.team, w.channel, uuid.NewString())
	return id
}

func (w *world) say(t *testing.T, session uuid.UUID, text string) {
	t.Helper()
	w.exec(t, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text, sender_name)
		VALUES ($1, $2, $3, $4, $5, 'Asha')`, w.channel, session, w.user, uuid.NewString(), text)
}

// finished is a top-level run of support-bot that ended ago, with its
// finished event in the session's stream.
func (w *world) finished(t *testing.T, session uuid.UUID, ago string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	w.exec(t, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, input, output, status,
		started_at, finished_at)
		VALUES ($1, $2, $3, $1, $4, 'support-bot', 'refund order 42', 'Done, refunded.', 'succeeded',
		now() - $5::interval - interval '1 minute', now() - $5::interval)`, id, w.team, session, w.agent, ago)
	w.exec(t, `INSERT INTO run_events (run_id, seq, kind, payload, session_id) VALUES
		($1, 1, 'started', '{"tools":["orders__lookup"],"skills":["refunds"]}', $2),
		($1, 2, 'tool_call', '{"name":"orders__lookup","arguments":"{\"id\":42}"}', $2),
		($1, 3, 'tool_result', '{"name":"orders__lookup","output":"order 42: paid"}', $2),
		($1, 4, 'finished', '{"status":"succeeded"}', $2)`, id, session)
	return id
}

func (w *world) settled(t *testing.T) []uuid.UUID {
	t.Helper()
	rows, err := w.store.ListSettledRuns(t.Context(), db.ListSettledRunsParams{SettleSeconds: int32(settleAfter.Seconds()), PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	var ids []uuid.UUID
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

func has(ids []uuid.UUID, id uuid.UUID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

const (
	goodAnswer   = `{"asked":[{"part":"refund the order","delivered":"yes"}],"verdict":"done","missed":"","why":"it refunded","implicit":"none"}`
	partlyAnswer = `{"asked":[{"part":"refund","delivered":"yes"},{"part":"confirm","delivered":"no"}],"verdict":"partly","missed":"did not confirm the order id","why":"half","implicit":"correction"}`
)

// What the brain answered itself, as a yes that it took, is no work of an agent's: nobody judges it, and it
// says nothing of what the agent uses.
func TestAnAnswerOfTheBrainsIsNotJudged(t *testing.T) {
	w := newWorld(t)
	s := w.session(t)
	did, own := w.finished(t, s, "20 minutes"), w.finished(t, s, "20 minutes")
	w.exec(t, `UPDATE runs SET started_at = NULL WHERE id = $1`, own)
	if got := w.settled(t); !has(got, did) || has(got, own) {
		t.Errorf("to be judged are %v, want %s and not %s", got, did, own)
	}
	recent, err := w.store.ListAgentRecentRuns(t.Context(), db.ListAgentRecentRunsParams{AgentID: &w.agent, PageSize: 10})
	if err != nil || !has(recent, did) || has(recent, own) {
		t.Errorf("its recent runs are %v, %v; want %s and not %s", recent, err, did, own)
	}
}

// A run settles when a person writes again after it, or ten minutes pass;
// only top-level, finished, non-builder runs of teams with it on, since it
// went on, and only once.
func TestWhichRunsSettle(t *testing.T) {
	w := newWorld(t)
	s := w.session(t)

	old := w.finished(t, s, "11 minutes")
	fresh := w.finished(t, w.session(t), "1 minute")
	answered := w.finished(t, s, "1 minute")
	w.say(t, s, "no, the other order")

	builder := w.finished(t, w.session(t), "11 minutes")
	w.exec(t, `UPDATE runs SET builder = true WHERE id = $1`, builder)
	running := w.finished(t, w.session(t), "11 minutes")
	w.exec(t, `UPDATE runs SET status = 'running', finished_at = NULL, worker = 'w1', heartbeat_at = now() WHERE id = $1`, running)
	before := w.finished(t, w.session(t), "2 days")
	judged := w.finished(t, w.session(t), "11 minutes")
	w.exec(t, `INSERT INTO run_outcomes (run_id, team_id, verdict, model, sampled, digest) VALUES ($1, $2, 'done', 'm', false, 'skipped')`, judged, w.team)
	child := uuid.New()
	w.exec(t, `INSERT INTO runs (id, team_id, session_id, root_run_id, parent_run_id, parent_tool_call, depth, agent_name, input, status, finished_at)
		VALUES ($1, $2, $3, $4, $4, 'call-1', 1, 'support-bot', 'x', 'succeeded', now() - interval '1 hour')`, child, w.team, s, old)

	got := w.settled(t)
	for name, tc := range map[string]struct {
		id   uuid.UUID
		want bool
	}{
		"ten minutes passed": {old, true}, "written to since": {answered, true}, "too fresh": {fresh, false},
		"a builder run": {builder, false}, "still running": {running, false}, "before it went on": {before, false},
		"already judged": {judged, false}, "a delegate": {child, false},
	} {
		if has(got, tc.id) != tc.want {
			t.Errorf("%s: settled = %v, want %v", name, has(got, tc.id), tc.want)
		}
	}

	w.exec(t, `UPDATE team_settings SET improvement = false WHERE team_id = $1`, w.team)
	if len(w.settled(t)) != 0 {
		t.Error("a team with improvement off had runs settled")
	}
}

// A check reads the run, the conversation around it and its trace, and
// stores the verdict; a bad one is queued for its digest.
func TestACheckStoresTheVerdict(t *testing.T) {
	w := newWorld(t)
	s := w.session(t)
	w.say(t, s, "please refund order 42")
	run := w.finished(t, s, "11 minutes")
	w.say(t, s, "you did not confirm the order id")
	w.model.replies = []reply{{text: partlyAnswer}}

	if err := w.checker.Check(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	o, err := w.store.GetRunOutcome(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if o.Verdict != "partly" || o.Implicit != "correction" || o.Missed != "did not confirm the order id" ||
		o.Digest != digestPending || o.Model != "team/model" || o.InputTokens != 120 {
		t.Errorf("outcome = %+v", o)
	}
	asked := w.model.asked[0]
	user := asked.Messages[0].Text()
	for _, want := range []string{"please refund order 42", "refund order 42", "orders__lookup", "Done, refunded.", "you did not confirm the order id"} {
		if !strings.Contains(user, want) {
			t.Errorf("the judge was not shown %q:\n%s", want, user)
		}
	}
	if asked.OutputSchema == nil || asked.OutputSchema.Name != "outcome" || asked.Model.Name != "team/model" {
		t.Errorf("asked = %+v", asked)
	}

	// Judged once: a second check of the same run writes nothing new.
	w.model.replies = []reply{{text: goodAnswer}}
	if err := w.checker.Check(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if o2, _ := w.store.GetRunOutcome(t.Context(), run); o2.Verdict != "partly" {
		t.Errorf("a second check replaced the verdict: %s", o2.Verdict)
	}
}

// The judge model wins over the team's when set.
func TestTheJudgeModelIsUsed(t *testing.T) {
	w := newWorld(t)
	w.exec(t, `UPDATE team_settings SET judge_model_name = 'small/judge', judge_model_max_tokens = 500 WHERE team_id = $1`, w.team)
	run := w.finished(t, w.session(t), "11 minutes")
	w.model.replies = []reply{{text: goodAnswer}}
	if err := w.checker.Check(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if w.model.asked[0].Model.Name != "small/judge" {
		t.Errorf("judged on %s", w.model.asked[0].Model.Name)
	}
	if o, _ := w.store.GetRunOutcome(t.Context(), run); o.Digest != digestSkipped && !Sampled(run, 10) {
		t.Errorf("a good run outside the sample was queued: %s", o.Digest)
	}
}

// An answer that is nonsense is stored as cant_tell with its reason, so the
// run is not judged again and again: asking again would not mend it.
func TestAnUnusableAnswerIsCantTell(t *testing.T) {
	for name, text := range map[string]string{
		"not json":        "I think it went fine",
		"unknown verdict": `{"asked":[],"verdict":"great","missed":"","why":"","implicit":"none"}`,
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			run := w.finished(t, w.session(t), "11 minutes")
			w.model.replies = []reply{{text: text}}
			if err := w.checker.Check(t.Context(), run); err != nil {
				t.Fatal(err)
			}
			o, err := w.store.GetRunOutcome(t.Context(), run)
			if err != nil {
				t.Fatal(err)
			}
			if o.Verdict != verdictCantTell || o.Error == nil || len(w.model.asked) != 1 {
				t.Errorf("outcome = %+v after %d calls, want cant_tell with its reason after 1", o, len(w.model.asked))
			}
		})
	}
}

// A model that cannot be reached is not a verdict: nothing is stored and
// the step is tried again; only once the tries run out is the run given up
// on, as cant_tell with the failure.
func TestAnUnreachableModelIsTriedAgainThenGivenUp(t *testing.T) {
	w := newWorld(t)
	run := w.finished(t, w.session(t), "11 minutes")
	w.model.replies = []reply{{err: errors.New("503")}, {text: goodAnswer}}
	if err := w.checker.Check(t.Context(), run); err == nil {
		t.Fatal("a 503 was not returned to be tried again")
	}
	if _, err := w.store.GetRunOutcome(t.Context(), run); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("a 503 was stored as the outcome: %v", err)
	}
	if err := w.checker.Check(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if o, _ := w.store.GetRunOutcome(t.Context(), run); o.Verdict != verdictDone {
		t.Errorf("verdict = %s after the second try", o.Verdict)
	}

	// Within its first day, a run whose tries all failed is left for the
	// next hour: an outage loses no judgement.
	gone := w.finished(t, w.session(t), "11 minutes")
	if err := w.checker.GiveUp(t.Context(), gone, errors.New("503, five times")); err == nil {
		t.Fatal("a run of eleven minutes was given up on")
	}
	if _, err := w.store.GetRunOutcome(t.Context(), gone); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("an early give-up wrote an outcome: %v", err)
	}
	w.checker.now = func() time.Time { return time.Now().Add(giveUpAfter) }
	if err := w.checker.GiveUp(t.Context(), gone, errors.New("503, five times")); err != nil {
		t.Fatal(err)
	}
	o, err := w.store.GetRunOutcome(t.Context(), gone)
	if err != nil || o.Verdict != verdictCantTell || o.Error == nil || !strings.Contains(*o.Error, "503, five times") {
		t.Errorf("given up = %+v, err %v", o, err)
	}
	// Giving up on a run judged meanwhile changes nothing.
	if err := w.checker.GiveUp(t.Context(), run, errors.New("late")); err != nil {
		t.Fatal(err)
	}
	if o, _ := w.store.GetRunOutcome(t.Context(), run); o.Verdict != verdictDone || o.Error != nil {
		t.Errorf("giving up overwrote a verdict: %+v", o)
	}
}

// A 👎 committing at the moment the outcome is recorded: its reopen found
// no outcome to reopen, so the record must see the 👎 itself. The vote
// lock makes the record wait for it; without the lock it counts nothing
// yet committed and the run judged good is lost to the sample.
func TestADownGivenAsTheOutcomeIsRecordedIsSeen(t *testing.T) {
	w := newWorld(t)
	w.exec(t, `UPDATE team_settings SET improvement_sample_share = 0 WHERE team_id = $1`, w.team)
	run := w.finished(t, w.session(t), "11 minutes")
	w.model.replies = []reply{{text: goodAnswer}}

	tx, err := w.raw.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	q := db.New(tx)
	if err := q.LockRunVotes(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if _, err := q.UpsertRunFeedback(t.Context(), db.UpsertRunFeedbackParams{
		RunID: run, TeamID: w.team, UserID: w.user, Value: "down", Via: "dashboard",
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.ReopenRunDigest(t.Context(), run); err != nil {
		t.Fatal(err)
	}

	checked := make(chan error, 1)
	go func() { checked <- w.checker.Check(t.Context(), run) }()
	time.Sleep(300 * time.Millisecond) // the check reaches its record
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-checked; err != nil {
		t.Fatal(err)
	}
	if o, _ := w.store.GetRunOutcome(t.Context(), run); o.Verdict != verdictDone || o.Digest != digestPending {
		t.Errorf("outcome = %s, digest %s; want done and pending for the 👎", o.Verdict, o.Digest)
	}
}

func TestACheckWithNoModelSaysSo(t *testing.T) {
	w := newWorld(t)
	w.exec(t, `UPDATE team_settings SET model_name = NULL, model_max_tokens = NULL WHERE team_id = $1`, w.team)
	run := w.finished(t, w.session(t), "11 minutes")
	if err := w.checker.Check(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	o, err := w.store.GetRunOutcome(t.Context(), run)
	if err != nil || o.Verdict != verdictCantTell || o.Error == nil || len(w.model.asked) != 0 {
		t.Errorf("outcome = %+v, err %v, calls %d", o, err, len(w.model.asked))
	}
}

// Turned off between the sweep and the check: nothing is called or stored.
func TestACheckAfterTurningOffDoesNothing(t *testing.T) {
	w := newWorld(t)
	run := w.finished(t, w.session(t), "11 minutes")
	w.exec(t, `UPDATE team_settings SET improvement = false WHERE team_id = $1`, w.team)
	w.model.replies = []reply{{text: goodAnswer}}
	if err := w.checker.Check(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if _, err := w.store.GetRunOutcome(t.Context(), run); !errors.Is(err, pgx.ErrNoRows) || len(w.model.asked) != 0 {
		t.Errorf("a check ran for a team with improvement off: err %v, calls %d", err, len(w.model.asked))
	}
}

const digestAnswerText = `{"agents":[{"agent":"support-bot","summary":"Asked to refund an order; refunded without confirming which order.","went":"wrong",
 "signature":{"part":"instructions","target":"","cause":"skipped_step","behaviour":"refunded before confirming the order"}}]}`

// A pending digest writes one row per custom agent and is done; a second
// run of it writes nothing.
func TestADigestWritesOnce(t *testing.T) {
	w := newWorld(t)
	run := w.finished(t, w.session(t), "11 minutes")
	w.model.replies = []reply{{text: partlyAnswer}, {text: digestAnswerText}}
	if err := w.checker.Check(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	pending, err := w.store.ListPendingDigests(t.Context(), 10)
	if err != nil || len(pending) != 1 || pending[0].RunID != run {
		t.Fatalf("pending = %+v, err %v", pending, err)
	}
	if err := w.checker.Digest(t.Context(), run, 0); err != nil {
		t.Fatal(err)
	}
	rows, err := w.store.ListRunDigests(t.Context(), run)
	if err != nil || len(rows) != 1 || rows[0].AgentID != w.agent || rows[0].Cause != "skipped_step" || rows[0].Part != "instructions" {
		t.Fatalf("digests = %+v, err %v", rows, err)
	}
	if o, _ := w.store.GetRunOutcome(t.Context(), run); o.Digest != digestDone {
		t.Errorf("digest = %s, want done", o.Digest)
	}
	if !strings.Contains(w.model.asked[1].Messages[0].Text(), "support-bot") {
		t.Error("the digest was not told which agents to digest")
	}

	if err := w.checker.Digest(t.Context(), run, 0); err != nil {
		t.Fatal(err)
	}
	if rows, _ := w.store.ListRunDigests(t.Context(), run); len(rows) != 1 || len(w.model.asked) != 2 {
		t.Errorf("a second digest ran: %d rows, %d calls", len(rows), len(w.model.asked))
	}
}

// A digest the model cannot reach is tried again, then skipped, not
// retried for ever; an unusable answer is skipped at once. A member's 👎
// reopens it, in a new round, and it runs again; the old round does not.
func TestAFailedDigestIsSkippedAndReopenedByADown(t *testing.T) {
	w := newWorld(t)
	run := w.finished(t, w.session(t), "11 minutes")
	w.model.replies = []reply{{text: partlyAnswer}, {err: errors.New("503")}}
	if err := w.checker.Check(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if err := w.checker.Digest(t.Context(), run, 0); err == nil {
		t.Fatal("a 503 was not returned to be tried again")
	}
	if o, _ := w.store.GetRunOutcome(t.Context(), run); o.Digest != digestPending {
		t.Fatalf("digest = %s after a 503, want still pending", o.Digest)
	}
	if err := w.checker.SkipDigest(t.Context(), run, 0, errors.New("503, five times")); err == nil {
		t.Fatal("a digest judged moments ago was skipped")
	}
	if o, _ := w.store.GetRunOutcome(t.Context(), run); o.Digest != digestPending {
		t.Fatalf("digest = %s after an early skip, want still pending", o.Digest)
	}
	w.checker.now = func() time.Time { return time.Now().Add(giveUpAfter) }
	if err := w.checker.SkipDigest(t.Context(), run, 0, errors.New("503, five times")); err != nil {
		t.Fatal(err)
	}
	if o, _ := w.store.GetRunOutcome(t.Context(), run); o.Digest != digestSkipped {
		t.Fatalf("digest = %s after giving up, want skipped", o.Digest)
	}

	if _, err := w.store.GiveRunFeedback(t.Context(), db.UpsertRunFeedbackParams{
		RunID: run, TeamID: w.team, UserID: w.user, Value: "down", Via: "cli",
	}); err != nil {
		t.Fatal(err)
	}
	pending, _ := w.store.ListPendingDigests(t.Context(), 10)
	if len(pending) != 1 || pending[0].DigestRound != 1 {
		t.Fatalf("pending = %+v, want the run in round 1", pending)
	}
	calls := len(w.model.asked)
	if err := w.checker.Digest(t.Context(), run, 0); err != nil || len(w.model.asked) != calls {
		t.Fatalf("round 0 ran again after round 1 began: err %v, %d calls", err, len(w.model.asked)-calls)
	}
	w.model.replies = []reply{{text: "not the schema"}}
	if err := w.checker.Digest(t.Context(), run, 1); err != nil {
		t.Fatal(err)
	}
	if o, _ := w.store.GetRunOutcome(t.Context(), run); o.Digest != digestSkipped {
		t.Fatalf("digest = %s after an unusable answer, want skipped", o.Digest)
	}

	if _, err := w.store.GiveRunFeedback(t.Context(), db.UpsertRunFeedbackParams{
		RunID: run, TeamID: w.team, UserID: w.user, Value: "down", Via: "cli",
	}); err != nil {
		t.Fatal(err)
	}
	w.model.replies = []reply{{text: digestAnswerText}}
	if err := w.checker.Digest(t.Context(), run, 2); err != nil {
		t.Fatal(err)
	}
	if rows, _ := w.store.ListRunDigests(t.Context(), run); len(rows) != 1 {
		t.Errorf("the reopened digest wrote %d rows", len(rows))
	}
}

// A digest reopened while one was in flight: the one in flight must not
// write, since the round it read is gone; the new round's digest will.
func TestADigestOfAnOldRoundWritesNothing(t *testing.T) {
	w := newWorld(t)
	run := w.finished(t, w.session(t), "11 minutes")
	w.exec(t, `INSERT INTO run_outcomes (run_id, team_id, verdict, model, sampled, digest, digest_round)
		VALUES ($1, $2, 'partly', 'm', false, 'pending', 0)`, run, w.team)

	w.model.replies = []reply{{text: digestAnswerText}}
	w.model.onAsk = func() {
		w.exec(t, `UPDATE run_outcomes SET digest_round = 1 WHERE run_id = $1`, run)
	}
	if err := w.checker.Digest(t.Context(), run, 0); err != nil {
		t.Fatal(err)
	}
	if rows, _ := w.store.ListRunDigests(t.Context(), run); len(rows) != 0 {
		t.Errorf("a digest of round 0 wrote %d rows after round 1 began", len(rows))
	}
	if o, _ := w.store.GetRunOutcome(t.Context(), run); o.Digest != digestPending {
		t.Errorf("digest = %s, want still pending for round 1", o.Digest)
	}
}

// The sweep reads both queues: settled runs and pending digests.
func TestTheSweepFindsWork(t *testing.T) {
	w := newWorld(t)
	run := w.finished(t, w.session(t), "11 minutes")
	if got := w.settled(t); !has(got, run) {
		t.Fatalf("settled = %v", got)
	}
	w.exec(t, `INSERT INTO run_outcomes (run_id, team_id, verdict, model, sampled, digest) VALUES ($1, $2, 'wrong', 'm', false, 'pending')`, run, w.team)
	if got := w.settled(t); has(got, run) {
		t.Error("a judged run settled again")
	}
	if p, _ := w.store.ListPendingDigests(t.Context(), 10); len(p) != 1 {
		t.Errorf("pending = %+v", p)
	}
}
