package runtime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// loads is a TeamLoad by run, for placing runs in the queue at will.
type loads struct {
	n   map[uuid.UUID]int64
	err error
}

func (l loads) TeamQueueLoad(_ context.Context, id uuid.UUID) (int64, error) { return l.n[id], l.err }

// A new run goes behind its team's runs already going; a resume goes ahead
// of every new run; a load that cannot be read leaves the run ahead of none.
func TestARunsPlaceInTheRunQueue(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	for _, tc := range []struct {
		name    string
		load    TeamLoad
		attempt int32
		want    uint
	}{
		{"a team with nothing going", loads{n: map[uuid.UUID]int64{id: 0}}, 0, 1},
		{"a team with four going", loads{n: map[uuid.UUID]int64{id: 4}}, 0, 5},
		{"a resume, whatever its team has going", loads{n: map[uuid.UUID]int64{id: 9}}, 2, 0},
		{"a load that cannot be read", loads{err: errors.New("db down")}, 0, 1},
		{"no load to read", nil, 0, 1},
	} {
		if got := priority(t.Context(), tc.load, id, tc.attempt); got != tc.want {
			t.Errorf("%s: priority %d, want %d", tc.name, got, tc.want)
		}
	}
}

// On DBOS itself, as priority assumes: a queue takes the lowest priority
// first and, at one priority, the oldest; 0, what every run once had, goes
// before 1.
func TestTheRunQueueTakesTheLowestPriorityThenTheOldest(t *testing.T) {
	f := newJobFixture(t, nil)
	d, err := dbos.NewContext(context.WithoutCancel(t.Context()), f.dbosConfig(t, "w1"))
	if err != nil {
		t.Fatalf("dbos.NewContext: %v", err)
	}
	var mu sync.Mutex
	var took []string
	all := make(chan struct{})
	order := func(_ dbos.Context, name string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		took = append(took, name)
		if len(took) == 4 {
			close(all)
		}
		return name, nil
	}
	if _, err := dbos.RegisterQueue(d, "order", dbos.WithWorkerConcurrency(1), dbos.WithPriorityEnabled()); err != nil {
		t.Fatalf("RegisterQueue: %v", err)
	}
	dbos.RegisterWorkflow(d, order, dbos.WithWorkflowName("order"))

	// Queued before the worker starts, so it chooses among all four.
	c := f.dbosClient(t)
	for _, w := range []struct {
		name     string
		priority uint
	}{{"older 3", 3}, {"1", 1}, {"0", 0}, {"newer 3", 3}} {
		if _, err := dbos.Enqueue[string](c, "order", "order", w.name, dbos.WithEnqueuePriority(w.priority)); err != nil {
			t.Fatalf("Enqueue %s: %v", w.name, err)
		}
		time.Sleep(5 * time.Millisecond) // distinct created_at
	}
	if err := d.Launch(); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	t.Cleanup(func() { _ = dbos.Shutdown(d, 5*time.Second) })

	select {
	case <-all:
	case <-time.After(callWait):
		t.Fatal("the queue took fewer than four in time")
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"0", "1", "older 3", "newer 3"}
	for i := range want {
		if took[i] != want[i] {
			t.Fatalf("taken in order %q, want %q", took, want)
		}
	}
}

// dbosClient is a DBOS client on the test's own schema, with no worker: what
// it queues waits.
func (f *execFixture) dbosClient(t *testing.T) dbos.Client {
	t.Helper()
	c, err := dbos.NewClient(t.Context(), dbos.ClientConfig{
		DatabaseURL: f.dsn, AppName: "openarity-brain-test", DatabaseSchema: dbosSchema(t),
	})
	if err != nil {
		t.Fatalf("dbos.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = dbos.Shutdown(c, 5*time.Second) })
	return c
}

// rootRun is another top-level run of the fixture's team, in a session of
// its own (one working top-level run a transcript), with status.
func (f *execFixture) rootRun(t *testing.T, status string) uuid.UUID {
	t.Helper()
	var session uuid.UUID
	f.mustScan(t, `INSERT INTO sessions (team_id, kind) VALUES ($1, 'group') RETURNING id`, []any{f.team}, &session)
	run, err := f.store.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), TeamID: f.team, SessionID: session, AgentID: f.agent, Input: runInput,
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	switch status {
	case "running":
		f.mustExec(t, `UPDATE runs SET status = 'running', worker = 'w1', heartbeat_at = now(), started_at = now() WHERE id = $1`, run.ID)
	case "waiting":
		f.mustExec(t, `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now() WHERE id = $1`, run.ID)
	case "succeeded":
		f.mustExec(t, `UPDATE runs SET status = 'succeeded', started_at = now(), finished_at = now() WHERE id = $1`, run.ID)
	}
	return run.ID
}

// The load is the team's other root runs queued or running: not one that
// waits on a person, has finished, or is another team's, and not the run
// itself.
func TestATeamsLoadCountsItsRunsQueuedOrRunning(t *testing.T) {
	f := newExecFixture(t, nil)
	other := newExecFixture(t, nil)
	for _, s := range []string{"running", "running", "queued", "waiting", "succeeded"} {
		f.rootRun(t, s)
	}
	other.rootRun(t, "running")

	if n, err := f.store.TeamQueueLoad(t.Context(), f.run); err != nil || n != 3 {
		t.Errorf("load %d (%v), want 3: two running and one queued besides it", n, err)
	}
	if n, err := other.store.TeamQueueLoad(t.Context(), other.run); err != nil || n != 1 {
		t.Errorf("the other team's load %d (%v), want its own 1", n, err)
	}
	if n, err := f.store.TeamQueueLoad(t.Context(), uuid.New()); err != nil || n != 0 {
		t.Errorf("a run that is not there: %d (%v), want 0", n, err)
	}
	if p := priority(t.Context(), f.store, other.run, 0); p >= priority(t.Context(), f.store, f.run, 0) {
		t.Errorf("a team with 1 going at %d, one with 3 at %d: want the first taken first",
			p, priority(t.Context(), f.store, f.run, 0))
	}
}

// How many runs are ahead is DBOS's own order: lower priority, or equal and
// older. A run's queued check waits on its own queue, delayed, and is ahead
// of nobody.
func TestARunInTheQueueCountsOnlyTheRunsAheadOfIt(t *testing.T) {
	f := newJobFixture(t, nil)
	c := f.dbosClient(t)
	older, busy, newer, resumed := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	l := loads{n: map[uuid.UUID]int64{older: 0, busy: 3, newer: 0}}
	for _, id := range []uuid.UUID{older, busy, newer} {
		if err := enqueue(c, l, id, 0); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := enqueue(c, l, resumed, 1); err != nil {
		t.Fatalf("enqueue the resume: %v", err)
	}

	for _, tc := range []struct {
		name string
		id   uuid.UUID
		want int
	}{
		{"the oldest new run: the resume", older, 1},
		{"a newer one at its priority: the resume and the older", newer, 2},
		{"its busy team's: all three", busy, 3},
	} {
		ahead, waiting, err := aheadOf(c, tc.id)
		if err != nil || !waiting || ahead != tc.want {
			t.Errorf("%s: %d ahead, waiting %v (%v); want %d, waiting", tc.name, ahead, waiting, err, tc.want)
		}
	}
	if _, waiting, err := aheadOf(c, uuid.New()); err != nil || waiting {
		t.Errorf("a run not in the queue waits: %v (%v)", waiting, err)
	}
	if _, waiting, _ := aheadOf(c, resumed); waiting {
		t.Error("a resume counted as a first attempt waiting")
	}

	checks, err := dbos.ListWorkflows(c, dbos.WithFilterQueueName(queuedQueue), dbos.WithFilterLoadInput(false))
	if err != nil {
		t.Fatalf("ListWorkflows: %v", err)
	}
	if len(checks) != 3 {
		t.Fatalf("%d queued checks, want one per new run", len(checks))
	}
	for _, w := range checks {
		if w.Status != dbos.WorkflowStatusDelayed {
			t.Errorf("check %s is %s, want delayed: it holds no slot meanwhile", w.ID, w.Status)
		}
	}
}

// queuedOnAChannel makes the fixture's run one a person's message on a
// channel started, still queued in DBOS (no worker), with a job to say so.
func (f *execFixture) queuedOnAChannel(t *testing.T) (*Job, dbos.Client, *kicks) {
	t.Helper()
	var session, channel, user, message uuid.UUID
	f.mustScan(t, `SELECT session_id FROM runs WHERE id = $1`, []any{f.run}, &session)
	f.mustScan(t, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'telegram', 'bot') RETURNING id`,
		[]any{f.team}, &channel)
	f.mustExec(t, `UPDATE sessions SET channel_id = $1, provider_ref = '42' WHERE id = $2`, channel, session)
	f.mustScan(t, `INSERT INTO users (issuer, subject) VALUES ('dev', 'ann') RETURNING id`, nil, &user)
	f.mustScan(t, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text)
		VALUES ($1, $2, $3, 'ext-1', 'status?') RETURNING id`, []any{channel, session, user}, &message)
	f.mustExec(t, `UPDATE runs SET reply_to_channel = true, message_id = $2 WHERE id = $1`, f.run, message)

	c := f.dbosClient(t)
	if err := enqueue(c, f.store, f.run, 0); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	k := &kicks{}
	j := RunJob(f.exec, f.store, quietLogger())
	j.kick = func(_ dbos.Client, id uuid.UUID) error { return k.kick(id) }
	return j, c, k
}

// queuedReplies is the run's queued lines: their text, and the message each
// answers.
func (f *execFixture) queuedReplies(t *testing.T) (texts []string, inReplyTo []uuid.UUID) {
	t.Helper()
	rows, err := f.pool.Query(t.Context(),
		`SELECT text, in_reply_to FROM replies WHERE run_id = $1 AND kind = 'queued' ORDER BY id`, f.run)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var text string
		var to uuid.UUID
		if err := rows.Scan(&text, &to); err != nil {
			t.Fatal(err)
		}
		texts, inReplyTo = append(texts, text), append(inReplyTo, to)
	}
	return texts, inReplyTo
}

// A run still waiting for a slot says so once, in reply to its message, and
// its reply is sent at once.
func TestARunStillQueuedSaysSoOnce(t *testing.T) {
	f := newJobFixture(t, nil)
	j, c, k := f.queuedOnAChannel(t)
	for range 2 {
		if err := j.sayQueued(t.Context(), c, f.run); err != nil {
			t.Fatalf("sayQueued: %v", err)
		}
	}
	texts, to := f.queuedReplies(t)
	var message uuid.UUID
	f.mustScan(t, `SELECT message_id FROM runs WHERE id = $1`, []any{f.run}, &message)
	if len(texts) != 1 || texts[0] != "You're next in line. I'll start as soon as a slot frees." || to[0] != message {
		t.Errorf("queued lines %q answering %v, want one, next in line, answering %s", texts, to, message)
	}
	if n := len(k.got()); n != 1 {
		t.Errorf("kicked %d times, want once: the second write did nothing", n)
	}
	var said int
	f.mustScan(t, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'said'`, []any{f.run}, &said)
	if said != 0 {
		t.Errorf("said %d, want none: the line is not one of the run's replies", said)
	}
}

// What says nothing: a run that started meanwhile (still in the queue's
// record, but running), one no longer in the queue, one that answers no
// channel (the dashboard), and one no message started.
func TestARunNotWaitingForASlotSaysNothing(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, f *execFixture){
		"started": func(t *testing.T, f *execFixture) {
			f.mustExec(t, `UPDATE runs SET status = 'running', worker = 'w1', heartbeat_at = now(), started_at = now() WHERE id = $1`, f.run)
		},
		"not in the queue": func(t *testing.T, f *execFixture) {
			f.mustExec(t, `UPDATE `+dbosSchema(t)+`.workflow_status SET status = 'PENDING' WHERE workflow_uuid = $1`, f.run.String())
		},
		"answers no channel": func(t *testing.T, f *execFixture) {
			f.mustExec(t, `UPDATE runs SET reply_to_channel = false WHERE id = $1`, f.run)
		},
		"no message started it": func(t *testing.T, f *execFixture) {
			f.mustExec(t, `UPDATE runs SET message_id = NULL WHERE id = $1`, f.run)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newJobFixture(t, nil)
			j, c, k := f.queuedOnAChannel(t)
			change(t, f)
			if err := j.sayQueued(t.Context(), c, f.run); err != nil {
				t.Fatalf("sayQueued: %v", err)
			}
			if texts, _ := f.queuedReplies(t); len(texts) != 0 || len(k.got()) != 0 {
				t.Errorf("queued lines %q, kicked %d; want none", texts, len(k.got()))
			}
		})
	}
}

// End to end, on a worker: a run taken at once has finished long before its
// check runs, 5 s on, and the check says nothing.
func TestARunTakenAtOnceSaysNothingOfAQueue(t *testing.T) {
	f := newJobFixture(t, newScripted(answer("42", 1, 1)))
	f.worker(t, "w1")
	_, _, _ = f.queuedOnAChannel(t)

	f.waitForStatus(t, f.run, "succeeded")
	h, err := dbos.RetrieveWorkflow[string](f.dbosClient(t), "queued:"+f.run.String())
	if err != nil {
		t.Fatalf("RetrieveWorkflow: %v", err)
	}
	if _, err := h.GetResult(dbos.WithHandleTimeout(queuedAfter + callWait)); err != nil {
		t.Fatalf("the check: %v", err)
	}
	if texts, _ := f.queuedReplies(t); len(texts) != 0 {
		t.Errorf("queued lines %q, want none for a run taken at once", texts)
	}
}
