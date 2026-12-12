package runtime

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// savingFromStore records which save a session used.
type savingFromStore struct {
	agent.Store
	from     int
	steersOf string
}

func (s *savingFromStore) SaveFrom(_ context.Context, _ string, from int, _ []agent.Message) error {
	s.from = from
	return nil
}

func (s *savingFromStore) TakeSteers(_ context.Context, session string) ([]string, error) {
	s.steersOf = session
	return []string{"read past the cancel"}, nil
}

// A run's loop takes steers through the cancel-aware query, never the SDK
// store's own, and keeps the store's incremental save.
func TestARunsSteersComeFromTheCancelAwareTake(t *testing.T) {
	under := &savingFromStore{from: -1}
	var asked string
	wrapped := cancelAwareStore{Store: under, take: func(_ context.Context, session string) ([]string, error) {
		asked = session
		return []string{"kept"}, nil
	}}
	session, err := agent.Open("session:s1", wrapped)
	if err != nil {
		t.Fatal(err)
	}

	got, err := session.TakeSteers(t.Context())
	if err != nil || !slices.Equal(got, []string{"kept"}) || asked != "session:s1" {
		t.Errorf("TakeSteers = %q, %v (asked %q); want the cancel-aware take", got, err, asked)
	}
	if under.steersOf != "" {
		t.Error("the SDK store's own TakeSteers was called")
	}
	if err := wrapped.SaveFrom(t.Context(), "session:s1", 3, nil); err != nil || under.from != 3 {
		t.Errorf("SaveFrom reached the store with from %d, %v; want 3", under.from, err)
	}
}

// A run asked to cancel while it works reads none of the steers sent after:
// its next request carries none, and they wait for the run that answers
// them (here the carry-on, as no heartbeat sees the cancel and the run ends
// as it would have). The wiring in run, end to end.
func TestARunAskedToCancelReadsNoSteer(t *testing.T) {
	first := callTool("c1", "no_such_tool", `{}`)
	first.release = make(chan struct{})
	f := newExecFixture(t, newScripted(first, answer("Stopped.", 1, 1)))
	// No heartbeat in this run's life, so the cancel is never seen and the
	// loop asks again: only the take can keep the steer from it.
	f.exec.every = time.Hour
	flagged := make(chan error, 1)
	go func() {
		defer close(first.release)
		ctx := t.Context()
		select {
		case <-f.model.called:
		case <-time.After(10 * time.Second):
			flagged <- errors.New("the model was never asked")
			return
		}
		if err := flagCancel(ctx, f.raw, f.run); err != nil {
			flagged <- err
			return
		}
		flagged <- f.store.AddSteer(ctx, db.AddSteerParams{RunID: f.run, Text: darker})
	}()

	f.mustExecute(t)

	if err := <-flagged; err != nil {
		t.Fatal(err)
	}
	reqs := f.model.requests()
	if len(reqs) != 2 {
		r := f.row(t)
		t.Fatalf("the model was asked %d times, want 2 (run %s, %q)", len(reqs), r.Status, deref(r.Error))
	}
	if strings.Contains(textOf(reqs[1].Messages), darker) {
		t.Error("a run asked to cancel read a steer sent after")
	}
	var input string
	f.mustScan(t, `SELECT input FROM runs WHERE id <> $1 AND session_id = (SELECT session_id FROM runs WHERE id = $1)
		ORDER BY created_at DESC LIMIT 1`, []any{f.run}, &input)
	if input != darker {
		t.Errorf("the run after it got %q, want the message it never read", input)
	}
}

// flagCancel asks a run to cancel as RequestRunCancel does a running one,
// without its cascade: off the test's goroutine, so it reports rather than
// failing the test itself.
func flagCancel(ctx context.Context, raw *pgx.Conn, run uuid.UUID) error {
	_, err := raw.Exec(ctx, `UPDATE runs SET cancel_requested_at = now() WHERE id = $1`, run)
	return err
}
