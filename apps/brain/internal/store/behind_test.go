package store

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// 20261231096600_run_behind.sql, the one after it, and the version before.
const (
	runBehindProven = 20261231096700
	beforeRunBehind = 20261231096500
)

// Going back leaves runs the brain before it can end, and events of the kinds it
// knows. Coming forward again works on what is left.
func TestTheBehindMigrationGoesBackWithWorkBehindARun(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), runBehindProven); err != nil {
		t.Fatalf("UpTo(%d): %v", runBehindProven, err)
	}
	later := channelsOfToday(t, s)
	a := newApp(t, s, "at-work")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	later()
	exec(t, s, `INSERT INTO run_behind (run_id, n, call_id, tool) VALUES ($1, 1, 'c1', 'mail')`, run.ID)
	exec(t, s, `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, 1, 'behind', '{"n":1}'), ($1, 2, 'text', '{"text":"On it."}')`, run.ID)

	if _, err := p.DownTo(t.Context(), beforeRunBehind); err != nil {
		t.Fatalf("DownTo(%d): %v", beforeRunBehind, err)
	}
	for _, gone := range []string{`to_regclass('run_behind')`, `to_regproc('runs_forget_behind')`} {
		if scalar[bool](t, s, `SELECT `+gone+` IS NOT NULL`) {
			t.Errorf("%s is still there", gone)
		}
	}
	if kinds := scalar[string](t, s, `SELECT string_agg(kind, ' ') FROM run_events`); kinds != "text" {
		t.Errorf("events of the kinds %q are left", kinds)
	}
	exec(t, s, `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE id = $1`, run.ID)
	if _, err := p.UpTo(t.Context(), runBehindProven); err != nil {
		t.Fatalf("UpTo(%d) again: %v", runBehindProven, err)
	}
	if !scalar[bool](t, s, `SELECT convalidated FROM pg_constraint WHERE conname = 'run_events_kind_known'`) {
		t.Error("run_events_kind_known is not known to hold")
	}
}

// Each piece of what goes on behind a run has a number that is not given again, is
// stopped while it is at work and no later, and is told once. All of it goes with
// the run.
func TestWhatGoesOnBehindARunIsKept(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApp(t, s, "behind")
	mac, _ := a.link(t, a.person, "Mac")
	run, other := a.works(t, a.person, mac), uuid.New()
	ctx := t.Context()
	begin := func(tool string) int32 {
		n, err := s.BeginBehind(ctx, db.BeginBehindParams{RunID: run.ID, CallID: "c", Tool: tool, BeganAt: time.Now()})
		if err != nil {
			t.Fatalf("BeginBehind: %v", err)
		}
		return n
	}
	now := func() db.BehindNowRow {
		is, err := s.BehindNow(ctx, db.BehindNowParams{RunID: run.ID, Session: "its words"})
		if err != nil {
			t.Fatalf("BehindNow: %v", err)
		}
		return is
	}
	if a, b := begin("mail"), begin("logs"); a != 1 || b != 2 {
		t.Fatalf("they are %d and %d", a, b)
	}
	if is := now(); is.Waiting || len(is.Stops) != 0 {
		t.Errorf("at first it is %+v", is)
	}
	for _, c := range []struct {
		run  uuid.UUID
		n    int32
		none bool
	}{{run.ID, 1, false}, {run.ID, 1, false}, {run.ID, 3, true}, {other, 1, true}} {
		if _, err := s.StopBehind(ctx, db.StopBehindParams{RunID: c.run, N: c.n}); errors.Is(err, pgx.ErrNoRows) != c.none {
			t.Errorf("stopping %d: %v", c.n, err)
		}
	}
	exec(t, s, `INSERT INTO agent_steers (session, text) VALUES ('its words', 'stop that')`)
	if is := now(); !is.Waiting || !slices.Equal(is.Stops, []int32{1}) {
		t.Errorf("then it is %+v", is)
	}
	if err := s.EndBehind(ctx, db.EndBehindParams{RunID: run.ID, N: 1, State: "done", Output: "two mails"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StopBehind(ctx, db.StopBehindParams{RunID: run.ID, N: 1}); !errors.Is(err, pgx.ErrNoRows) || len(now().Stops) != 0 {
		t.Errorf("one that is over is stopped: %v, %v", err, now().Stops)
	}
	left, err := s.LeftBehind(ctx, run.ID)
	if err != nil || len(left) != 2 || left[0].N != 1 || left[0].Tool != "mail" || left[0].Output != "two mails" || left[0].State == nil || *left[0].State != "done" ||
		left[1] != (db.LeftBehindRow{N: 2, Tool: "logs"}) {
		t.Errorf("left are %+v, %v", left, err)
	}
	if err := s.TellBehind(ctx, db.TellBehindParams{RunID: run.ID, Ns: []int32{1, 2}}); err != nil {
		t.Fatal(err)
	}
	if left, err := s.LeftBehind(ctx, run.ID); err != nil || len(left) != 0 || scalar[string](t, s, `SELECT string_agg(output, '') FROM run_behind`) != "" {
		t.Errorf("once told, left are %+v, %v", left, err)
	}
	if n := begin("mail"); n != 3 {
		t.Errorf("the next is %d", n)
	}
	exec(t, s, `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE id = $1`, run.ID)
	if n := scalar[int](t, s, `SELECT count(*) FROM run_behind`); n != 0 {
		t.Errorf("%d are left of a run that is over", n)
	}
}

// A tool that failed behind its run counts as one that failed: what it was answered with first had
// no error. One that was cut off with its worker did not fail.
func TestWhatFailedBehindARunCounts(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	a := newApp(t, s, "fails")
	mac, _ := a.link(t, a.person, "Mac")
	for name, c := range map[string]struct {
		events []string
		want   bool
	}{
		"twice behind":              {[]string{`{"tool":"mail","state":"failed"}`, `{"tool":"mail","state":"failed"}`}, true},
		"once":                      {[]string{`{"tool":"mail","state":"failed"}`, `{"tool":"mail","state":"done"}`}, false},
		"two tools":                 {[]string{`{"tool":"mail","state":"failed"}`, `{"tool":"logs","state":"failed"}`}, false},
		"cut off":                   {[]string{`{"tool":"mail","state":"failed","cut":true}`, `{"tool":"mail","state":"failed"}`}, false},
		"once behind, and once not": {[]string{`{"tool":"mail","state":"failed"}`, `{"name":"mail","error":"no"}`}, true},
	} {
		run := a.works(t, a.person, mac)
		for i, e := range c.events {
			kind := "behind"
			if strings.Contains(e, `"name"`) {
				kind = "tool_result"
			}
			exec(t, s, `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, $2, $3, $4::jsonb)`, run.ID, i+1, kind, e)
		}
		got, err := s.RunHasRepeatedToolFailures(t.Context(), db.RunHasRepeatedToolFailuresParams{RootRunID: run.ID, AtLeast: 2})
		if err != nil || got != c.want {
			t.Errorf("%s: %v, %v; want %v", name, got, err, c.want)
		}
		exec(t, s, `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE id = $1`, run.ID)
	}
}
