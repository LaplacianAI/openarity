package requests

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

// On DBOS itself: a queued request is sorted by its workflow and finished,
// and queued again within the quarter hour, as a kick and a sweep do, it is
// sorted no second time. One time for both, so the test never straddles a
// quarter's edge.
func TestAQueuedRequestIsSortedOnce(t *testing.T) {
	w := newWorld(t)
	c, err := dbos.NewContext(context.Background(), dbos.Config{
		AppName: "openarity-memory-test", ApplicationVersion: "1", DatabaseURL: w.dsn,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), ExecutorID: "local",
	})
	if err != nil {
		t.Fatalf("dbos context: %v", err)
	}
	j := NewJob(w.sorter)
	if _, err := j.Register(c); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := c.Launch(); err != nil {
		t.Fatalf("launch: %v", err)
	}
	t.Cleanup(func() { _ = dbos.Shutdown(c, 5*time.Second) })

	id := w.ask(t, "team", "Deploys freeze on Fridays.", false)
	w.answers(t, keep(relationNew, "Deploys freeze on Fridays.", ""), keep(relationNew, "Again.", ""))
	at := time.Now()
	for range 2 {
		if err := enqueue(c, id, at); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
	}
	// Both are the one workflow: once it has ended, nothing more asks.
	h, err := dbos.RetrieveWorkflow[string](c, workflowID(id, at))
	if err != nil {
		t.Fatalf("retrieve: %v", err)
	}
	if _, err := h.GetResult(dbos.WithHandleTimeout(30 * time.Second)); err != nil {
		t.Fatalf("the workflow: %v", err)
	}
	if f := w.finished(t, id); f.Status != "proposed" {
		t.Errorf("finished = %+v, want proposed", f)
	}
	if n := w.model.calls(); n != 1 {
		t.Errorf("the model was asked %d times, want once", n)
	}
}

// On DBOS itself: a request queued with no worker to take it is in hand,
// however long it waits, and the sweep leaves it to its workflow.
func TestARequestQueuedWithNoWorkerIsBusy(t *testing.T) {
	w := newWorld(t)
	c, err := dbos.NewClient(context.Background(), dbos.ClientConfig{DatabaseURL: w.dsn, AppName: "openarity-memory-test"})
	if err != nil {
		t.Fatalf("dbos client: %v", err)
	}
	t.Cleanup(func() { _ = c.Shutdown(c, 5*time.Second) })

	id := w.ask(t, "team", "Deploys freeze on Fridays.", false)
	at := time.Now()
	if err := enqueue(c, id, at); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	in, err := busy(c, at.Add(time.Hour))
	if err != nil {
		t.Fatalf("busy: %v", err)
	}
	if !in[id] {
		t.Errorf("busy = %v, want the queued request in it", in)
	}
}
