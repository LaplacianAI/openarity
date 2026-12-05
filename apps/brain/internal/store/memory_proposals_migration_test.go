package store

import (
	"testing"

	"github.com/google/uuid"
)

// The memory migrations: 20261221090000_add_memories.sql, then
// 20261222090000_add_memory_proposals.sql and its 090100 validation.
const (
	addMemories             = 20261221090000
	addMemoryProposals      = 20261222090000
	validateMemoryProposals = 20261222090100
)

// An agent's proposal keeps its agent and scope; only a memory proposal may
// go without, and then it has no scope. A request holds to its shape. The
// Down deletes the memory proposals, which cannot exist without the columns,
// and keeps every other proposal.
func TestMemoryProposalsMigrateAndRollBack(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), addMemories); err != nil {
		t.Fatalf("UpTo(%d): %v", addMemories, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('saved') RETURNING id`)
	agent := scalar[uuid.UUID](t, s, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'bot', 'm', 1024, 'react', 5) RETURNING id`, team)
	harness := scalar[uuid.UUID](t, s, `INSERT INTO improvement_proposals (team_id, agent_id, kind, why, hypothesis, scope, before, after)
		VALUES ($1, $2, 'instructions', 'w', 'h', 'domain', '{}', '{}') RETURNING id`, team, agent)
	exec := func(sql string, args ...any) error {
		_, err := s.pool.Exec(t.Context(), sql, args...)
		return err
	}

	if _, err := p.UpTo(t.Context(), addMemoryProposals); err != nil {
		t.Fatalf("UpTo(%d): %v", addMemoryProposals, err)
	}
	unproven := `SELECT count(*)::int FROM pg_constraint WHERE conrelid = 'improvement_proposals'::regclass
		AND conname IN ('improvement_proposals_kind_known', 'improvement_proposals_harness',
		                'improvement_proposals_memory', 'improvement_proposals_session',
		                'improvement_proposals_memory_request') AND NOT convalidated`
	if n := scalar[int](t, s, unproven); n != 5 {
		t.Errorf("%d constraints added unproven, want 5: a proven one scans the table under a lock", n)
	}
	if _, err := p.UpTo(t.Context(), validateMemoryProposals); err != nil {
		t.Fatalf("UpTo(%d): %v", validateMemoryProposals, err)
	}
	if n := scalar[int](t, s, unproven); n != 0 {
		t.Errorf("%d constraints still unproven after the validation", n)
	}
	domain := "domain"
	insert := func(kind string, agentID *uuid.UUID, scope *string) error {
		return exec(`INSERT INTO improvement_proposals (team_id, agent_id, kind, why, hypothesis, scope, before, after)
			VALUES ($1, $2, $3, 'w', 'h', $4, '{}', '{}')`, team, agentID, kind, scope)
	}
	if err := insert("memory_new", nil, nil); err != nil {
		t.Errorf("the team's memory proposal: %v", err)
	}
	if err := insert("memory_edit", &agent, nil); err != nil {
		t.Errorf("an agent's memory proposal: %v", err)
	}
	for _, bad := range []struct {
		kind  string
		agent *uuid.UUID
		scope *string
	}{
		{"instructions", nil, &domain}, // an agent's change with no agent
		{"instructions", &agent, nil},  // with no scope
		{"memory_new", nil, &domain},   // a memory with a scope of weakness
		{"memory_forget", nil, nil},    // no such kind
	} {
		if err := insert(bad.kind, bad.agent, bad.scope); err == nil {
			t.Errorf("%s (agent %v, scope %v) was stored", bad.kind, bad.agent, bad.scope)
		}
	}

	if err := exec(`INSERT INTO memory_requests (team_id, scope, text) VALUES ($1, 'team', 'Prod runs on GKE.')`, team); err != nil {
		t.Errorf("a queued request: %v", err)
	}
	for _, bad := range []string{
		`text = ''`,           // no text, and no correction
		`status = 'kept'`,     // finished with no time
		`finished_at = now()`, // queued with one
		`scope = 'world'`,
	} {
		if err := exec(`UPDATE memory_requests SET `+bad+` WHERE team_id = $1`, team); err == nil {
			t.Errorf("a request with %s was stored", bad)
		}
	}
	if err := exec(`UPDATE memory_requests SET text = '', correction = true WHERE team_id = $1`, team); err != nil {
		t.Errorf("a correction with no text: %v", err)
	}
	// Another team's agent is refused, and deleting the agent leaves the
	// request with no agent.
	other := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('other') RETURNING id`)
	stranger := scalar[uuid.UUID](t, s, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'bot', 'm', 1024, 'react', 5) RETURNING id`, other)
	if err := exec(`INSERT INTO memory_requests (team_id, agent_id, scope, text) VALUES ($1, $2, 'team', 'x')`, team, stranger); err == nil {
		t.Error("a request naming another team's agent was stored")
	}
	gone := scalar[uuid.UUID](t, s, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'gone', 'm', 1024, 'react', 5) RETURNING id`, team)
	asked := scalar[uuid.UUID](t, s, `INSERT INTO memory_requests (team_id, agent_id, scope, text) VALUES ($1, $2, 'agent', 'x') RETURNING id`, team, gone)
	if err := exec(`DELETE FROM agents WHERE id = $1`, gone); err != nil {
		t.Fatalf("deleting the agent: %v", err)
	}
	if scalar[bool](t, s, `SELECT agent_id IS NOT NULL FROM memory_requests WHERE id = $1`, asked) {
		t.Error("the request kept its deleted agent")
	}
	// Likewise a deleted session.
	session := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, kind, user_id)
		VALUES ($1, 'direct', NULL) RETURNING id`, team)
	said := scalar[uuid.UUID](t, s, `INSERT INTO memory_requests (team_id, session_id, scope, text) VALUES ($1, $2, 'team', 'x') RETURNING id`, team, session)
	if err := exec(`DELETE FROM sessions WHERE id = $1`, session); err != nil {
		t.Fatalf("deleting the session: %v", err)
	}
	if scalar[bool](t, s, `SELECT session_id IS NOT NULL FROM memory_requests WHERE id = $1`, said) {
		t.Error("the request kept its deleted session")
	}

	if _, err := p.DownTo(t.Context(), addMemories); err != nil {
		t.Fatalf("DownTo(%d): %v", addMemories, err)
	}
	if scalar[bool](t, s, `SELECT to_regclass('memory_requests') IS NOT NULL OR EXISTS (
		SELECT 1 FROM information_schema.columns WHERE table_name = 'improvement_proposals'
		AND column_name IN ('session_id', 'memory_request_id'))`) {
		t.Error("the table or a column outlived its rollback")
	}
	if n := scalar[int](t, s, `SELECT count(*)::int FROM improvement_proposals`); n != 1 {
		t.Errorf("%d proposals after the rollback, want the agent's one", n)
	}
	if scalar[uuid.UUID](t, s, `SELECT id FROM improvement_proposals`) != harness {
		t.Error("the agent's proposal did not survive the rollback")
	}
	if _, err := p.UpTo(t.Context(), validateMemoryProposals); err != nil {
		t.Fatalf("UpTo(%d) again: %v", validateMemoryProposals, err)
	}
}
