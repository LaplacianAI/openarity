package store

import (
	"strconv"
	"testing"

	"github.com/google/uuid"
)

// LastStep is the highest step a run recorded, across all its executions,
// 0 for none: its own steps only, and only those whose step is a whole
// number, so a malformed event can neither fail a resume nor count.
func TestLastStepIsTheRunsHighestWholeStep(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	run, other := createRun(t, s, f), createRun(t, s, f)
	steps := func(id uuid.UUID, payloads ...string) {
		t.Helper()
		for _, p := range payloads {
			if _, err := s.pool.Exec(t.Context(), `INSERT INTO run_events (run_id, seq, kind, payload)
				SELECT $1, coalesce(max(seq), 0) + 1, 'step', $2::jsonb FROM run_events WHERE run_id = $1`, id, p); err != nil {
				t.Fatal(err)
			}
		}
	}
	last := func() int32 {
		t.Helper()
		n, err := s.LastStep(t.Context(), run.ID)
		if err != nil {
			t.Fatalf("LastStep: %v", err)
		}
		return n
	}

	if n := last(); n != 0 {
		t.Errorf("no steps: %d, want 0", n)
	}
	// A first execution to 10, then a resume to 18: the second resume reads 18.
	for i := 1; i <= 18; i++ {
		steps(run.ID, `{"step": `+strconv.Itoa(i)+`}`)
	}
	steps(other.ID, `{"step": 40}`)
	steps(run.ID, `{"step": "x"}`, `{"step": 1.5}`, `{"step": 99999999999}`, `{}`)
	if n := last(); n != 18 {
		t.Errorf("LastStep = %d, want 18: the run's own whole steps", n)
	}
}
