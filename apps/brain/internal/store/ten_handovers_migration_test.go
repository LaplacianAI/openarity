package store

import (
	"testing"

	"github.com/google/uuid"
)

// 20261231097400_ten_handovers_a_chain.sql.
const tenHandovers = 20261231097400

// A team at the old limit of five moves to ten, one that chose another keeps
// it, and a chain begun keeps its own. Down puts the default back and moves no
// team, and up again is as before.
func TestTeamsAtFiveHandoversMoveToTen(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), tenHandovers-1); err != nil {
		t.Fatalf("UpTo: %v", err)
	}
	// team is a new team with a settings row that says nothing of hand-overs.
	team := func(name string) uuid.UUID {
		id := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ($1) RETURNING id`, name)
		scalar[uuid.UUID](t, s, `INSERT INTO team_settings (team_id) VALUES ($1) RETURNING team_id`, id)
		return id
	}
	limit := func(id uuid.UUID) int32 {
		return scalar[int32](t, s, `SELECT max_handovers FROM team_settings WHERE team_id = $1`, id)
	}
	silent, chose := team("silent"), team("chose")
	scalar[uuid.UUID](t, s, `UPDATE team_settings SET max_handovers = 3 WHERE team_id = $1 RETURNING team_id`, chose)
	session := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, kind) VALUES ($1, 'direct') RETURNING id`, silent)
	chain := scalar[uuid.UUID](t, s, `INSERT INTO chains (id, team_id, session_id, max_handovers, token_budget)
		VALUES (gen_random_uuid(), $1, $2, 5, 1000) RETURNING id`, silent, session)

	for _, round := range []string{"first", "again"} {
		if _, err := p.UpTo(t.Context(), tenHandovers); err != nil {
			t.Fatalf("up: %v", err)
		}
		if got := limit(silent); got != 10 {
			t.Errorf("up: a team at five has %d, want 10", got)
		}
		if got := limit(chose); got != 3 {
			t.Errorf("up: a team that chose 3 has %d", got)
		}
		if got := scalar[int32](t, s, `SELECT max_handovers FROM chains WHERE id = $1`, chain); got != 5 {
			t.Errorf("up: a chain begun at 5 has %d", got)
		}
		if got := limit(team("new, " + round)); got != 10 {
			t.Errorf("up: a new team has %d, want 10", got)
		}
		if _, err := p.DownTo(t.Context(), tenHandovers-1); err != nil {
			t.Fatalf("down: %v", err)
		}
		if got := limit(team("old, " + round)); got != 5 {
			t.Errorf("down: a new team has %d, want 5", got)
		}
		if a, b := limit(silent), limit(chose); a != 10 || b != 3 {
			t.Errorf("down: the teams have %d and %d, want them left at 10 and 3", a, b)
		}
	}
}
