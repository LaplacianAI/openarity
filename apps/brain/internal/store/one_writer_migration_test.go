package store

import (
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	agentTranscripts       = 20261231090200
	oneWriterPerTranscript = 20261231090300
)

// The one-writer index is built only on data that keeps the rule: two working
// runs on one transcript stop the migration, named, and leave no index; once
// one of them finishes it goes on. An INVALID index a failed build left, of
// either index the migration makes, is replaced rather than taken as done.
// The failed builds are real ones, so no role beyond the migration's own is
// needed.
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
	first := runBeforeOneWriter(t, s, f)
	second := runBeforeOneWriter(t, s, f)
	if first.Transcript == nil || second.Transcript == nil || *first.Transcript != *second.Transcript {
		t.Fatalf("transcripts %v and %v; want one, to clash", deref(first.Transcript), deref(second.Transcript))
	}

	index := func(name string) (exists, valid, unique bool) {
		t.Helper()
		err := s.pool.QueryRow(t.Context(), `
			SELECT count(*) > 0, coalesce(bool_and(indisvalid), false), coalesce(bool_and(indisunique), false)
			FROM pg_index WHERE indexrelid = to_regclass($1)`, name).Scan(&exists, &valid, &unique)
		if err != nil {
			t.Fatal(err)
		}
		return exists, valid, unique
	}

	_, err = p.UpTo(t.Context(), oneWriterPerTranscript)
	if err == nil || !strings.Contains(err.Error(), *first.Transcript) {
		t.Fatalf("UpTo with two working runs on %s: %v; want it refused, naming the transcript", *first.Transcript, err)
	}
	if exists, _, _ := index("runs_one_writer"); exists {
		t.Fatal("a refused migration left runs_one_writer behind")
	}

	// Builds that failed part way, as a crash or a clash leaves them: the
	// unique one on the duplicates themselves, the other on a row its
	// expression cannot index. Both stay behind, INVALID.
	if _, err := s.pool.Exec(t.Context(), `CREATE UNIQUE INDEX CONCURRENTLY runs_one_writer ON runs (transcript)
		WHERE parent_run_id IS NULL AND status IN ('queued', 'running', 'waiting')`); err == nil {
		t.Fatal("a unique build over the duplicates succeeded")
	}
	if _, err := s.pool.Exec(t.Context(), `CREATE INDEX CONCURRENTLY runs_transcript_newest
		ON runs ((1 / (length(transcript) - length(transcript))))`); err == nil {
		t.Fatal("a build dividing by zero succeeded")
	}
	for _, name := range []string{"runs_one_writer", "runs_transcript_newest"} {
		if exists, valid, _ := index(name); !exists || valid {
			t.Fatalf("%s exists=%v valid=%v after a failed build; want an INVALID one left", name, exists, valid)
		}
	}

	settle(t, s, second.ID)
	if _, err := p.UpTo(t.Context(), oneWriterPerTranscript); err != nil {
		t.Fatalf("UpTo once one run finished: %v", err)
	}
	if exists, valid, unique := index("runs_one_writer"); !exists || !valid || !unique {
		t.Errorf("runs_one_writer exists=%v valid=%v unique=%v; want a valid unique index", exists, valid, unique)
	}
	if exists, valid, _ := index("runs_transcript_newest"); !exists || !valid {
		t.Errorf("runs_transcript_newest exists=%v valid=%v; want a valid index", exists, valid)
	}
}

// runBeforeOneWriter makes a top-level run as CreateRun does, read without
// the generated queries, which name columns later migrations add: its id and
// transcript only.
func runBeforeOneWriter(t *testing.T, s *Store, f runFixture) db.Run {
	t.Helper()
	var r db.Run
	if err := s.pool.QueryRow(t.Context(), `
		INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, input, transcript)
		SELECT g, a.team_id, $2, g, a.id, a.name, 'look into it', agent_transcript($2, a.id, false, false)
		FROM agents a, gen_random_uuid() g WHERE a.id = $1
		RETURNING id, transcript`, f.agent, f.session).Scan(&r.ID, &r.Transcript); err != nil {
		t.Fatalf("insert run: %v", err)
	}
	return r
}
