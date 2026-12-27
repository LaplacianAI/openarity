package store

import (
	"testing"

	"github.com/google/uuid"
)

// 20261231096300_schedules_name_agents.sql, and the check proven after it.
const (
	schedulesNameAgents       = 20261231096300
	schedulesNameAgentsProven = 20261231096400
)

// What the hub ran is given its team's hub agent and runs on; in a team that
// chose none, what was active pauses for a person to choose, and the rest is
// as it was. A change waiting to give one to the hub follows the same rule.
func TestWhatTheHubRanIsGivenItsAgentOrPauses(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), schedulesNameAgents-1); err != nil {
		t.Fatalf("UpTo(%d): %v", schedulesNameAgents-1, err)
	}
	maker := mustUser(t, s)
	chose := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('chose') RETURNING id`)
	lead, scout := insertAgent(t, s, chose, "lead"), insertAgent(t, s, chose, "scout")
	exec(t, s, `INSERT INTO team_settings (team_id, hub_agent_id) VALUES ($1, $2)`, chose, lead)
	none := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('none') RETURNING id`)
	exec(t, s, `INSERT INTO team_settings (team_id) VALUES ($1)`, none)

	schedule := func(team uuid.UUID, name, status string, reason *string, agent *uuid.UUID, hub bool, pending *string) uuid.UUID {
		t.Helper()
		return scalar[uuid.UUID](t, s, `INSERT INTO schedules (id, team_id, created_by, agent_id, hub, name, objective, kind, rule, anchor, timezone,
			status, paused_reason, next_fire_at, retry_at, pending, pending_run, pending_at, yes_code)
			VALUES (gen_random_uuid(), $1, $2, $3, $4, $5, 'o', 'every', '86400', now(), 'UTC', $6::text, $7,
			        CASE WHEN $6::text = 'active' THEN now() + interval '1 day' END, now(), $8::jsonb,
			        CASE WHEN $8::jsonb IS NOT NULL THEN gen_random_uuid() END, CASE WHEN $8::jsonb IS NOT NULL THEN now() END,
			        CASE WHEN $8::jsonb IS NOT NULL THEN '4821' END) RETURNING id`,
			team, maker, agent, hub, name, status, reason, pending)
	}
	watcher := func(team uuid.UUID, name, status string, pending *string) uuid.UUID {
		t.Helper()
		target := scalar[uuid.UUID](t, s, `INSERT INTO watch_targets (id, kind, url, host, next_check_at)
			VALUES (gen_random_uuid(), 'web_page', 'https://example.test/' || $1::text, 'example.test', now()) RETURNING id`, name)
		return scalar[uuid.UUID](t, s, `INSERT INTO watchers (id, team_id, created_by, hub, name, objective, source, target_id, every_seconds, status,
			next_check_at, pending, pending_run, pending_at, yes_code)
			VALUES (gen_random_uuid(), $1, $2, true, $3, 'o', 'web_page', $4, 3600, $5, now(), $6::jsonb,
			        CASE WHEN $6::jsonb IS NOT NULL THEN gen_random_uuid() END, CASE WHEN $6::jsonb IS NOT NULL THEN now() END,
			        CASE WHEN $6::jsonb IS NOT NULL THEN '4821' END) RETURNING id`, team, maker, name, target, status, pending)
	}
	ptr := func(v string) *string { return &v }
	toHub := ptr(`{"action":"change","schedule":{"Name":"later","AgentID":null,"Hub":true}}`)
	renamed := ptr(`{"action":"change","schedule":{"Name":"later","AgentID":null,"Hub":false}}`)
	onlyToHub := ptr(`{"action":"change","schedule":{"Name":null,"AgentID":null,"Hub":true}}`)
	watchToHub := ptr(`{"action":"change","watcher":{"AgentID":null,"Hub":true}}`)
	watchLater := ptr(`{"action":"change","watcher":{"Name":"later","AgentID":null,"Hub":true}}`)

	ran := schedule(chose, "ran", "active", nil, nil, true, nil)
	paused := schedule(chose, "paused", "paused", ptr("by_person"), nil, true, nil)
	named := schedule(chose, "named", "active", nil, &scout, false, toHub)
	gone := schedule(chose, "gone", "paused", ptr("target_gone"), nil, false, renamed)
	ranWatcher := watcher(chose, "ran", "active", watchToHub)
	orphan := schedule(none, "orphan", "active", nil, nil, true, toHub)
	settled := schedule(none, "settled", "active", nil, nil, true, onlyToHub)
	resting := schedule(none, "resting", "paused", ptr("failing"), nil, true, renamed)
	done := schedule(none, "done", "done", nil, nil, true, nil)
	orphanWatcher := watcher(none, "orphan", "active", watchToHub)
	laterWatcher := watcher(none, "later", "active", watchLater)

	if _, err := p.UpTo(t.Context(), schedulesNameAgentsProven); err != nil {
		t.Fatalf("UpTo(%d): %v", schedulesNameAgentsProven, err)
	}
	// is what a row became: who runs it, its status and reason, whether it is
	// due, and what waits on it.
	is := func(table string, id uuid.UUID, want string) {
		t.Helper()
		due := map[string]string{"schedules": "next_fire_at IS NOT NULL", "watchers": "next_check_at IS NOT NULL"}[table]
		got := scalar[string](t, s, `SELECT concat_ws(' ', coalesce((SELECT name FROM agents WHERE id = x.agent_id), 'nobody'), status, paused_reason,
			CASE WHEN `+due+` THEN 'due' END,
			CASE WHEN pending IS NOT NULL THEN 'asked:' || coalesce((SELECT name FROM agents WHERE id::text =
				coalesce(pending #>> '{schedule,AgentID}', pending #>> '{watcher,AgentID}')), 'no agent') || ':' || yes_code END)
			FROM `+table+` x WHERE id = $1 AND NOT hub`, id)
		if got != want {
			t.Errorf("%s %s is %q, want %q", table, scalar[string](t, s, `SELECT name FROM `+table+` WHERE id = $1`, id), got, want)
		}
	}
	is("schedules", ran, "lead active due")
	is("schedules", paused, "lead paused by_person")
	is("schedules", named, "scout active due asked:lead:4821")
	is("schedules", gone, "nobody paused no_agent asked:no agent:4821")
	is("watchers", ranWatcher, "lead active due asked:lead:4821")
	is("schedules", orphan, "nobody paused no_agent asked:no agent:4821")
	is("schedules", settled, "nobody paused no_agent")
	is("schedules", resting, "nobody paused failing asked:no agent:4821")
	is("schedules", done, "nobody done")
	is("watchers", orphanWatcher, "nobody paused no_agent")
	is("watchers", laterWatcher, "nobody paused no_agent asked:no agent:4821")
	// What is left of a change that also gave one to the hub is the rest of it.
	for table, id := range map[string]uuid.UUID{"schedule": orphan, "watcher": laterWatcher} {
		if got := scalar[string](t, s, `SELECT pending ->> '`+table+`' FROM `+table+`s WHERE id = $1`, id); got != `{"Name": "later", "AgentID": null}` {
			t.Errorf("what waits on the %s changes %s, want its name alone", table, got)
		}
	}
	if n := scalar[int](t, s, `SELECT count(*)::int FROM schedules WHERE status = 'paused' AND paused_reason = 'no_agent' AND retry_at IS NOT NULL AND id = $1`, orphan); n != 0 {
		t.Error("one paused still waits to be tried again")
	}

	for table, id := range map[string]uuid.UUID{"schedules": ran, "watchers": ranWatcher} {
		if _, err := s.pool.Exec(t.Context(), `UPDATE `+table+` SET hub = true, agent_id = NULL WHERE id = $1`, id); constraintName(err) != table+"_not_the_hubs" {
			t.Errorf("giving one of the %s to the hub: %v, want refused", table, err)
		}
		if ok := scalar[bool](t, s, `SELECT bool_and(convalidated) FROM pg_constraint WHERE conrelid = $1::text::regclass AND contype = 'c'`, table); !ok {
			t.Errorf("a check on %s is not proven", table)
		}
	}

	// Rolled back, the agents given stay, and one with none reads as the code
	// before reads an agent deleted.
	downTo(t, s, schedulesNameAgents-1)
	is("schedules", ran, "lead active due")
	is("schedules", settled, "nobody paused target_gone")
	is("watchers", orphanWatcher, "nobody paused target_gone")
	if _, err := p.UpTo(t.Context(), schedulesNameAgentsProven); err != nil {
		t.Fatalf("again: %v", err)
	}
	is("schedules", settled, "nobody paused no_agent")
	is("schedules", ran, "lead active due")
}
