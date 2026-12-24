package runtime

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

// places is a Places by run, for placing runs in the queue at will: a run
// it does not know says nothing.
type places struct {
	n    map[uuid.UUID]int64
	live bool
	err  error
}

func (l places) QueuePlace(_ context.Context, id uuid.UUID) (db.QueuePlaceRow, error) {
	if l.err != nil {
		return db.QueuePlaceRow{}, l.err
	}
	n, ok := l.n[id]
	if !ok {
		return db.QueuePlaceRow{}, pgx.ErrNoRows
	}
	return db.QueuePlaceRow{Load: n, Says: true, Live: l.live}, nil
}

// A new run goes behind its team's runs already going, at most maxTeamLoad
// of them; a resume goes ahead of every new run and checks nothing; a place
// that cannot be read puts the run at 1 and still checks. One that answers
// someone at their computer has a queue of its own, resumed as well.
func TestARunsPlaceInTheRunQueue(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	going := func(n int64) places { return places{n: map[uuid.UUID]int64{id: n}} }
	for _, tc := range []struct {
		name    string
		places  Places
		attempt int32
		want    queuePlace
	}{
		{"a team with nothing going", going(0), 0, queuePlace{RunQueue, 1, true}},
		{"a team with four going", going(4), 0, queuePlace{RunQueue, 5, true}},
		{"a team at the cap", going(maxTeamLoad), 0, queuePlace{RunQueue, maxTeamLoad + 1, true}},
		{"a team past the cap", going(maxTeamLoad + 1), 0, queuePlace{RunQueue, maxTeamLoad + 1, true}},
		{"a team far past it", going(50), 0, queuePlace{RunQueue, maxTeamLoad + 1, true}},
		{"a resume, whatever its team has going", going(9), 2, queuePlace{RunQueue, 0, false}},
		{"a run that is not there", places{}, 0, queuePlace{RunQueue, 1, false}},
		{"a place that cannot be read", places{err: errors.New("db down")}, 0, queuePlace{RunQueue, 1, true}},
		{"nothing to read places by", nil, 0, queuePlace{RunQueue, 1, true}},
		{"for someone at their computer", places{n: map[uuid.UUID]int64{id: 2}, live: true}, 0, queuePlace{LiveQueue, 3, false}},
		{"for them, resumed", places{n: map[uuid.UUID]int64{id: 2}, live: true}, 1, queuePlace{LiveQueue, 0, false}},
	} {
		q := runQueue{places: tc.places, logger: quietLogger()}
		if got := q.place(t.Context(), id, tc.attempt); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// The line says how many are ahead, in words that fit the number, and never
// how long.
func TestAQueuedLineCountsTheRunsAhead(t *testing.T) {
	t.Parallel()
	for ahead, want := range map[int]string{
		0: "You're next in line. I'll start as soon as a slot frees.",
		1: "You're in line behind 1 run. I'll start as soon as a slot frees.",
		7: "You're in line behind 7 runs. I'll start as soon as a slot frees.",
	} {
		if got := queuedLine(ahead); got != want {
			t.Errorf("queuedLine(%d) = %q, want %q", ahead, got, want)
		}
	}
}

// On DBOS itself, as runQueue.place assumes: a queue takes the lowest priority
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
		storetest.Park(t, f.raw, run.ID)
	case "succeeded":
		f.mustExec(t, `UPDATE runs SET status = 'succeeded', started_at = now(), finished_at = now() WHERE id = $1`, run.ID)
	}
	return run.ID
}

// A run's place counts the team's other root runs queued or running: not
// one that waits on a person, has finished, or is another team's, and not
// the run itself. It says only for a run a message started on a channel.
func TestARunsPlaceCountsItsTeamsRunsQueuedOrRunning(t *testing.T) {
	f := newJobFixture(t, nil)
	other := newExecFixture(t, nil)
	for _, s := range []string{"running", "running", "queued", "waiting", "succeeded"} {
		f.rootRun(t, s)
	}
	other.rootRun(t, "running")

	if p, err := f.store.QueuePlace(t.Context(), f.run); err != nil || p.Load != 3 || p.Says {
		t.Errorf("place %+v (%v), want 3 (two running and one queued besides it), not saying", p, err)
	}
	if p, err := other.store.QueuePlace(t.Context(), other.run); err != nil || p.Load != 1 {
		t.Errorf("the other team's place %+v (%v), want its own 1", p, err)
	}
	if _, err := f.store.QueuePlace(t.Context(), uuid.New()); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a run that is not there: %v, want no row", err)
	}
	q := runQueue{places: f.store}
	if a, b := q.place(t.Context(), other.run, 0), q.place(t.Context(), f.run, 0); a.priority >= b.priority {
		t.Errorf("a team with 1 going at %d, one with 3 at %d: want the first taken first", a.priority, b.priority)
	}

	_, _, _ = f.queuedOnAChannel(t)
	if p, err := f.store.QueuePlace(t.Context(), f.run); err != nil || !p.Says {
		t.Errorf("a channel run a message started: %+v (%v), want it to say", p, err)
	}
	// InsertQueuedReply's rule: a custom channel with a reply URL says; one
	// with none has nowhere to post the line, so no check is queued for it.
	f.mustExec(t, `UPDATE channels SET provider = 'custom', reply_url = 'https://example.test/hook',
			default_agent_id = (SELECT agent_id FROM runs WHERE id = $1)
		WHERE id = (SELECT channel_id FROM sessions WHERE id = (SELECT session_id FROM runs WHERE id = $1))`, f.run)
	if p, err := f.store.QueuePlace(t.Context(), f.run); err != nil || !p.Says {
		t.Errorf("a custom channel with a reply URL: %+v (%v), want it to say", p, err)
	}
	f.mustExec(t, `UPDATE channels SET provider = 'custom', reply_url = NULL
		WHERE id = (SELECT channel_id FROM sessions WHERE id = (SELECT session_id FROM runs WHERE id = $1))`, f.run)
	if p, err := f.store.QueuePlace(t.Context(), f.run); err != nil || p.Says || p.Live {
		t.Errorf("a custom channel with no reply URL: %+v (%v), want it not to say, nor to be live", p, err)
	}
	f.answersAtAComputer(t)
	if p, err := f.store.QueuePlace(t.Context(), f.run); err != nil || !p.Live {
		t.Errorf("the team's app: %+v (%v), want it live", p, err)
	}
}

// Where a run is queued and how it is carried out both turn on whether someone at
// their computer waits for it, which two queries say. For what a schedule began
// in their chat nobody does.
func TestARunIsLiveForSomeoneAtTheirComputerAlone(t *testing.T) {
	f := newExecFixture(t, newScripted())
	_, _, _ = f.queuedOnAChannel(t)
	for _, c := range []struct {
		what string
		make func()
		want bool
	}{
		{"on another channel", func() {}, false},
		{"on the team's app", func() { f.answersAtAComputer(t) }, true},
		{"a schedule's on the app", func() {
			f.mustExec(t, `WITH s AS (
				INSERT INTO schedules (id, team_id, created_by, hub, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
				SELECT gen_random_uuid(), r.team_id, m.user_id, true, 'Walk', 'o', 'every', '86400', now(), 'UTC', 'active', now() + interval '1 day'
				FROM runs r JOIN messages m ON m.id = r.message_id WHERE r.id = $1 RETURNING id, team_id)
				INSERT INTO schedule_fires (schedule_id, team_id, scheduled_for, outcome, run_id) SELECT id, team_id, now(), 'started', $1 FROM s`, f.run)
		}, false},
	} {
		c.make()
		at, err := f.store.QueuePlace(t.Context(), f.run)
		if err != nil {
			t.Fatalf("QueuePlace: %v", err)
		}
		run, err := f.store.ClaimRun(t.Context(), db.ClaimRunParams{ID: f.run, Worker: "w1", WallClockSeconds: 60})
		if err != nil {
			t.Fatalf("ClaimRun: %v", err)
		}
		if at.Live != c.want || run.Live != c.want {
			t.Errorf("a run %s: live in its place %v, as it is claimed %v; want both %v", c.what, at.Live, run.Live, c.want)
		}
	}
}

// How many runs are ahead is DBOS's own order: lower priority, or equal and
// older. A run's queued check waits on its own queue, delayed, and is ahead
// of nobody.
func TestARunInTheQueueCountsOnlyTheRunsAheadOfIt(t *testing.T) {
	f := newJobFixture(t, nil)
	c := f.dbosClient(t)
	older, busy, newer, resumed := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	q := runQueue{places: places{n: map[uuid.UUID]int64{older: 0, busy: 3, newer: 0}}}
	for _, id := range []uuid.UUID{older, busy, newer} {
		if err := q.put(t.Context(), c, id, 0); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := q.put(t.Context(), c, resumed, 1); err != nil {
		t.Fatalf("enqueue the resume: %v", err)
	}
	// A run with nothing to say (here, unknown to places) is queued with no
	// check, behind the three at its priority 1 and the resume.
	silent := uuid.New()
	if err := q.put(t.Context(), c, silent, 0); err != nil {
		t.Fatalf("enqueue the silent run: %v", err)
	}

	for _, tc := range []struct {
		name string
		id   uuid.UUID
		want int
	}{
		{"the oldest new run: the resume", older, 1},
		{"a newer one at its priority: the resume and the older", newer, 2},
		{"its busy team's: all four, the silent one too", busy, 4},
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
		t.Fatalf("%d queued checks, want one per new run that may say it waits", len(checks))
	}
	for _, w := range checks {
		if w.Status != dbos.WorkflowStatusDelayed {
			t.Errorf("check %s is %s, want delayed: it holds no slot meanwhile", w.ID, w.Status)
		}
	}
}

// channelRun makes the fixture's run one a person's message on a channel
// started.
func (f *execFixture) channelRun(t *testing.T) {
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
}

// queuedOnAChannel makes the fixture's run a channel run, still queued in
// DBOS (no worker), with a job to say so.
func (f *execFixture) queuedOnAChannel(t *testing.T) (*Job, dbos.Client, *kicks) {
	t.Helper()
	f.channelRun(t)
	c := f.dbosClient(t)
	if err := (runQueue{places: f.store}).put(t.Context(), c, f.run, 0); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	k := &kicks{}
	j := RunJob(f.exec, f.store, quietLogger())
	j.kickQueued = func(_ dbos.Client, id uuid.UUID) error { return k.kick(id) }
	return j, c, k
}

// answersAtAComputer has the run answer someone on the team's app.
func (f *execFixture) answersAtAComputer(t *testing.T) {
	t.Helper()
	f.mustExec(t, `UPDATE channels SET provider = 'device', reply_url = NULL, default_agent_id = NULL
		WHERE id = (SELECT channel_id FROM sessions WHERE id = (SELECT session_id FROM runs WHERE id = $1))`, f.run)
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

// The queued line's kick is a workflow of its own: under the run's, the
// answer's, the answer kicked after it would be a repeat of a finished
// workflow and wait for the reply sweep.
func TestAQueuedLinesKickLeavesTheAnswersKickItsOwn(t *testing.T) {
	f := newJobFixture(t, nil)
	c := f.dbosClient(t)
	if err := gateway.KickQueued(c, f.run); err != nil {
		t.Fatalf("KickQueued: %v", err)
	}
	if err := gateway.KickReplies(c, f.run); err != nil {
		t.Fatalf("KickReplies: %v", err)
	}
	kicked, err := dbos.ListWorkflows(c, dbos.WithFilterWorkflowIDPrefix("reply:"+f.run.String()), dbos.WithFilterLoadInput(false))
	if err != nil {
		t.Fatalf("ListWorkflows: %v", err)
	}
	if len(kicked) != 2 {
		ids := make([]string, len(kicked))
		for i, w := range kicked {
			ids[i] = w.ID
		}
		t.Errorf("kicks %q, want two workflows: the line's and the answer's", ids)
	}
}

// refusingQueue is a DBOS client that refuses to enqueue on one queue, and
// enqueues on the rest as its client does.
type refusingQueue struct {
	dbos.Client
	queue string
}

func (r refusingQueue) Enqueue(c dbos.Client, queue, workflow string, input any, opts ...dbos.EnqueueOption) (dbos.WorkflowHandle[any], error) {
	if queue == r.queue {
		return nil, errors.New("the queue is down")
	}
	return r.Client.Enqueue(c, queue, workflow, input, opts...)
}

// A check that cannot be queued loses its line, never the run: the run is
// queued, the call succeeds (so no caller logs the run lost), and the loss
// is warned of.
func TestACheckNotQueuedLeavesTheRunQueued(t *testing.T) {
	f := newJobFixture(t, nil)
	c := refusingQueue{Client: f.dbosClient(t), queue: queuedQueue}
	var logged bytes.Buffer
	q := runQueue{places: places{n: map[uuid.UUID]int64{f.run: 0}}, logger: slog.New(slog.NewTextHandler(&logged, nil))}

	if err := q.put(t.Context(), c, f.run, 0); err != nil {
		t.Fatalf("put = %v, want nil: the run itself is queued", err)
	}
	if _, waiting, err := aheadOf(c, f.run); err != nil || !waiting {
		t.Errorf("the run waiting in the queue: %v (%v), want it there", waiting, err)
	}
	if !strings.Contains(logged.String(), "queued check not queued") {
		t.Errorf("logged %q, want a warning that the check was lost", logged.String())
	}
}

// flakyQueued is a store whose queued-line write fails its first fails
// times, as a store unreachable for a moment does.
type flakyQueued struct {
	SweepStore
	mu    sync.Mutex
	fails int
	tries int
	at    []time.Time // when each try came
}

func (s *flakyQueued) InsertQueuedReply(ctx context.Context, arg db.InsertQueuedReplyParams) (int64, error) {
	s.mu.Lock()
	s.tries++
	s.at = append(s.at, time.Now())
	failing := s.tries <= s.fails
	s.mu.Unlock()
	if failing {
		return 0, errors.New("the store is down")
	}
	return s.SweepStore.InsertQueuedReply(ctx, arg)
}

// checkWait is how long a test waits for a check that retries: its waits of
// 1 s, 2 s and 4 s, with room for a slow runner.
const checkWait = 30 * time.Second

// jitterFloor is the shortest a test accepts for a retry's wait d: DBOS
// shortens it by up to 5%, and the other 5% is margin for the clock.
func jitterFloor(d time.Duration) time.Duration { return d * 9 / 10 }

// On a worker: a check whose write fails is tried again, a second apart and
// doubling, up to queuedRetries times; past that it gives up, writes
// nothing, and leaves the run waiting in the queue.
func TestACheckThatFailsIsTriedAgain(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fails   int
		tries   int
		written bool
	}{
		{name: "written on the third try", fails: 2, tries: 3, written: true},
		// Literal, so a change to queuedRetries shows here: 1 try and 3 retries.
		{name: "given up after the third retry", fails: 4, tries: 4, written: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newJobFixture(t, nil)
			f.channelRun(t)
			// Queued for another version of the app, so this worker leaves it waiting.
			c := f.dbosClient(t)
			if _, err := dbos.Enqueue[string](c, RunQueue, RunWorkflow, f.run.String(),
				dbos.WithEnqueueWorkflowID(workflowID(f.run, 0)), dbos.WithEnqueueApplicationVersion("another")); err != nil {
				t.Fatalf("Enqueue the run: %v", err)
			}
			store := &flakyQueued{SweepStore: f.store, fails: tc.fails}
			f.workerWith(t, "w1", store)

			h, err := dbos.Enqueue[string](c, queuedQueue, QueuedWorkflow, f.run.String())
			if err != nil {
				t.Fatalf("Enqueue the check: %v", err)
			}
			_, err = h.GetResult(dbos.WithHandleTimeout(checkWait))
			store.mu.Lock()
			tries, at := store.tries, slices.Clone(store.at)
			store.mu.Unlock()
			if (err == nil) != tc.written {
				t.Fatalf("the check, after %d tries: %v", tries, err)
			}
			if tries != tc.tries {
				t.Fatalf("tried %d times, want %d", tries, tc.tries)
			}
			// Each wait doubles the last, from queuedRetryAfter.
			for i := 1; i < len(at); i++ {
				floor := jitterFloor(queuedRetryAfter << (i - 1))
				if gap := at[i].Sub(at[i-1]); gap < floor {
					t.Errorf("try %d came %v after the last, want at least %v", i+1, gap, floor)
				}
			}
			wantLines := 0
			if tc.written {
				wantLines = 1
			}
			if texts, _ := f.queuedReplies(t); len(texts) != wantLines {
				t.Errorf("queued lines %q, want %d", texts, wantLines)
			}
			if _, waiting, err := aheadOf(c, f.run); err != nil || !waiting {
				t.Errorf("the run waiting in the queue: %v (%v), want it still there", waiting, err)
			}
		})
	}
}
