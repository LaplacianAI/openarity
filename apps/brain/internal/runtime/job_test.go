package runtime

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"
	"github.com/robfig/cron/v3"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// --- the schedule ---

// dbosParser is the parser DBOS builds, seconds first, so the constant is
// read here by the thing that will read it in the worker.
func dbosParser() cron.Parser {
	return cron.NewParser(cron.Second | cron.Minute | cron.Hour |
		cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
}

func TestTheSweepCronParsesWithTheParserDBOSBuilds(t *testing.T) {
	t.Parallel()

	schedule, err := dbosParser().Parse(sweepCron)
	if err != nil {
		t.Fatalf("sweepCron = %q does not parse: %v", sweepCron, err)
	}
	first := schedule.Next(time.Date(2026, 10, 1, 3, 7, 12, 0, time.UTC))
	if gap := schedule.Next(first).Sub(first); gap != time.Minute || first.Second() != 0 {
		t.Errorf("ticks at %v, %v apart; want the top of every minute", first, gap)
	}
}

func TestAFiveFieldCronIsRefused(t *testing.T) {
	t.Parallel()

	if _, err := dbosParser().Parse("* * * * *"); err == nil {
		t.Fatal("the five-field form parsed, so the six-field constant is not load-bearing")
	}
}

// A missed minute has no work of its own: the next sweep finds the same rows.
func TestTheSweepSpecIsWhatItClaims(t *testing.T) {
	t.Parallel()

	got := (&Job{}).schedule()
	want := dbos.ScheduleSpec{ScheduleName: sweepSchedule, Schedule: sweepCron, WorkflowName: sweepWorkflow}
	if got.ScheduleName != want.ScheduleName || got.Schedule != want.Schedule ||
		got.WorkflowName != want.WorkflowName || got.AutomaticBackfill {
		t.Errorf("schedule = %+v, want %+v without backfill", got, want)
	}
}

// A sweep that lets runs pile up behind a lost one is a sweep slower than a
// run's takeover: stale must be well past a heartbeat, and well under the
// time a person would wait.
func TestTheSweepWaitsLongerThanAHeartbeatButNotLongerThanItsGiveUp(t *testing.T) {
	t.Parallel()

	// A resumed parent carries on the children not beaten for
	// heartbeatLostAfter; it is resumed only after staleAfter, so its dead
	// worker's children, which beat with it, are past that by a beat at least.
	if staleAfter < 4*heartbeatEvery || staleAfter-heartbeatLostAfter <= heartbeatEvery {
		t.Errorf("heartbeat %v, a worker gives up after %v, the sweep takes over after %v",
			heartbeatEvery, heartbeatLostAfter, staleAfter)
	}
}

// --- a worker, for real ---

// dbosSchema is a DBOS system schema of the test's own, short enough for
// Postgres's 63 bytes whatever the test is called.
func dbosSchema(t *testing.T) string {
	return fmt.Sprintf("dbos_test_%08x", crc32.ChecksumIEEE([]byte(t.Name())))
}

func (f *execFixture) dbosConfig(t *testing.T, executor string) dbos.Config {
	return dbos.Config{
		AppName: "openarity-brain-test", DatabaseURL: f.dsn, DatabaseSchema: dbosSchema(t),
		ExecutorID: executor, Logger: quietLogger(),
	}
}

// worker launches a DBOS runtime that runs the job, and shuts it down with
// the test. The sweep is not scheduled: tests call sweepOnce when they mean it.
func (f *execFixture) worker(t *testing.T, executor string) (dbos.Context, *Job, func()) {
	t.Helper()
	return f.workerWith(t, executor, f.store)
}

// workerWith is worker over another store, such as one that fails on cue.
func (f *execFixture) workerWith(t *testing.T, executor string, store SweepStore) (dbos.Context, *Job, func()) {
	t.Helper()

	d, err := dbos.NewContext(context.WithoutCancel(t.Context()), f.dbosConfig(t, executor))
	if err != nil {
		t.Fatalf("dbos.NewContext: %v", err)
	}
	job := RunJob(f.exec, store, quietLogger())
	if _, err := job.Register(d); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := d.Launch(); err != nil {
		t.Fatalf("Launch: %v", err)
	}

	var once sync.Once
	stop := func() { once.Do(func() { _ = dbos.Shutdown(d, 5*time.Second) }) }
	t.Cleanup(stop)
	return d, job, stop
}

func (f *execFixture) dropDBOS(t *testing.T) {
	t.Helper()

	schema := dbosSchema(t)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), cleanupTimeout)
		defer cancel()
		if _, err := f.pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE"); err != nil {
			t.Errorf("drop %s: %v", schema, err)
		}
	})
}

func newJobFixture(t *testing.T, model *scripted) *execFixture {
	t.Helper()

	f := newExecFixture(t, model)
	f.dropDBOS(t)
	return f
}

// waitForStatus polls the run until it reaches status, failing after 20s.
func (f *execFixture) waitForStatus(t *testing.T, id uuid.UUID, status string) db.Run {
	t.Helper()

	deadline := time.Now().Add(20 * time.Second)
	for {
		r, err := f.store.GetRun(t.Context(), id)
		if err != nil {
			t.Fatalf("GetRun: %v", err)
		}
		if r.Status == status {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s is %s after 20s, want %s (error %s)", id, r.Status, status, deref(r.Error))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// --- the queue ---

func TestAnEnqueuedRunIsExecutedWithinSeconds(t *testing.T) {
	f := newJobFixture(t, newScripted(answer("42", 1, 1)))
	f.worker(t, "w1")
	client, err := dbos.NewClient(t.Context(), dbos.ClientConfig{
		DatabaseURL: f.dsn, AppName: "openarity-brain-test", DatabaseSchema: dbosSchema(t),
	})
	if err != nil {
		t.Fatalf("dbos.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = dbos.Shutdown(client, 5*time.Second) })

	start := time.Now()
	if err := NewEnqueuer(client, f.store, quietLogger()).Enqueue(t.Context(), f.run); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	r := f.waitForStatus(t, f.run, "succeeded")
	if took := time.Since(start); took > 10*time.Second || deref(r.Output) != "42" {
		t.Errorf("succeeded after %v with %q", took, deref(r.Output))
	}
	if deref(r.Worker) != "w1" {
		t.Errorf("run by %s, want the worker's own executor id", deref(r.Worker))
	}
}

// Someone at their computer waits for each line, so their queue is looked at
// far more often than once a second, by every worker that starts.
func TestTheLiveQueueIsReadTenTimesASecond(t *testing.T) {
	f := newJobFixture(t, newScripted(answer("42", 1, 1)))
	d, _, _ := f.worker(t, "w1")

	q, err := dbos.RetrieveQueue(d, LiveQueue)
	if err != nil || q.GetPollingInterval() != 100*time.Millisecond {
		t.Fatalf("the live queue is read every %v (%v), want a tenth of a second", q, err)
	}
	f.channelRun(t)
	f.answersAtAComputer(t)
	if err := (runQueue{places: f.store}).put(d, d, f.run, 0); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	f.waitForStatus(t, f.run, "succeeded")
	if w, err := dbos.ListWorkflows(d, dbos.WithFilterQueueName(LiveQueue)); err != nil || len(w) != 1 || w[0].ID != f.run.String() {
		t.Errorf("the live queue had %+v (%v), want the run", w, err)
	}
}

// The API's enqueue, a retried enqueue and the sweep's enqueue all name the
// workflow by the run, so none of them can start it twice.
func TestEnqueuingARunTwiceRunsItOnce(t *testing.T) {
	f := newJobFixture(t, newScripted(answer("42", 1, 1)))
	d, _, _ := f.worker(t, "w1")

	for range 2 {
		if err := (runQueue{places: f.store}).put(d, d, f.run, 0); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
	}
	f.waitForStatus(t, f.run, "succeeded")
	if err := (runQueue{places: f.store}).put(d, d, f.run, 0); err != nil {
		t.Fatalf("enqueue after it finished: %v", err)
	}
	time.Sleep(2 * time.Second)

	if n := len(f.model.requests()); n != 1 {
		t.Errorf("the model was called %d times, want once", n)
	}
	started := 0
	for _, e := range f.events(t) {
		if e.Kind == "started" {
			started++
		}
	}
	if started != 1 {
		t.Errorf("%d started events, want 1", started)
	}
}

// The API commits the row and enqueues after; a crash between the two leaves
// a run nothing will pick up but the sweep.
func TestTheSweepStartsARunWhoseEnqueueWasLost(t *testing.T) {
	f := newJobFixture(t, newScripted(answer("42", 1, 1)))
	_, job, _ := f.worker(t, "w1")
	f.mustExec(t, `UPDATE runs SET created_at = now() - interval '1 minute' WHERE id = $1`, f.run)

	if err := job.sweepOnce(t.Context()); err != nil {
		t.Fatalf("sweepOnce: %v", err)
	}

	f.waitForStatus(t, f.run, "succeeded")
}

func TestTheSweepLeavesARecentRunToItsEnqueue(t *testing.T) {
	f := newJobFixture(t, newScripted(answer("42", 1, 1)))
	_, job, _ := f.worker(t, "w1")

	if err := job.sweepOnce(t.Context()); err != nil {
		t.Fatalf("sweepOnce: %v", err)
	}
	time.Sleep(2 * time.Second)

	if r := f.row(t); r.Status != "queued" {
		t.Errorf("status = %s; a run created a moment ago was started by the sweep", r.Status)
	}
}

// --- a worker that dies ---

// interruptedScript is a run that calls a tool, then is mid-call to the model
// when its worker stops, and answers when resumed.
func interruptedScript() *scripted {
	return newScripted(callTool("c1", "nope", `{"q":1}`), blocked(), answer("done", 1, 1))
}

// killMidRun starts the run on worker a, waits until it is inside its second
// model call, and shuts a down. The run is left running with a's heartbeat,
// which is then aged past the takeover.
func (f *execFixture) killMidRun(t *testing.T) {
	t.Helper()

	a, _, stopA := f.worker(t, "worker-a")
	if err := (runQueue{places: f.store}).put(a, a, f.run, 0); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	for range 2 {
		if !f.model.waitForACall(t.Context()) {
			t.Fatal("the run never reached the model")
		}
	}
	stopA()

	r := f.row(t)
	if r.Status != "running" || deref(r.Worker) != "worker-a" {
		t.Fatalf("after worker-a stopped: status %s, worker %s; want running on worker-a", r.Status, deref(r.Worker))
	}
	// A heartbeat this stale means the run started, so was created, longer ago
	// still: a run is never stale and recent.
	f.mustExec(t, `UPDATE runs SET heartbeat_at = now() - interval '2 minutes',
	    created_at = now() - interval '5 minutes', started_at = now() - interval '5 minutes' WHERE id = $1`, f.run)
}

func TestTheSweepResumesAStalledRun(t *testing.T) {
	f := newJobFixture(t, interruptedScript())
	f.killMidRun(t)

	bd, b, _ := f.worker(t, "worker-b")
	if err := b.sweepOnce(t.Context()); err != nil {
		t.Fatalf("worker-b's sweep: %v", err)
	}

	// Resumed onto the run queue, not DBOS's internal one, which has no cap:
	// a takeover must not be a way past four runs a worker.
	st, err := dbos.ListWorkflows(bd, dbos.WithFilterWorkflowIDs(f.run.String()))
	if err != nil || len(st) != 1 || st[0].QueueName != RunQueue {
		t.Errorf("the resumed workflow is on %+v, %v; want %s", st, err, RunQueue)
	}

	r := f.waitForStatus(t, f.run, "succeeded")
	if deref(r.Output) != "done" || deref(r.Worker) != "worker-b" {
		t.Errorf("output %q on %s, want done on worker-b", deref(r.Output), deref(r.Worker))
	}
	got := kinds(f.events(t))
	resumed := 0
	for _, k := range got {
		if k == "resumed" {
			resumed++
		}
	}
	if resumed != 1 || got[0] != "started" {
		t.Errorf("events = %v, want started by worker-a and one resumed", got)
	}
}

// A deploy stops a worker in the middle of a run and starts another, which
// carries the run on as it starts: with no silence to wait out and no minute
// to come round.
func TestAStartingWorkerCarriesOnWhatTheOneBeforeItLeft(t *testing.T) {
	f := newJobFixture(t, interruptedScript())
	f.killMidRun(t)
	// As killMidRun leaves it but for the silence, and begun just before the
	// deploy: worker-a let go of it.
	f.mustExec(t, `UPDATE runs SET heartbeat_at = now(), created_at = now(), started_at = now() WHERE id = $1`, f.run)
	if n, err := f.store.LetGoOfRun(t.Context(), db.LetGoOfRunParams{ID: f.run, Worker: "worker-a", StaleSeconds: staleAfter.Seconds()}); err != nil || n != 1 {
		t.Fatalf("LetGoOfRun: %d, %v", n, err)
	}

	bd, b, _ := f.worker(t, "worker-b")
	if err := b.Start(bd); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if r := f.waitForStatus(t, f.run, "succeeded"); deref(r.Output) != "done" || deref(r.Worker) != "worker-b" {
		t.Errorf("output %q on %s, want done on worker-b", deref(r.Output), deref(r.Worker))
	}
}

// A run that answers someone at their computer is taken over in its own queue.
// In the other it might wait behind four long jobs.
func TestTheSweepResumesALiveRunInItsOwnQueue(t *testing.T) {
	f := newJobFixture(t, interruptedScript())
	f.channelRun(t)
	f.answersAtAComputer(t)
	f.killMidRun(t)

	bd, b, _ := f.worker(t, "worker-b")
	if err := b.sweepOnce(t.Context()); err != nil {
		t.Fatalf("worker-b's sweep: %v", err)
	}
	st, err := dbos.ListWorkflows(bd, dbos.WithFilterWorkflowIDs(f.run.String()))
	if err != nil || len(st) != 1 || st[0].QueueName != LiveQueue {
		t.Errorf("the resumed workflow is on %+v, %v; want %s", st, err, LiveQueue)
	}
	f.waitForStatus(t, f.run, "succeeded")
}

type runRecord struct {
	status, output string
	calls          []string
}

func recordOf(t *testing.T, f *execFixture) runRecord {
	t.Helper()

	r := f.row(t)
	out := runRecord{status: r.Status, output: deref(r.Output)}
	for _, e := range f.events(t) {
		if e.Kind == "tool_call" {
			p := payload[map[string]any](t, e)
			out.calls = append(out.calls, fmt.Sprint(p["name"], p["arguments"]))
		}
	}
	return out
}

// The spec's test of a takeover: what a reader of the record sees does not
// depend on whether a worker died under the run.
func TestAResumedRunEndsAsAnUninterruptedOne(t *testing.T) {
	var resumed, straight runRecord

	t.Run("resumed", func(t *testing.T) {
		f := newJobFixture(t, interruptedScript())
		f.killMidRun(t)
		_, b, _ := f.worker(t, "worker-b")
		if err := b.sweepOnce(t.Context()); err != nil {
			t.Fatalf("sweep: %v", err)
		}
		f.waitForStatus(t, f.run, "succeeded")
		resumed = recordOf(t, f)
	})
	t.Run("straight", func(t *testing.T) {
		f := newJobFixture(t, newScripted(callTool("c1", "nope", `{"q":1}`), answer("done", 1, 1)))
		d, _, _ := f.worker(t, "worker-a")
		if err := (runQueue{places: f.store}).put(d, d, f.run, 0); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
		f.waitForStatus(t, f.run, "succeeded")
		straight = recordOf(t, f)
	})

	if resumed.status != straight.status || resumed.output != straight.output || !slices.Equal(resumed.calls, straight.calls) {
		t.Errorf("resumed %+v, uninterrupted %+v", resumed, straight)
	}
}

// --- capacity ---

// gate holds every call until released, and counts how many it holds at once.
type gate struct {
	mu       sync.Mutex
	inFlight int
	most     int
	release  chan struct{}
}

func (g *gate) Complete(ctx context.Context, _ agent.Request) (agent.Response, error) {
	g.mu.Lock()
	g.inFlight++
	g.most = max(g.most, g.inFlight)
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.inFlight--
		g.mu.Unlock()
	}()

	select {
	case <-g.release:
	case <-ctx.Done():
		return agent.Response{}, ctx.Err()
	}
	return answer("ok", 1, 1).resp, nil
}

func (*gate) Stream(context.Context, agent.Request) (agent.Stream, error) {
	return nil, fmt.Errorf("these runs do not stream")
}

func (g *gate) counts() (now, most int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.inFlight, g.most
}

func TestTheWorkerRunsAtMostFourRunsAtOnce(t *testing.T) {
	f := newJobFixture(t, newScripted())
	g := &gate{release: make(chan struct{})}
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return g, nil },
		agent.Endpoint{BaseURL: "http://model.test"})
	d, _, _ := f.worker(t, "w1")

	runs := []uuid.UUID{f.run}
	for range runsPerWorker + 2 {
		runs = append(runs, f.anotherRun(t))
	}
	for _, id := range runs {
		if err := (runQueue{places: f.store}).put(d, d, id, 0); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
	}

	deadline := time.Now().Add(15 * time.Second)
	for now, _ := g.counts(); now < runsPerWorker; now, _ = g.counts() {
		if time.Now().After(deadline) {
			t.Fatalf("only %d runs reached the model", now)
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(2 * time.Second)
	if _, most := g.counts(); most != runsPerWorker {
		t.Errorf("%d runs at once, want %d", most, runsPerWorker)
	}

	close(g.release)
	for _, id := range runs {
		f.waitForStatus(t, id, "succeeded")
	}
}

// Long jobs hold every slot of the run queue, and someone at their computer is
// answered all the same.
func TestALiveRunWaitsBehindNoOtherWork(t *testing.T) {
	f := newJobFixture(t, newScripted())
	g := &gate{release: make(chan struct{})}
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return g, nil },
		agent.Endpoint{BaseURL: "http://model.test"})
	d, _, _ := f.worker(t, "w1")
	reach := func(want int) {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if now, _ := g.counts(); now == want {
				return
			} else if time.Now().After(deadline) {
				t.Fatalf("%d runs reached the model, want %d", now, want)
			}
		}
	}

	var long []uuid.UUID
	for range runsPerWorker {
		id := f.anotherRun(t)
		long = append(long, id)
		if err := (runQueue{places: f.store}).put(d, d, id, 0); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
	}
	reach(runsPerWorker)

	f.channelRun(t)
	f.answersAtAComputer(t)
	if err := (runQueue{places: f.store}).put(d, d, f.run, 0); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	reach(runsPerWorker + 1)

	close(g.release)
	for _, id := range append(long, f.run) {
		f.waitForStatus(t, id, "succeeded")
	}
}

// anotherRun is a run in a session of its own: an agent has one transcript in
// a conversation, so its runs working at once are in different conversations.
func (f *execFixture) anotherRun(t *testing.T) uuid.UUID {
	t.Helper()

	var session uuid.UUID
	if err := f.raw.QueryRow(t.Context(),
		`INSERT INTO sessions (team_id, kind) VALUES ($1, 'group') RETURNING id`, f.team).Scan(&session); err != nil {
		t.Fatalf("session: %v", err)
	}
	r, err := f.store.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), TeamID: f.team, SessionID: session, AgentID: f.agent, Input: runInput,
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	return r.ID
}

type sweepRows struct {
	taken     []db.TakeOverStaleRunsRow
	unstarted []db.ListUnstartedRunsRow
	// dueQuestions, and what expiring each does, by its id.
	dueQuestions []db.ListDueQuestionsRow
	dueErr       error
	expired      map[uuid.UUID]expiredQuestion
}

func (*sweepRows) InsertQueuedReply(context.Context, db.InsertQueuedReplyParams) (int64, error) {
	return 0, nil
}

func (*sweepRows) QueuePlace(context.Context, uuid.UUID) (db.QueuePlaceRow, error) {
	return db.QueuePlaceRow{}, nil
}

type expiredQuestion struct {
	ok    bool
	again *db.RequeueAnsweredRow
	err   error
}

func (*sweepRows) ListDueApprovals(context.Context, int32) ([]db.ListDueApprovalsRow, error) {
	return nil, nil
}

func (*sweepRows) ListDueRoomWaits(context.Context, db.ListDueRoomWaitsParams) ([]db.ListDueRoomWaitsRow, error) {
	return nil, nil
}

func (*sweepRows) PushRoomWait(context.Context, db.PushRoomWaitParams) (int64, error) { return 0, nil }

func (*sweepRows) ListParkedWithLostDelegates(context.Context, float64) ([]uuid.UUID, error) {
	return nil, nil
}

func (*sweepRows) WakeParked(context.Context, uuid.UUID) (db.WakeForReportRow, bool, error) {
	return db.WakeForReportRow{}, false, nil
}

func (s *sweepRows) ListDueQuestions(context.Context, int32) ([]db.ListDueQuestionsRow, error) {
	return s.dueQuestions, s.dueErr
}

func (s *sweepRows) ExpireQuestionOf(_ context.Context, id, _ uuid.UUID) (bool, *db.RequeueAnsweredRow, error) {
	e := s.expired[id]
	return e.ok, e.again, e.err
}

func (*sweepRows) InTx(context.Context, func(*db.Queries) error) error {
	return errors.New("the sweep has nothing to expire here")
}

func (s *sweepRows) TakeOverStaleRuns(context.Context, float64) ([]db.TakeOverStaleRunsRow, error) {
	return s.taken, nil
}

func (s *sweepRows) ListUnstartedRuns(context.Context, float64) ([]db.ListUnstartedRunsRow, error) {
	return s.unstarted, nil
}

// A run taken over is restarted by the same sweep, also one too young for the
// list of those nobody started, and one on that list too only once.
func TestASweepRestartsWhatItTookOver(t *testing.T) {
	t.Parallel()
	young, old := db.TakeOverStaleRunsRow{ID: uuid.New(), Attempt: 1}, db.TakeOverStaleRunsRow{ID: uuid.New(), Attempt: 3}
	j := RunJob(nil, &sweepRows{
		taken: []db.TakeOverStaleRunsRow{young, old}, unstarted: []db.ListUnstartedRunsRow{db.ListUnstartedRunsRow(old)},
	}, quietLogger())
	tried := map[uuid.UUID][]int32{}
	j.restart = func(id uuid.UUID, attempt int32) error {
		tried[id] = append(tried[id], attempt)
		return nil
	}
	if err := j.sweepOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(tried) != 2 || !slices.Equal(tried[young.ID], []int32{1}) || !slices.Equal(tried[old.ID], []int32{3}) {
		t.Errorf("restarted %v, want each once at its attempt", tried)
	}
}

// One run the sweep cannot restart must not strand the runs queued behind it
// until the next minute. Each is tried, and every failure is reported.
func TestOneRunThatCannotBeRestartedDoesNotHoldUpTheOthers(t *testing.T) {
	t.Parallel()

	queued := []db.ListUnstartedRunsRow{{ID: uuid.New()}, {ID: uuid.New(), Attempt: 2}, {ID: uuid.New()}}
	j := RunJob(nil, &sweepRows{unstarted: queued}, quietLogger())
	var tried []db.ListUnstartedRunsRow
	j.restart = func(id uuid.UUID, attempt int32) error {
		tried = append(tried, db.ListUnstartedRunsRow{ID: id, Attempt: attempt})
		if id == queued[0].ID {
			return errors.New("enqueue refused")
		}
		return nil
	}

	err := j.sweepOnce(t.Context())

	if !slices.Equal(tried, queued) {
		t.Errorf("tried %v, want every queued run, each at its attempt, %v", tried, queued)
	}
	if err == nil || !strings.Contains(err.Error(), "enqueue refused") {
		t.Errorf("sweepOnce = %v, want the failure reported", err)
	}
}

func TestTheSweepRestartsRunsThroughDBOS(t *testing.T) {
	t.Parallel()

	j := RunJob(nil, &sweepRows{}, quietLogger())
	if j.restart == nil {
		t.Fatal("RunJob left the sweep with nothing to restart runs with")
	}
}

// The sweep expires each question past its time and resumes the root only
// when nothing else of its tree waits; one that fails, or was answered
// meanwhile, holds up none of the others.
func TestTheSweepExpiresQuestionsAndResumesTheirRoots(t *testing.T) {
	t.Parallel()

	failing, answered, alone, beside := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	root := uuid.New()
	rows := &sweepRows{
		dueQuestions: []db.ListDueQuestionsRow{{ID: failing}, {ID: answered}, {ID: alone}, {ID: beside}},
		expired: map[uuid.UUID]expiredQuestion{
			failing: {err: errors.New("boom")},
			alone:   {ok: true, again: &db.RequeueAnsweredRow{ID: root, Attempt: 2}},
			beside:  {ok: true},
		},
	}
	j := RunJob(nil, rows, quietLogger())
	var resumed []db.RequeueAnsweredRow
	j.resume = func(id uuid.UUID, attempt int32) error {
		resumed = append(resumed, db.RequeueAnsweredRow{ID: id, Attempt: attempt})
		return nil
	}

	failed := j.expireQuestions(t.Context())
	if len(failed) != 1 || !strings.Contains(failed[0].Error(), failing.String()) {
		t.Errorf("failed = %v, want the one question that failed", failed)
	}
	if len(resumed) != 1 || resumed[0].ID != root || resumed[0].Attempt != 2 {
		t.Errorf("resumed %+v, want only the root nothing else holds", resumed)
	}

	rows.dueErr = errors.New("down")
	if failed := j.expireQuestions(t.Context()); len(failed) != 1 {
		t.Errorf("a list that fails = %v, want its one error", failed)
	}
}
