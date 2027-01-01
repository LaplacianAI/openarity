package learn

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory/requests"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// On DBOS itself: a conversation queued with no worker to read it is in hand,
// however long it waits, so no later span queues it again.
func TestAConversationQueuedWithNoWorkerIsBusy(t *testing.T) {
	w := newWorld(t)
	c, err := dbos.NewClient(context.Background(), dbos.ClientConfig{DatabaseURL: w.dsn, AppName: "openarity-learn-test"})
	if err != nil {
		t.Fatalf("dbos client: %v", err)
	}
	t.Cleanup(func() { _ = c.Shutdown(c, 5*time.Second) })
	at := time.Now()
	if err := enqueue(c, db.ListDueReadingsRow{ID: w.chat, TeamID: w.team}, at); err != nil {
		t.Fatal(err)
	}
	if in, err := busy(c, at.Add(idEvery)); err != nil || !in[w.chat] {
		t.Errorf("busy = %v, %v; want the queued conversation in it", in, err)
	}
}

// On DBOS itself: a conversation queued is read by its workflow, its facts
// are added and each has the memory job asked to sort it; and queued again in
// the same span, it is read no second time.
func TestAQueuedConversationIsReadOnce(t *testing.T) {
	w := newWorld(t)
	c, err := dbos.NewContext(context.Background(), dbos.Config{
		AppName: "openarity-learn-test", ApplicationVersion: "1", DatabaseURL: w.dsn,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), ExecutorID: "local",
	})
	if err != nil {
		t.Fatalf("dbos context: %v", err)
	}
	if _, err := dbos.RegisterQueue(c, requests.Queue); err != nil {
		t.Fatal(err)
	}
	j := NewJob(w.read)
	if _, err := j.Register(c); err != nil {
		t.Fatalf("register: %v", err)
	}
	var sorted []uuid.UUID
	j.sort = func(id uuid.UUID) error { sorted = append(sorted, id); return nil }
	if err := c.Launch(); err != nil {
		t.Fatalf("launch: %v", err)
	}
	t.Cleanup(func() { _ = dbos.Shutdown(c, 5*time.Second) })

	w.says(t, w.chat, "4 hours", "I work in IST.")
	w.model.gives = [][]found{{{Text: "Priya works in IST.", Whose: "person", Said: "outright"}}}
	d, at := db.ListDueReadingsRow{ID: w.chat, TeamID: w.team}, time.Now()
	for range 2 {
		if err := enqueue(c, d, at); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
	}
	h, err := dbos.RetrieveWorkflow[string](c, workflowID(d, at))
	if err != nil {
		t.Fatalf("retrieve: %v", err)
	}
	if _, err := h.GetResult(dbos.WithHandleTimeout(30 * time.Second)); err != nil {
		t.Fatalf("the workflow: %v", err)
	}
	if len(w.model.asked) != 1 || len(sorted) != 1 {
		t.Errorf("read %d times and sorted %d facts, want once and one", len(w.model.asked), len(sorted))
	}
	if n := w.count(t, `SELECT count(*) FROM memory_requests WHERE status = 'unsorted'`); n != 1 {
		t.Errorf("%d facts added, want one", n)
	}
}
