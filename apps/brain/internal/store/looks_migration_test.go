package store

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// 20261231096100_looks.sql, 20261231096200_runs_device_key.sql after it, and
// the version before.
const (
	runsDeviceKey = 20261231096200
	beforeLooks   = 20261231096000
)

// Going back leaves runs the brain before it can end, and events it knows the
// kinds of. Coming forward again works on what is left.
func TestTheLooksMigrationGoesBackWithAComputerAtWork(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), runsDeviceKey); err != nil {
		t.Fatalf("UpTo(%d): %v", runsDeviceKey, err)
	}
	later := channelsOfToday(t, s)
	a := newApp(t, s, "at-work")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	later()
	a.looks(t, run.ID, "c1")
	// By hand: the brain of today writes a column that is not there yet.
	exec(t, s, `INSERT INTO looks (run_id, look, state, screen) VALUES ($1, 'c1', $2, 'App: Mail.')`, run.ID, db.LookAnswered)
	exec(t, s, `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, 2, 'text', '{"text":"On it."}')`, run.ID)

	if _, err := p.DownTo(t.Context(), beforeLooks); err != nil {
		t.Fatalf("DownTo(%d): %v", beforeLooks, err)
	}
	for _, gone := range []string{`to_regclass('looks')`, `to_regclass('runs_device_idx')`, `to_regproc('runs_forget_looks')`} {
		if scalar[bool](t, s, `SELECT `+gone+` IS NOT NULL`) {
			t.Errorf("%s is still there", gone)
		}
	}
	if kinds := scalar[string](t, s, `SELECT string_agg(kind, ' ') FROM run_events`); kinds != "text" {
		t.Errorf("events of the kinds %q are left, want those the brain before knows", kinds)
	}
	exec(t, s, `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE id = $1`, run.ID)

	if _, err := p.UpTo(t.Context(), runsDeviceKey); err != nil {
		t.Fatalf("UpTo(%d) again: %v", runsDeviceKey, err)
	}
	for _, held := range []string{"runs_device_fkey", "run_events_kind_known"} {
		if !scalar[bool](t, s, `SELECT convalidated FROM pg_constraint WHERE conname = $1`, held) {
			t.Errorf("%s is not known to hold", held)
		}
	}
}

// A device's row going empties the runs that worked it, by an index: every run
// there ever was would be read for each device else.
func TestRunsOfAComputerAreFoundByTheirIndex(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	if !scalar[bool](t, s, `SELECT indisvalid FROM pg_index WHERE indexrelid = 'runs_device_idx'::regclass`) {
		t.Fatal("runs_device_idx is not valid")
	}
	conn, err := s.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	// A small table is read whole whatever its indexes: only whether this one
	// can serve is asked.
	if _, err := conn.Exec(t.Context(), `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := conn.Query(t.Context(), `EXPLAIN UPDATE runs SET device_id = NULL WHERE device_id = '`+uuid.NewString()+`'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	plan := ""
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan += line + "\n"
	}
	if !strings.Contains(plan, "runs_device_idx") {
		t.Errorf("the lookup does not use the index:\n%s", plan)
	}
}

// Going back leaves the windows, without their pictures.
func TestThePicturesMigrationGoesBack(t *testing.T) {
	const picture, before = 20261231096500, 20261231096400
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	there := func() bool {
		return scalar[bool](t, s, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'looks' AND column_name = 'picture' AND table_schema = current_schema())`)
	}
	for _, step := range []struct {
		to    int64
		there bool
	}{{picture, true}, {before, false}, {picture, true}} {
		if step.there {
			_, err = p.UpTo(t.Context(), step.to)
		} else {
			_, err = p.DownTo(t.Context(), step.to)
		}
		if err != nil || there() != step.there {
			t.Fatalf("at %d the column is there: %v, %v", step.to, there(), err)
		}
	}
}
