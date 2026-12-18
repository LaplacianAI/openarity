package store

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// What came before every channel named its agent is given the team's hub
// agent, the one that answered it until then: a bot, a custom channel, a
// dashboard conversation (not a builder's). Rolled back, the checks go and
// the agents stay; migrated again, nothing changes.
func TestEveryChannelIsGivenItsTeamsHubAgent(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), agentsNamed-1); err != nil {
		t.Fatalf("UpTo(%d): %v", agentsNamed-1, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('platform') RETURNING id`)
	hub := insertAgent(t, s, team, "hub")
	exec(t, s, `INSERT INTO team_settings (team_id, hub_agent_id) VALUES ($1, $2)`, team, hub)
	slack := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'acme') RETURNING id`, team)
	exec(t, s, `INSERT INTO bots (id, team_id, channel_id, name) VALUES ($1, $2, $1, 'acme')`, slack, team)
	custom := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'custom', 'orders') RETURNING id`, team)
	dashboard := scalar[uuid.UUID](t, s, `SELECT id FROM channels WHERE team_id = $1 AND provider = 'dashboard'`, team)
	chat := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, 'u:1', 'direct') RETURNING id`, team, dashboard)
	builder := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, builder) VALUES ($1, $2, 'u:2', 'direct', true) RETURNING id`, team, dashboard)
	// A schedule's session on the dashboard is its trigger's, which names
	// its own agent: the backfill leaves it.
	maker := mustUser(t, s)
	schedule := scalar[uuid.UUID](t, s, `INSERT INTO schedules (id, team_id, created_by, hub, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
		VALUES (gen_random_uuid(), $1, $2, true, 'daily', 'o', 'every', '86400', now(), 'UTC', 'active', now() + interval '1 day') RETURNING id`,
		team, maker)
	scheduled := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, schedule_id) VALUES ($1, $2, 'schedule:1', 'direct', $3) RETURNING id`,
		team, dashboard, schedule)
	watcher := scalar[uuid.UUID](t, s, `INSERT INTO watchers (id, team_id, created_by, hub, name, objective, source, hook_id, status)
		VALUES (gen_random_uuid(), $1, $2, true, 'gate', 'o', 'webhook', $3, 'waiting_secret') RETURNING id`,
		team, maker, "hook-"+uuid.NewString()[:16])
	watched := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, watcher_id) VALUES ($1, $2, 'watcher:1', 'direct', $3) RETURNING id`,
		team, dashboard, watcher)
	// A chat on a channel follows its bot, so the backfill names no agent
	// for it; nor for a dashboard conversation of a team with no hub agent.
	chatOnSlack := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, 'U1', 'direct') RETURNING id`,
		team, slack)
	hubless := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('hubless') RETURNING id`)
	hublessChat := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind)
		SELECT $1, id, 'u:9', 'direct' FROM channels WHERE team_id = $1 AND provider = 'dashboard' RETURNING id`, hubless)

	if _, err := p.UpTo(t.Context(), sessionsAgentsNamed); err != nil {
		t.Fatalf("UpTo(%d): %v", sessionsAgentsNamed, err)
	}
	given := func() {
		t.Helper()
		if got := scalar[*uuid.UUID](t, s, `SELECT agent_id FROM bots WHERE id = $1`, slack); got == nil || *got != hub {
			t.Errorf("the bot speaks for %v, want the team's hub agent %s", got, hub)
		}
		if got := scalar[*uuid.UUID](t, s, `SELECT default_agent_id FROM channels WHERE id = $1`, custom); got == nil || *got != hub {
			t.Errorf("the custom channel's default is %v, want %s", got, hub)
		}
		if got := scalar[*uuid.UUID](t, s, `SELECT agent_id FROM sessions WHERE id = $1`, chat); got == nil || *got != hub {
			t.Errorf("the dashboard conversation is %v's, want %s's", got, hub)
		}
		if got := scalar[*uuid.UUID](t, s, `SELECT agent_id FROM sessions WHERE id = $1`, builder); got != nil {
			t.Errorf("the builder's conversation was given agent %v, want none", got)
		}
		for name, id := range map[string]uuid.UUID{
			"the schedule's session": scheduled, "the watcher's session": watched,
			"a chat on a channel": chatOnSlack, "a conversation of a team with no hub agent": hublessChat,
		} {
			if got := scalar[*uuid.UUID](t, s, `SELECT agent_id FROM sessions WHERE id = $1`, id); got != nil {
				t.Errorf("%s was given agent %v, want none", name, got)
			}
		}
	}
	given()
	if _, err := s.pool.Exec(t.Context(), `UPDATE bots SET agent_id = NULL WHERE id = $1`, slack); constraintName(err) != "bots_agent_present" {
		t.Errorf("taking the bot's agent away: %v, want refused by bots_agent_present", err)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE channels SET default_agent_id = NULL WHERE id = $1`, custom); constraintName(err) != "channels_custom_agent_present" {
		t.Errorf("taking the custom channel's agent away: %v, want refused by channels_custom_agent_present", err)
	}

	downTo(t, s, agentsNamed-1)
	given()
	if n := scalar[int](t, s, `SELECT count(*) FROM pg_constraint WHERE conname IN ('bots_agent_present', 'channels_custom_agent_present')`); n != 0 {
		t.Errorf("%d checks left after the rollback, want none", n)
	}
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("migrating again: %v", err)
	}
	given()
	// Proven by 093660, not left NOT VALID.
	if n := scalar[int](t, s, `SELECT count(*) FROM pg_constraint
		WHERE conname IN ('bots_agent_present', 'channels_custom_agent_present') AND convalidated`); n != 2 {
		t.Errorf("%d of the two checks are validated, want both", n)
	}
}

// A team whose agentless bots or custom channels have no hub agent to be
// given stops the move with a message naming it, and nothing is changed: the
// built-in orchestrator is no agent, and the move does not guess one.
func TestATeamWithNothingToGiveStopsTheMove(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), agentsNamed-1); err != nil {
		t.Fatalf("UpTo(%d): %v", agentsNamed-1, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('platform') RETURNING id`)
	slack := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'acme') RETURNING id`, team)
	exec(t, s, `INSERT INTO bots (id, team_id, channel_id, name) VALUES ($1, $2, $1, 'acme')`, slack, team)

	_, err = p.UpTo(t.Context(), agentsNamed)
	if err == nil || !strings.Contains(err.Error(), team.String()) || !strings.Contains(err.Error(), "choose an agent") {
		t.Fatalf("UpTo(%d) = %v, want refused naming the team", agentsNamed, err)
	}
	if got := scalar[*uuid.UUID](t, s, `SELECT agent_id FROM bots WHERE id = $1`, slack); got != nil {
		t.Errorf("the refused move gave the bot %v", got)
	}
}

// A channel holding an agentless bot beside a bot of its team's hub agent
// would hold two bots of one agent once the first is given it: the move stops
// and says so, and nothing is changed.
func TestAChannelThatWouldHoldTheHubAgentTwiceStopsTheMove(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), agentsNamed-1); err != nil {
		t.Fatalf("UpTo(%d): %v", agentsNamed-1, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('platform') RETURNING id`)
	hub := insertAgent(t, s, team, "hub")
	exec(t, s, `INSERT INTO team_settings (team_id, hub_agent_id) VALUES ($1, $2)`, team, hub)
	slack := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'acme') RETURNING id`, team)
	exec(t, s, `INSERT INTO bots (id, team_id, channel_id, name) VALUES ($1, $2, $1, 'acme')`, slack, team)
	exec(t, s, `INSERT INTO bots (team_id, channel_id, name, agent_id) VALUES ($1, $2, 'hub', $3)`, team, slack, hub)

	_, err = p.UpTo(t.Context(), agentsNamed)
	if err == nil || !strings.Contains(err.Error(), "remove one first") {
		t.Fatalf("UpTo(%d) = %v, want refused", agentsNamed, err)
	}
	if got := scalar[*uuid.UUID](t, s, `SELECT agent_id FROM bots WHERE id = $1`, slack); got != nil {
		t.Errorf("the refused move gave the bot %v", got)
	}
}

// A deleted team, which a restore brings back whole, with no hub agent is
// given its oldest agent, so its restore finds every bot answered; a live
// team with none is not, and stops the move.
func TestADeletedTeamIsGivenItsOldestAgent(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), agentsNamed-1); err != nil {
		t.Fatalf("UpTo(%d): %v", agentsNamed-1, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('gone') RETURNING id`)
	first := insertAgent(t, s, team, "first")
	insertAgent(t, s, team, "second")
	slack := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'acme') RETURNING id`, team)
	exec(t, s, `INSERT INTO bots (id, team_id, channel_id, name) VALUES ($1, $2, $1, 'acme')`, slack, team)
	custom := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'custom', 'orders') RETURNING id`, team)
	exec(t, s, `UPDATE teams SET deleted_at = now() WHERE id = $1`, team)

	if _, err := p.UpTo(t.Context(), agentsNamed); err != nil {
		t.Fatalf("UpTo(%d): %v", agentsNamed, err)
	}
	if got := scalar[*uuid.UUID](t, s, `SELECT agent_id FROM bots WHERE id = $1`, slack); got == nil || *got != first {
		t.Errorf("the deleted team's bot speaks for %v, want its oldest agent %s", got, first)
	}
	if got := scalar[*uuid.UUID](t, s, `SELECT default_agent_id FROM channels WHERE id = $1`, custom); got == nil || *got != first {
		t.Errorf("the deleted team's custom channel defaults to %v, want %s", got, first)
	}
}

// A deleted team with no agent at all to give stops the move, saying how to
// mend it: restore it and choose one. Nothing is changed.
func TestADeletedTeamWithNoAgentStopsTheMove(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), agentsNamed-1); err != nil {
		t.Fatalf("UpTo(%d): %v", agentsNamed-1, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('gone') RETURNING id`)
	exec(t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'custom', 'orders')`, team)
	exec(t, s, `UPDATE teams SET deleted_at = now() WHERE id = $1`, team)

	_, err = p.UpTo(t.Context(), agentsNamed)
	if err == nil || !strings.Contains(err.Error(), team.String()) || !strings.Contains(err.Error(), "restore each") {
		t.Fatalf("UpTo(%d) = %v, want refused naming the team and the restore", agentsNamed, err)
	}
}

// Every team that stops the move is named in the one error, live and deleted
// alike, so a deploy shows them all rather than one a run.
func TestEveryTeamThatStopsTheMoveIsNamedAtOnce(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), agentsNamed-1); err != nil {
		t.Fatalf("UpTo(%d): %v", agentsNamed-1, err)
	}
	var live []uuid.UUID
	for _, name := range []string{"platform", "support"} {
		team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ($1) RETURNING id`, name)
		slack := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'acme') RETURNING id`, team)
		exec(t, s, `INSERT INTO bots (id, team_id, channel_id, name) VALUES ($1, $2, $1, 'acme')`, slack, team)
		live = append(live, team)
	}
	gone := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('gone') RETURNING id`)
	exec(t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'custom', 'orders')`, gone)
	exec(t, s, `UPDATE teams SET deleted_at = now() WHERE id = $1`, gone)

	_, err = p.UpTo(t.Context(), agentsNamed)
	if err == nil {
		t.Fatalf("UpTo(%d) succeeded, want refused", agentsNamed)
	}
	for _, team := range append(live, gone) {
		if !strings.Contains(err.Error(), team.String()) {
			t.Errorf("the refusal does not name team %s: %v", team, err)
		}
	}
	if !strings.Contains(err.Error(), "choose an agent") || !strings.Contains(err.Error(), "restore each") {
		t.Errorf("the refusal %v does not say how to mend both kinds", err)
	}
}

// The backfill of dashboard conversations commits a batch at a time and goes
// on until none is left: more conversations than one batch holds are all
// given the hub agent, and a run stopped part way and started again finishes
// the rest.
func TestEveryDashboardConversationIsGivenItsAgentPastOneBatch(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), sessionsAgentsNamed-1); err != nil {
		t.Fatalf("UpTo(%d): %v", sessionsAgentsNamed-1, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('platform') RETURNING id`)
	hub := insertAgent(t, s, team, "hub")
	exec(t, s, `INSERT INTO team_settings (team_id, hub_agent_id) VALUES ($1, $2)
		ON CONFLICT (team_id) DO UPDATE SET hub_agent_id = EXCLUDED.hub_agent_id`, team, hub)
	exec(t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind)
		SELECT $1, c.id, 'u:' || g, 'direct' FROM channels c, generate_series(1, 12001) g
		WHERE c.team_id = $1 AND c.provider = 'dashboard'`, team)
	// One already given, as a run stopped part way leaves it.
	exec(t, s, `UPDATE sessions SET agent_id = $2 WHERE team_id = $1 AND provider_ref = 'u:1'`, team, hub)

	if _, err := p.UpTo(t.Context(), sessionsAgentsNamed); err != nil {
		t.Fatalf("UpTo(%d): %v", sessionsAgentsNamed, err)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM sessions WHERE team_id = $1 AND agent_id IS NULL`, team); n != 0 {
		t.Errorf("%d conversations left with no agent, want none", n)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM sessions WHERE team_id = $1 AND agent_id = $2`, team, hub); n != 12001 {
		t.Errorf("%d conversations given the hub agent, want 12001", n)
	}
}
