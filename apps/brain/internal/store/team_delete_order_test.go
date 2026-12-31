package store

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// A key that holds a row against its delete (RESTRICT or NO ACTION) is
// checked one step after that row goes. A team's delete is safe in any order
// when the rows that hold it are gone by then: the fewest cascades from teams
// to them is no more than to what they hold. One more, and which cascade
// Postgres runs first decides whether the team can be deleted.
func TestNoKeyInATeamWaitsOnTheOrderOfItsCascades(t *testing.T) {
	t.Parallel()
	s := queryStore(t)

	rows, err := s.pool.Query(t.Context(), `
		WITH RECURSIVE reached (rel, steps) AS (
		    SELECT 'teams'::regclass::oid, 0
		    UNION
		    SELECT c.conrelid, r.steps + 1
		    FROM pg_constraint c JOIN reached r ON r.rel = c.confrelid
		    WHERE c.contype = 'f' AND c.confdeltype = 'c' AND r.steps < 8
		), gone AS (SELECT rel, min(steps) AS steps FROM reached GROUP BY rel)
		SELECT c.conname, holder.steps > held.steps
		FROM pg_constraint c
		JOIN gone holder ON holder.rel = c.conrelid
		JOIN gone held ON held.rel = c.confrelid
		WHERE c.contype = 'f' AND c.confdeltype IN ('r', 'a') AND NOT c.condeferred
		ORDER BY c.conname`)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	var name string
	var waits bool
	if _, err := pgx.ForEachRow(rows, []any{&name, &waits}, func() error {
		seen++
		if waits {
			t.Errorf("%s can refuse a team's delete: its table goes a step after what it holds. "+
				"Give the table a team_id that references teams ON DELETE CASCADE", name)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if seen < 10 {
		t.Errorf("only %d keys read, so the catalogue query misses them", seen)
	}
}

// The delete itself, with the four cascades that matter in each order they
// can run in, and everything it owes other systems written in each.
func TestATeamIsDeletedWhateverTheOrderOfItsCascades(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	if !scalar[bool](t, s, `SELECT rolsuper FROM pg_roles WHERE rolname = current_user`) {
		t.Skip("renaming a key's trigger needs a superuser, as CI's is")
	}

	team := mustCreate(t, s, "platform")
	agent := insertAgent(t, s, team.ID, "triage")
	server := insertServer(t, s, team.ID, "github")
	skill := insertSkill(t, s, team.ID, "review")
	mustGrant(t, grantServer(t, s, team.ID, agent, server))
	mustGrant(t, grantSkill(t, s, team.ID, agent, skill))
	channel := scalar[uuid.UUID](t, s,
		`INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'acme') RETURNING id`, team.ID)
	if refused := insertBot(t, s, team.ID, channel, &agent, nil); refused != "" {
		t.Fatalf("adding a bot: refused by %q", refused)
	}
	exec(t, s, `DELETE FROM graph_outbox`)

	var want string
	for _, order := range permutations([]string{"agents", "channels", "mcp_servers", "skills"}) {
		name := strings.Join(order, ", ")
		tx, err := s.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		must := func(sql string, args ...any) {
			t.Helper()
			if _, err := tx.Exec(t.Context(), sql, args...); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		for i, table := range order {
			must(`UPDATE pg_trigger t SET tgname = 'RI_' || $1::int || '_' || t.oid
				FROM pg_constraint c
				WHERE c.oid = t.tgconstraint AND t.tgrelid = 'teams'::regclass
				  AND c.conrelid = $2::text::regclass AND c.confdeltype = 'c'`, i, table)
		}
		// A table's triggers are cached until its own row changes.
		must(`UPDATE pg_class SET relname = relname WHERE oid = 'teams'::regclass`)

		if _, err := tx.Exec(t.Context(), `DELETE FROM teams WHERE id = $1`, team.ID); err != nil {
			t.Errorf("%s: the team could not be deleted: %v", name, err)
		} else {
			var left int
			var owed string
			if err := tx.QueryRow(t.Context(), `
				SELECT (SELECT count(*) FROM agents) + (SELECT count(*) FROM mcp_servers) + (SELECT count(*) FROM skills)
				     + (SELECT count(*) FROM agent_mcp_servers) + (SELECT count(*) FROM agent_skills)
				     + (SELECT count(*) FROM channels) + (SELECT count(*) FROM bots),
				       (SELECT string_agg(DISTINCT entity || ' ' || entity_id, ', ' ORDER BY entity || ' ' || entity_id) FROM graph_outbox)
				       || '; ' || (SELECT string_agg(path, ', ' ORDER BY path) FROM deleted_secrets)`).Scan(&left, &owed); err != nil {
				t.Fatal(err)
			}
			if left != 0 {
				t.Errorf("%s: %d rows outlived the team", name, left)
			}
			if want == "" {
				want = owed
			}
			if owed != want {
				t.Errorf("%s: the graph and the secrets are owed\n%s\nwant, as in the first order,\n%s", name, owed, want)
			}
		}
		if err := tx.Rollback(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []uuid.UUID{team.ID, agent, server, skill, channel} {
		if !strings.Contains(want, id.String()) {
			t.Errorf("nothing is owed for %s: %s", id, want)
		}
	}
}

func permutations(of []string) [][]string {
	if len(of) < 2 {
		return [][]string{of}
	}
	var all [][]string
	for i := range of {
		rest := slices.Delete(slices.Clone(of), i, i+1)
		for _, p := range permutations(rest) {
			all = append(all, append([]string{of[i]}, p...))
		}
	}
	return all
}
