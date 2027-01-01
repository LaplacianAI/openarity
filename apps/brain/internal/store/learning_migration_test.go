package store

import (
	"testing"

	"github.com/google/uuid"
)

const (
	beforeLearning = 20270101090500
	learning       = 20270102090200
)

// A team's switch goes on with the time it did, and a request from before is
// still a run's; going back, what was found goes and what runs asked stays.
func TestLearningGoesUpAndDown(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), beforeLearning); err != nil {
		t.Fatalf("UpTo(%d): %v", beforeLearning, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('learning') RETURNING id`)
	user := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('test', $1) RETURNING id`, uuid.NewString())
	scalar[uuid.UUID](t, s, `INSERT INTO memory_requests (team_id, user_id, scope, text) VALUES ($1, $2, 'user', 'asked') RETURNING id`, team, user)
	for range 2 {
		if _, err := p.UpTo(t.Context(), learning); err != nil {
			t.Fatalf("up: %v", err)
		}
		if got := scalar[string](t, s, `SELECT source FROM memory_requests WHERE text = 'asked'`); got != "run" {
			t.Errorf("a run's request has source %q", got)
		}
		scalar[uuid.UUID](t, s, `INSERT INTO memory_requests (team_id, user_id, scope, text, source, said_at, status, finished_at)
			VALUES ($1, $2, 'user', 'found', 'extractor', now(), 'waiting', now()) RETURNING id`, team, user)
		for name, sql := range map[string]string{
			"a run's that waits":         `INSERT INTO memory_requests (team_id, user_id, scope, text, status, finished_at) VALUES ($1, $2, 'user', 'x', 'waiting', now())`,
			"one waiting for nobody":     `INSERT INTO memory_requests (team_id, scope, text, source, said_at, status, finished_at) SELECT $1, 'team', 'x', 'extractor', now(), 'waiting', now() WHERE $2::uuid IS NOT NULL`,
			"a run's that is unsorted":   `INSERT INTO memory_requests (team_id, user_id, scope, text, status) VALUES ($1, $2, 'user', 'x', 'unsorted')`,
			"a found one that is queued": `INSERT INTO memory_requests (team_id, user_id, scope, text, source, said_at) VALUES ($1, $2, 'user', 'x', 'extractor', now())`,
			"one said at no time":        `INSERT INTO memory_requests (team_id, user_id, scope, text, source, status) VALUES ($1, $2, 'user', 'x', 'extractor', 'unsorted')`,
			"learning on from no time":   `INSERT INTO team_settings (team_id, memory_learn) SELECT $1, true WHERE $2::uuid IS NOT NULL`,
		} {
			if _, err := s.pool.Exec(t.Context(), sql, team, user); err == nil {
				t.Errorf("%s was stored", name)
			}
		}
		// A brain from before sweeps what is queued: a found fact is not.
		scalar[uuid.UUID](t, s, `INSERT INTO memory_requests (team_id, user_id, scope, text, source, said_at, status)
			VALUES ($1, $2, 'user', 'found', 'extractor', now(), 'unsorted') RETURNING id`, team, user)
		if n := scalar[int](t, s, `SELECT count(*) FROM memory_requests WHERE status = 'queued'`); n != 1 {
			t.Errorf("%d queued, want what a run asked alone", n)
		}
		if _, err := p.DownTo(t.Context(), beforeLearning); err != nil {
			t.Fatalf("down: %v", err)
		}
		if n := scalar[int](t, s, `SELECT count(*) FROM memory_requests`); n != 1 {
			t.Errorf("%d requests after going back, want the run's alone", n)
		}
	}
}
