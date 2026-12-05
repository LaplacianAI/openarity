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
	deadline := time.Now().Add(30 * time.Second)
	for w.finished(t, id).Status == "queued" {
		if time.Now().After(deadline) {
			t.Fatal("the request was never sorted")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if f := w.finished(t, id); f.Status != "proposed" {
		t.Errorf("finished = %+v, want proposed", f)
	}
	time.Sleep(500 * time.Millisecond)
	if n := w.model.calls(); n != 1 {
		t.Errorf("the model was asked %d times, want once", n)
	}
}
