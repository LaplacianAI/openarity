package improve

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// waitFlow is a workflow whose one model step is rate-limited on its first
// try and answers on its second, as a cooling model does.
type waitFlow struct {
	tries atomic.Int32
	at    [3]atomic.Int64
}

// flowWait is what the first try asks: long enough for the worker to be
// stopped and started again within it.
const flowWait = 6 * time.Second

func (f *waitFlow) flow(ctx dbos.Context, _ string) (string, error) {
	err := modelStep(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), "check", retrying("check"), func(context.Context) error {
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

func launchWaits(t *testing.T, dsn string, f *waitFlow) dbos.Context {
	t.Helper()
	c, err := dbos.NewContext(context.Background(), dbos.Config{
		AppName: "openarity-improve-wait-test", ApplicationVersion: "1", DatabaseURL: dsn,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), ExecutorID: "local",
	})
	if err != nil {
		t.Fatalf("dbos context: %v", err)
	}
	dbos.RegisterWorkflow(c, f.flow, dbos.WithWorkflowName("openarity.improve.wait-test"))
	if err := c.Launch(); err != nil {
		t.Fatalf("launch: %v", err)
	}
	return c
}

// sleeping is whether the workflow has recorded its durable sleep.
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

// On DBOS itself: the model's ask is waited out with a durable sleep, and a
// worker stopped during the wait resumes it after a restart, reading the
// first try's recorded wait back rather than asking the model again.
func TestARateLimitedStepWaitsDurablyAcrossARestart(t *testing.T) {
	dsn := storetest.Empty(t)

	f := &waitFlow{}
	c := launchWaits(t, dsn, f)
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

	c = launchWaits(t, dsn, f)
	t.Cleanup(func() { _ = dbos.Shutdown(c, 5*time.Second) })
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

// launchJob is a DBOS worker on w's database with register's workflows.
func launchJob(t *testing.T, w *world, register func(c dbos.Context)) dbos.Context {
	t.Helper()
	c, err := dbos.NewContext(context.Background(), dbos.Config{
		AppName: "openarity-improve-wait-test", ApplicationVersion: "1", DatabaseURL: w.raw.Config().ConnString(),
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

// cooling is the model rate-limited, as the gateway answers while its
// credentials cool down.
var cooling = reply{err: &agent.ModelError{Status: http.StatusTooManyRequests, Code: "model_cooldown", RetryAfter: time.Millisecond}}

// The check, as the outcome workflow runs it, waits out a rate-limited
// model and then judges, rather than spending its retries.
func TestTheCheckWaitsOutARateLimitedModel(t *testing.T) {
	w := newWorld(t)
	run := w.finished(t, w.session(t), "11 minutes")
	w.model.replies = []reply{cooling, {text: goodAnswer}}
	j := NewJob(w.checker, nil)
	c := launchJob(t, w, func(c dbos.Context) { dbos.RegisterWorkflow(c, j.outcome, dbos.WithWorkflowName(outcomeWorkflow)) })

	h, err := dbos.RunWorkflow(c, j.outcome, run.String(), dbos.WithWorkflowID("check-"+run.String()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.GetResult(); err != nil {
		t.Fatal(err)
	}
	if o, err := w.store.GetRunOutcome(t.Context(), run); err != nil || o.Verdict != verdictDone {
		t.Errorf("outcome %+v, %v: want judged done", o, err)
	}
	if !sleeping(t, c, "check-"+run.String()) {
		t.Error("the check was retried rather than waited out")
	}
}

// A pass waits out a rate-limited model too, rather than failing.
func TestAPassWaitsOutARateLimitedModel(t *testing.T) {
	w := newWorld(t)
	im := w.improver(t)
	w.model.replies = []reply{cooling, {text: "Nothing here is worth changing."}}
	j := NewImproverJob(im, nil)
	c := launchJob(t, w, func(c dbos.Context) { dbos.RegisterWorkflow(c, j.pass, dbos.WithWorkflowName(passWorkflow)) })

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
	if p, _ := w.store.GetImproverPass(t.Context(), passID); p.Status == passFailed {
		t.Errorf("pass = %s (%v), want not failed", p.Status, p.Error)
	}
	if !sleeping(t, c, "pass-wait") {
		t.Error("the pass was retried rather than waited out")
	}
}

// The digest, as its workflow runs it, waits out a rate-limited model too.
func TestTheDigestWaitsOutARateLimitedModel(t *testing.T) {
	w := newWorld(t)
	run := w.finished(t, w.session(t), "11 minutes")
	w.model.replies = []reply{{text: partlyAnswer}, cooling, {text: digestAnswerText}}
	if err := w.checker.Check(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	j := NewJob(w.checker, nil)
	c := launchJob(t, w, func(c dbos.Context) { dbos.RegisterWorkflow(c, j.digest, dbos.WithWorkflowName(digestWorkflow)) })

	h, err := dbos.RunWorkflow(c, j.digest, digestInput(run, 0), dbos.WithWorkflowID("digest-wait"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.GetResult(); err != nil {
		t.Fatal(err)
	}
	if o, _ := w.store.GetRunOutcome(t.Context(), run); o.Digest != digestDone {
		t.Errorf("digest = %s, want done", o.Digest)
	}
	if !sleeping(t, c, "digest-wait") {
		t.Error("the digest was retried rather than waited out")
	}
}
