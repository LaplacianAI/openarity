package store

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

// 20261229090000_project_memories.sql, and the migration before it.
const (
	keepWhatsAppPolls = 20261228090000
	projectMemories   = 20261229090000
)

// The memories kept before the migration are named once, the active ones
// only, so none waits for a rebuild to reach the graph. The Down takes the
// table and every memory row away, and the outbox refuses a memory again.
func TestProjectMemoriesBackfillsAndRollsBack(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), keepWhatsAppPolls); err != nil {
		t.Fatalf("UpTo(%d): %v", keepWhatsAppPolls, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('saved') RETURNING id`)
	person := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('dev', 'p') RETURNING id`)
	kept := scalar[uuid.UUID](t, s, `INSERT INTO memories (team_id, scope, text, source)
		VALUES ($1, 'team', 'Prod is on GCP.', 'person') RETURNING id`, team)
	own := scalar[uuid.UUID](t, s, `INSERT INTO memories (team_id, scope, user_id, text, source)
		VALUES ($1, 'user', $2, 'Works in IST.', 'person') RETURNING id`, team, person)
	scalar[uuid.UUID](t, s, `INSERT INTO memories (team_id, scope, text, source, status)
		VALUES ($1, 'team', 'Standup is at 10.', 'person', 'dropped') RETURNING id`, team)

	if _, err := p.UpTo(t.Context(), projectMemories); err != nil {
		t.Fatalf("UpTo(%d): %v", projectMemories, err)
	}
	named := scalar[[]uuid.UUID](t, s,
		`SELECT coalesce(array_agg(entity_id ORDER BY entity_id), '{}') FROM graph_outbox WHERE entity = 'memory'`)
	want := []uuid.UUID{kept, own}
	slices.SortFunc(want, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	if !slices.Equal(named, want) {
		t.Errorf("the outbox names %v, want the two active memories %v", named, want)
	}

	if _, err := p.DownTo(t.Context(), keepWhatsAppPolls); err != nil {
		t.Fatalf("DownTo(%d): %v", keepWhatsAppPolls, err)
	}
	if n := scalar[int](t, s, `SELECT count(*)::int FROM pg_tables WHERE tablename = 'memory_embeddings'`); n != 0 {
		t.Error("memory_embeddings is left after the Down")
	}
	if _, err := s.pool.Exec(t.Context(),
		`INSERT INTO graph_outbox (team_id, entity, entity_id) VALUES ($1, 'memory', $2)`, team, kept); err == nil {
		t.Error("the outbox took a memory after the Down")
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE memories SET text = 'Prod is on AWS.' WHERE id = $1`, kept); err != nil {
		t.Errorf("a memory changed after the Down, with no trigger left to name it: %v", err)
	}

	if _, err := p.UpTo(t.Context(), projectMemories); err != nil {
		t.Fatalf("UpTo(%d) again: %v", projectMemories, err)
	}
}
