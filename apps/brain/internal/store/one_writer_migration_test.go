package store

import (
	"strings"
	"testing"
)

const (
	agentTranscripts       = 20261231090200
	oneWriterPerTranscript = 20261231090300
)

// The one-writer index is built only on data that keeps the rule: two working
// runs on one transcript stop the migration, named, and leave no index; once
// one of them finishes it goes on, and an INVALID index left by a failed build
// is replaced rather than taken as done.
func TestTheOneWriterIndexWaitsForDataThatKeepsIt(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), agentTranscripts); err != nil {
		t.Fatalf("UpTo(%d): %v", agentTranscripts, err)
	}
	f := newRunFixture(t, s, "platform")
	first := runOf(t, s, f, f.agent)
	second := runOf(t, s, f, f.agent)
	if first.Transcript == nil || second.Transcript == nil || *first.Transcript != *second.Transcript {
		t.Fatalf("transcripts %v and %v; want one, to clash", deref(first.Transcript), deref(second.Transcript))
	}

	index := func() (exists, valid, unique bool) {
		t.Helper()
		err := s.pool.QueryRow(t.Context(), `
			SELECT count(*) > 0, coalesce(bool_and(indisvalid), false), coalesce(bool_and(indisunique), false)
			FROM pg_index WHERE indexrelid = to_regclass('runs_one_writer')`).Scan(&exists, &valid, &unique)
		if err != nil {
			t.Fatal(err)
		}
		return exists, valid, unique
	}

	_, err = p.UpTo(t.Context(), oneWriterPerTranscript)
	if err == nil || !strings.Contains(err.Error(), *first.Transcript) {
		t.Fatalf("UpTo with two working runs on %s: %v; want it refused, naming the transcript", *first.Transcript, err)
	}
	if exists, _, _ := index(); exists {
		t.Fatal("a refused migration left runs_one_writer behind")
	}

	// A build that failed part way leaves an INVALID index of the same name.
	if _, err := s.pool.Exec(t.Context(), `CREATE INDEX runs_one_writer ON runs (transcript)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(),
		`UPDATE pg_index SET indisvalid = false WHERE indexrelid = 'runs_one_writer'::regclass`); err != nil {
		t.Fatal(err)
	}
	settle(t, s, second.ID)
	if _, err := p.UpTo(t.Context(), oneWriterPerTranscript); err != nil {
		t.Fatalf("UpTo once one run finished: %v", err)
	}
	if exists, valid, unique := index(); !exists || !valid || !unique {
		t.Errorf("runs_one_writer exists=%v valid=%v unique=%v; want a valid unique index", exists, valid, unique)
	}
}
