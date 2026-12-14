package store

import (
	"strconv"
	"testing"

	"github.com/google/uuid"
)

// LastStep is the highest step a run recorded across all its executions, not
// the latest written, 0 for none: its own steps only, and only those written
// as an integer, so a malformed event can neither fail a resume nor count.
func TestLastStepIsTheRunsHighestWholeStep(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	// Another agent's run, as one agent has one working run in a conversation.
	run, other := createRun(t, s, f), beside(t, s, f)
	insertSteps := func(id uuid.UUID, payloads ...string) {
		t.Helper()
		for _, p := range payloads {
			if _, err := s.pool.Exec(t.Context(), `INSERT INTO run_events (run_id, seq, kind, payload)
				SELECT $1::uuid, coalesce(max(seq), 0) + 1, 'step', $2::jsonb FROM run_events WHERE run_id = $1::uuid`, id, p); err != nil {
				t.Fatal(err)
			}
		}
	}
	lastStep := func() int32 {
		t.Helper()
		n, err := s.LastStep(t.Context(), run.ID)
		if err != nil {
			t.Fatalf("LastStep: %v", err)
		}
		return n
	}

	if n := lastStep(); n != 0 {
		t.Errorf("no steps: %d, want 0", n)
	}
	// A first execution to 10, then a resume to 18: the second resume reads 18.
	for i := 1; i <= 10; i++ {
		insertSteps(run.ID, `{"step": `+strconv.Itoa(i)+`}`)
	}
	if n := lastStep(); n != 10 {
		t.Errorf("after the first execution: %d, want 10", n)
	}
	for i := 11; i <= 18; i++ {
		insertSteps(run.ID, `{"step": `+strconv.Itoa(i)+`}`)
	}
	// The highest, not the latest: a lower step written last does not count
	// down, nor does another run's, nor a step not a whole number.
	insertSteps(other.ID, `{"step": 40}`)
	insertSteps(run.ID, `{"step": 3}`, `{"step": -1}`, `{"step": "50"}`, `{"step": "x"}`,
		`{"step": 1.5}`, `{"step": 50.0}`, `{"step": 99999999999}`, `{}`)
	if n := lastStep(); n != 18 {
		t.Errorf("LastStep = %d, want 18: the run's own highest whole step", n)
	}
}
