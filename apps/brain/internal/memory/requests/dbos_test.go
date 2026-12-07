package requests

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

// On DBOS itself: a kicked request is sorted by its workflow and finished,
// and a second kick within the hour sorts it no second time.
func TestAKickedRequestIsSortedOnce(t *testing.T) {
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
	for range 2 {
		if err := Kick(c, id); err != nil {
			t.Fatalf("kick: %v", err)
		}
	}
	// Both kicks are the one workflow: once it has ended, nothing more asks.
	h, err := dbos.RetrieveWorkflow[string](c, workflowID(id, time.Now()))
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
