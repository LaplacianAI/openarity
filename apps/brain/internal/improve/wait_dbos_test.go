package improve

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// launchDBOS is a DBOS worker on dsn with register's workflows. It is shut
// down when the test ends, unless the test shuts it down first.
func launchDBOS(t *testing.T, dsn string, register func(c dbos.Context)) dbos.Context {
	t.Helper()
	c, err := dbos.NewContext(context.Background(), dbos.Config{
		AppName: "openarity-improve-wait-test", ApplicationVersion: "1", DatabaseURL: dsn,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), ExecutorID: "local",
	})
	if err != nil {
		t.Fatalf("dbos context: %v", err)
	}
	register(c)
	if err := c.Launch(); err != nil {
		t.Fatalf("launch: %v", err)
	}
	t.Cleanup(func() { _ = dbos.Shutdown(c, 5*time.Second) })
	return c
}

// sleeping is whether the workflow has recorded a durable sleep.
func sleeping(t *testing.T, c dbos.Context, id string) bool {
	t.Helper()
	steps, err := dbos.GetWorkflowSteps(c, id)
	if err != nil {
		t.Fatalf("the workflow's steps: %v", err)
	}
	for _, s := range steps {
		if s.StepName == "DBOS.sleep" {
			return true
		}
	}
	return false
}

// waitFlow is a workflow whose one model step is rate-limited on its first
// try and answers on its second, as a cooling model does.
type waitFlow struct {
	tries atomic.Int32
	at    [2]atomic.Int64
}

// flowWait is what the first try asks: long enough for the worker to be
// stopped and started again within it.
const flowWait = 6 * time.Second

func (f *waitFlow) flow(ctx dbos.Context, _ string) (string, error) {
	err := modelStep(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), "run", func(context.Context) error {
		n := f.tries.Add(1)
		if n <= int32(len(f.at)) {
			f.at[n-1].Store(time.Now().UnixNano())
		}
		if n == 1 {
			return &agent.ModelError{Status: http.StatusTooManyRequests, RetryAfter: flowWait}
		}
		return nil
	})
	return "", err
}

// On DBOS itself: the model's ask is waited out with a durable sleep, and a
// worker stopped during the wait resumes it after a restart, reading the
// first try's recorded wait back rather than asking the model again.
func TestARateLimitedStepWaitsDurablyAcrossARestart(t *testing.T) {
	dsn := storetest.Empty(t)
	f := &waitFlow{}
	register := func(c dbos.Context) {
		dbos.RegisterWorkflow(c, f.flow, dbos.WithWorkflowName("openarity.improve.wait-test"))
	}

	c := launchDBOS(t, dsn, register)
	if _, err := dbos.RunWorkflow(c, f.flow, "", dbos.WithWorkflowID("wait-across-restart")); err != nil {
		t.Fatal(err)
	}
	// Stopped once the wait is recorded, as a deploy would stop the worker
	// while it waits.
	for deadline := time.Now().Add(30 * time.Second); !sleeping(t, c, "wait-across-restart"); {
		if time.Now().After(deadline) {
			t.Fatal("the wait was never recorded")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := dbos.Shutdown(c, 5*time.Second); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	c = launchDBOS(t, dsn, register)
	resumed, err := dbos.RetrieveWorkflow[string](c, "wait-across-restart")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resumed.GetResult(); err != nil {
		t.Fatalf("the resumed workflow: %v", err)
	}
	if n := f.tries.Load(); n != 2 {
		t.Errorf("%d tries, want 2: the first try's wait was not read back", n)
	}
	// The wait outlived the worker: the second try came as long after the
	// first as the model asked, though the worker restarted within it.
	if gap := time.Duration(f.at[1].Load() - f.at[0].Load()); gap < flowWait-time.Second {
		t.Errorf("the second try came %s after the first, want %s", gap, flowWait)
	}
}

// cooling is the model rate-limited, as the gateway answers while its
// credentials cool down: briefly, which a pass waits out in the least wait,
// and for minutes, longer than a check's retries.
var (
	cooling     = reply{err: &agent.ModelError{Status: http.StatusTooManyRequests, Code: "model_cooldown", RetryAfter: time.Millisecond}}
	coolingLong = reply{err: &agent.ModelError{Status: http.StatusTooManyRequests, Code: "model_cooldown", RetryAfter: 4 * time.Minute}}
)

// A check whose model asks to be left is not waited for nor retried within
// the hour: it ends at once, holding no queue slot, with nothing recorded,
// and the next hour's sweep judges it.
func TestACheckOnACoolingModelEndsForTheNextHour(t *testing.T) {
	w := newWorld(t)
	run := w.finished(t, w.session(t), "11 minutes")
	w.model.replies = []reply{coolingLong, {text: goodAnswer}}
	j := NewJob(w.checker, nil)
	c := launchDBOS(t, w.raw.Config().ConnString(), func(c dbos.Context) {
		dbos.RegisterWorkflow(c, j.outcome, dbos.WithWorkflowName(outcomeWorkflow))
	})

	first := "check-" + run.String() + "-hour-1"
	h, err := dbos.RunWorkflow(c, j.outcome, run.String(), dbos.WithWorkflowID(first))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = h.GetResult() // the early give-up's "tried again next hour"
	if len(w.model.asked) != 1 || sleeping(t, c, first) {
		t.Fatalf("the model was asked %d times, slept %v: want once, and no wait", len(w.model.asked), sleeping(t, c, first))
	}
	if _, err := w.store.GetRunOutcome(t.Context(), run); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("a cooling model was recorded as the outcome: %v", err)
	}

	h, err = dbos.RunWorkflow(c, j.outcome, run.String(), dbos.WithWorkflowID("check-"+run.String()+"-hour-2"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.GetResult(); err != nil {
		t.Fatal(err)
	}
	if o, err := w.store.GetRunOutcome(t.Context(), run); err != nil || o.Verdict != verdictDone {
		t.Errorf("outcome %+v, %v: want judged done the next hour", o, err)
	}
}

// A short ask, as a per-minute limit makes, is what a check's retries are
// for: it is tried again within its step, and judged in the same hour.
func TestACheckOnAShortLimitIsRetriedAtOnce(t *testing.T) {
	w := newWorld(t)
	run := w.finished(t, w.session(t), "11 minutes")
	w.model.replies = []reply{cooling, {text: goodAnswer}}
	j := NewJob(w.checker, nil)
	c := launchDBOS(t, w.raw.Config().ConnString(), func(c dbos.Context) {
		dbos.RegisterWorkflow(c, j.outcome, dbos.WithWorkflowName(outcomeWorkflow))
	})

	h, err := dbos.RunWorkflow(c, j.outcome, run.String(), dbos.WithWorkflowID("check-short-limit"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.GetResult(); err != nil {
		t.Fatal(err)
	}
	if o, err := w.store.GetRunOutcome(t.Context(), run); err != nil || o.Verdict != verdictDone || len(w.model.asked) != 2 {
		t.Errorf("outcome %+v, %v, asked %d: want judged done on the second try", o, err, len(w.model.asked))
	}
}

// A digest whose model asks to be left ends at once too, still pending.
func TestADigestOnACoolingModelEndsForTheNextHour(t *testing.T) {
	w := newWorld(t)
	run := w.finished(t, w.session(t), "11 minutes")
	w.model.replies = []reply{{text: partlyAnswer}, coolingLong}
	if err := w.checker.Check(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	j := NewJob(w.checker, nil)
	c := launchDBOS(t, w.raw.Config().ConnString(), func(c dbos.Context) {
		dbos.RegisterWorkflow(c, j.digest, dbos.WithWorkflowName(digestWorkflow))
	})

	h, err := dbos.RunWorkflow(c, j.digest, digestInput(run, 0), dbos.WithWorkflowID("digest-cooling"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = h.GetResult()
	if len(w.model.asked) != 2 || sleeping(t, c, "digest-cooling") {
		t.Errorf("the model was asked %d times, slept %v: want the check and one digest try, and no wait",
			len(w.model.asked), sleeping(t, c, "digest-cooling"))
	}
	if o, _ := w.store.GetRunOutcome(t.Context(), run); o.Digest != digestPending {
		t.Errorf("digest = %s, want still pending for the next hour", o.Digest)
	}
}

// A pass, once a day, waits out a rate-limited model and then runs to the
// end, rather than failing.
func TestAPassWaitsOutARateLimitedModel(t *testing.T) {
	w := newWorld(t)
	im := w.improver(t)
	w.model.replies = []reply{cooling, {text: "Nothing here is worth changing."}}
	j := NewImproverJob(im, nil)
	c := launchDBOS(t, w.raw.Config().ConnString(), func(c dbos.Context) {
		dbos.RegisterWorkflow(c, j.pass, dbos.WithWorkflowName(passWorkflow))
	})

	plan := plannedPass{TeamID: w.team, AgentID: w.agent, Trigger: triggerDaily}
	h, err := dbos.RunWorkflow(c, j.pass, plan.encode(), dbos.WithWorkflowID("pass-wait"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := h.GetResult()
	if err != nil {
		t.Fatal(err)
	}
	passID, err := uuid.Parse(id)
	if err != nil {
		t.Fatalf("the pass's id %q: %v", id, err)
	}
	if p, _ := w.store.GetImproverPass(t.Context(), passID); p.Status != passDone {
		t.Errorf("pass = %s (%v), want done", p.Status, p.Error)
	}
	if !sleeping(t, c, "pass-wait") {
		t.Error("the pass was retried rather than waited out")
	}
}
