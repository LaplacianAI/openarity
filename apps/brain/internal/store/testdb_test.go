package store

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

// migrateDSN brings a database up to the newest migration, for
// storetest.Migrated, and closes what it opened.
func migrateDSN(ctx context.Context, dsn string) error {
	s, err := New(ctx, dsn)
	if err != nil {
		return err
	}
	defer s.Close()
	_, err = s.Migrate(ctx)
	return err
}

// queryStore is a Store on a migrated database of the test's own.
func queryStore(t *testing.T) *Store {
	t.Helper()
	return open(t, storetest.Migrated(t, migrateDSN))
}

// migrationStore is a Store on an empty database of the test's own, for the
// tests of migrating itself. A database rather than a schema: the migration
// lock covers a whole database, so tests sharing one would wait on each
// other's lock, and so would two runs.
func migrationStore(t *testing.T) *Store {
	t.Helper()
	return open(t, storetest.Empty(t))
}

func open(t *testing.T, dsn string) *Store {
	t.Helper()
	s, err := New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect to the test database: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

// rawRun makes a top-level run of f's agent on transcript, for a migration
// test at an older schema: written and read without the generated queries,
// which name columns later migrations add. It returns the run's id.
func rawRun(t *testing.T, s *Store, f runFixture, transcript string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := s.pool.QueryRow(t.Context(), `
		INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, input, transcript)
		SELECT g, $1, $2, g, $3, 'triage', 'look into it', $4
		FROM gen_random_uuid() g RETURNING id`, f.team, f.session, f.agent, transcript).Scan(&id); err != nil {
		t.Fatalf("insert run: %v", err)
	}
	return id
}
