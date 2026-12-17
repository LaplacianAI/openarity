package store

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// channelBots is 20261231093000_channel_bots.sql, which gives each channel
// that can have bots one, with the channel's own id; indexSessionAgents is
// the last migration of that part; beforeChannelBots is the migration before
// it, 20261231092100_validate_app_events.sql.
const (
	channelBots        = 20261231093000
	indexSessionAgents = 20261231093200
	beforeChannelBots  = 20261231092100
)

// Every channel that can have bots gets one with its own id, its own name,
// settings and times, so a hook URL and a secret path name the bot too; it
// is a hub's bot with no user yet. Custom and dashboard channels get none.
// Rolled back, the bots and the new columns go and the channels keep their
// settings; migrated again, the same bots come back.
func TestEachChannelBecomesABotWithItsOwnID(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), beforeChannelBots); err != nil {
		t.Fatalf("UpTo(%d): %v", beforeChannelBots, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('platform') RETURNING id`)
	made := time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC)
	wa := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name, answers_in, trigger_word, created_at, updated_at)
		VALUES ($1, 'whatsapp', 'support line', 'groups', 'bill', $2, $2) RETURNING id`, team, made)
	slack := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name)
		VALUES ($1, 'slack', 'acme') RETURNING id`, team)
	exec(t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'custom', 'orders')`, team)

	if _, err := p.UpTo(t.Context(), channelBots); err != nil {
		t.Fatalf("UpTo(%d): %v", channelBots, err)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots`); n != 2 {
		t.Fatalf("%d bots, want one each for the WhatsApp and Slack channels", n)
	}
	for _, c := range []struct {
		id            uuid.UUID
		name, answers string
		word          *string
	}{
		{wa, "support line", "groups", ptr("bill")},
		{slack, "acme", "everywhere", nil},
	} {
		var name, answers string
		var word, ref *string
		var channel uuid.UUID
		var agent *uuid.UUID
		if err := s.pool.QueryRow(t.Context(),
			`SELECT channel_id, name, answers_in, trigger_word, agent_id, bot_ref FROM bots WHERE id = $1`, c.id,
		).Scan(&channel, &name, &answers, &word, &agent, &ref); err != nil {
			t.Fatalf("the bot of %s: %v", c.name, err)
		}
		if channel != c.id || name != c.name || answers != c.answers || deref(word) != deref(c.word) {
			t.Errorf("bot %s = channel %s, %q, %q, %q; want its own channel and settings",
				c.id, channel, name, answers, deref(word))
		}
		if agent != nil || ref != nil {
			t.Errorf("bot %s = agent %v, user %v; want the hub's, with no user yet", c.id, agent, deref(ref))
		}
	}
	if got := scalar[time.Time](t, s, `SELECT created_at FROM bots WHERE id = $1`, wa); !got.Equal(made) {
		t.Errorf("the bot was made at %v; want the channel's %v", got, made)
	}
	// Every team has its dashboard channel; it, like the custom one, has no bot.
	if n := scalar[int](t, s, `SELECT count(*) FROM channels WHERE team_id = $1 AND provider = 'dashboard'`, team); n != 1 {
		t.Fatalf("%d dashboard channels, want the team's one", n)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots b JOIN channels c ON c.id = b.channel_id
		WHERE c.provider IN ('custom', 'dashboard')`); n != 0 {
		t.Errorf("%d bots on custom or dashboard channels, want none", n)
	}

	downTo(t, s, beforeChannelBots)
	if tableExists(t, s, "bots") {
		t.Error("the bots table is left after the rollback")
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM information_schema.columns
		WHERE (table_name = 'channels' AND column_name IN ('account_ref', 'default_agent_id'))
		   OR (table_name = 'sessions' AND column_name = 'agent_id')`); n != 0 {
		t.Errorf("%d of the new columns are left after the rollback", n)
	}
	if got := scalar[string](t, s, `SELECT trigger_word FROM channels WHERE id = $1`, wa); got != "bill" {
		t.Errorf("the rollback changed the channel's trigger word to %q", got)
	}

	if _, err := p.UpTo(t.Context(), channelBots); err != nil {
		t.Fatalf("migrating again: %v", err)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots WHERE id IN ($1, $2)`, wa, slack); n != 2 {
		t.Errorf("migrated again, %d of the two bots came back", n)
	}
}

// The keys added NOT VALID are proven, and the index built without holding
// writes is valid, once the part's last migration has run.
func TestTheChannelBotsKeysAreProvenAndIndexed(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), indexSessionAgents); err != nil {
		t.Fatalf("UpTo(%d): %v", indexSessionAgents, err)
	}
	for _, key := range []string{
		"sessions_agent_fkey", "sessions_agent_in_team", "channels_default_agent_fkey", "channels_account_ref_present",
	} {
		if !scalar[bool](t, s, `SELECT convalidated FROM pg_constraint WHERE conname = $1`, key) {
			t.Errorf("%s is left unproven", key)
		}
	}
	if !scalar[bool](t, s, `SELECT indisvalid FROM pg_index WHERE indexrelid = to_regclass('sessions_agent_idx')`) {
		t.Error("sessions_agent_idx is not valid")
	}
}

// botFixture is a team with a Slack channel and an agent, and a second team
// with an agent and a channel of its own.
type botFixture struct {
	team, channel, agent             uuid.UUID
	otherTeam, otherChannel, outside uuid.UUID
}

func newBotFixture(t *testing.T, s *Store) botFixture {
	t.Helper()
	var f botFixture
	f.team = scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('platform') RETURNING id`)
	f.otherTeam = scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('legal') RETURNING id`)
	f.channel = scalar[uuid.UUID](t, s,
		`INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'acme') RETURNING id`, f.team)
	f.otherChannel = scalar[uuid.UUID](t, s,
		`INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'legal') RETURNING id`, f.otherTeam)
	f.agent = insertAgent(t, s, f.team, "ledger")
	f.outside = insertAgent(t, s, f.otherTeam, "counsel")
	return f
}

// insertBot adds a bot and reports which key or check refused it, "" when
// none did.
func insertBot(t *testing.T, s *Store, team, channel uuid.UUID, agent *uuid.UUID, word *string) string {
	t.Helper()
	_, err := s.pool.Exec(t.Context(),
		`INSERT INTO bots (team_id, channel_id, agent_id, name, trigger_word) VALUES ($1, $2, $3, 'bot', $4)`,
		team, channel, agent, word)
	if err != nil && constraintName(err) == "" {
		t.Fatalf("adding a bot: %v", err)
	}
	return constraintName(err)
}

// insertCustomChannel adds a custom channel named name, with agent as its
// default (nil for none), and fails the test if it is refused.
func insertCustomChannel(t *testing.T, s *Store, team uuid.UUID, name string, agent *uuid.UUID) uuid.UUID {
	t.Helper()
	return scalar[uuid.UUID](t, s,
		`INSERT INTO channels (team_id, provider, name, default_agent_id) VALUES ($1, 'custom', $2, $3) RETURNING id`,
		team, name, agent)
}

// insertAgentSession adds a direct conversation on channel, started with
// agent, and fails the test if it is refused.
func insertAgentSession(t *testing.T, s *Store, team, channel uuid.UUID, ref string, agent uuid.UUID) uuid.UUID {
	t.Helper()
	return scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, agent_id)
		VALUES ($1, $2, $3, 'direct', $4) RETURNING id`, team, channel, ref, agent)
}

// A bot speaks for an agent of its own team, on a channel of its own team;
// one bot per agent in a channel, and a trigger word picks one bot whatever
// its case. Each refusal leaves no bot behind.
func TestABotBelongsToItsTeamAndPicksOneAgent(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)

	for _, c := range []struct {
		name          string
		team, channel uuid.UUID
		agent         *uuid.UUID
		word          *string
		want          string
	}{
		{"another team's agent", f.team, f.channel, &f.outside, nil, "bots_agent_fkey"},
		{"another team's channel", f.team, f.otherChannel, &f.agent, nil, "bots_channel_fkey"},
		{"an empty word", f.team, f.channel, &f.agent, ptr(""), "bots_trigger_word_length"},
	} {
		if got := insertBot(t, s, c.team, c.channel, c.agent, c.word); got != c.want {
			t.Errorf("%s: refused by %q, want %q", c.name, got, c.want)
		}
	}
	for _, c := range []struct{ name, sql, want string }{
		{"an empty name", `INSERT INTO bots (team_id, channel_id, agent_id, name) VALUES ($1, $2, $3, '')`, "bots_name_present"},
		{"an empty bot user", `INSERT INTO bots (team_id, channel_id, agent_id, name, bot_ref) VALUES ($1, $2, $3, 'bot', '')`, "bots_ref_present"},
		{"no agent", `INSERT INTO bots (team_id, channel_id, name) VALUES ($1, $2, 'bot' || $3::text)`, "bots_agent_present"},
	} {
		_, err := s.pool.Exec(t.Context(), c.sql, f.team, f.channel, f.agent)
		if got := constraintName(err); got != c.want {
			t.Errorf("%s: refused by %q, want %q", c.name, got, c.want)
		}
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots WHERE channel_id = $1`, f.channel); n != 0 {
		t.Fatalf("%d bots after the refusals, want none", n)
	}

	if got := insertBot(t, s, f.team, f.channel, &f.agent, ptr("bill")); got != "" {
		t.Fatalf("the first bot was refused by %q", got)
	}
	if got := insertBot(t, s, f.team, f.channel, &f.agent, nil); got != "bots_channel_agent_key" {
		t.Errorf("a second bot for the agent: refused by %q, want bots_channel_agent_key", got)
	}
	if got := insertBot(t, s, f.team, f.channel, new(insertAgent(t, s, f.team, "second")), ptr("BILL")); got != "bots_channel_word_key" {
		t.Errorf("the word again in capitals: refused by %q, want bots_channel_word_key", got)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots WHERE channel_id = $1`, f.channel); n != 1 {
		t.Errorf("%d bots, want the one that was allowed", n)
	}
}

// A bot always names its agent: none is refused when it is made and when
// it is changed, and the hub has no bot of its own.
func TestABotAlwaysNamesItsAgent(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)

	if got := insertBot(t, s, f.team, f.channel, nil, ptr("help")); got != "bots_agent_present" {
		t.Errorf("a bot with no agent: refused by %q, want bots_agent_present", got)
	}
	if got := insertBot(t, s, f.team, f.channel, &f.agent, nil); got != "" {
		t.Fatalf("a bot of the agent was refused by %q", got)
	}
	_, err := s.pool.Exec(t.Context(), `UPDATE bots SET agent_id = NULL WHERE channel_id = $1`, f.channel)
	if got := constraintName(err); got != "bots_agent_present" {
		t.Errorf("taking a bot's agent away: refused by %q, want bots_agent_present", got)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM pg_indexes WHERE indexname = 'bots_channel_hub_key'`); n != 0 {
		t.Error("the hub's bot key is still there")
	}
}

// An agent a bot speaks for is not deleted from under it; the channel's
// delete takes its bots, and a team's delete, which takes the agent and the
// bot together, goes through.
func TestABotsAgentStaysUntilTheBotGoes(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	if got := insertBot(t, s, f.team, f.channel, &f.agent, nil); got != "" {
		t.Fatalf("adding the bot: refused by %q", got)
	}

	_, err := s.pool.Exec(t.Context(), `DELETE FROM agents WHERE id = $1`, f.agent)
	if got := constraintName(err); got != "bots_agent_fkey" {
		t.Fatalf("deleting the bot's agent: refused by %q (err %v), want bots_agent_fkey", got, err)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM agents WHERE id = $1`, f.agent); n != 1 {
		t.Fatal("the refused delete took the agent")
	}

	exec(t, s, `DELETE FROM channels WHERE id = $1`, f.channel)
	if n := scalar[int](t, s, `SELECT count(*) FROM bots WHERE channel_id = $1`, f.channel); n != 0 {
		t.Errorf("%d bots left after their channel went", n)
	}

	other := scalar[uuid.UUID](t, s,
		`INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'second') RETURNING id`, f.team)
	if got := insertBot(t, s, f.team, other, &f.agent, nil); got != "" {
		t.Fatalf("adding a bot again: refused by %q", got)
	}
	exec(t, s, `DELETE FROM teams WHERE id = $1`, f.team)
	if n := scalar[int](t, s, `SELECT count(*) FROM bots WHERE team_id = $1`, f.team); n != 0 {
		t.Errorf("%d bots left after their team went", n)
	}
}

// A custom or dashboard channel's default agent is one of its own team's,
// not deleted from under it; an account is never empty.
func TestAChannelsDefaultAgentIsItsTeams(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	answering := answeringAgent(t, s, f.team)
	custom := insertCustomChannel(t, s, f.team, "orders", &answering)

	_, err := s.pool.Exec(t.Context(), `UPDATE channels SET account_ref = '' WHERE id = $1`, f.channel)
	if got := constraintName(err); got != "channels_account_ref_present" {
		t.Errorf("an empty account: refused by %q, want channels_account_ref_present", got)
	}
	_, err = s.pool.Exec(t.Context(), `UPDATE channels SET default_agent_id = $2 WHERE id = $1`, custom, f.outside)
	if got := constraintName(err); got != "channels_default_agent_fkey" {
		t.Errorf("another team's agent as the default: refused by %q, want channels_default_agent_fkey", got)
	}
	exec(t, s, `UPDATE channels SET default_agent_id = $2 WHERE id = $1`, custom, f.agent)
	_, err = s.pool.Exec(t.Context(), `DELETE FROM agents WHERE id = $1`, f.agent)
	if got := constraintName(err); got != "channels_default_agent_fkey" {
		t.Errorf("deleting the default agent: refused by %q, want channels_default_agent_fkey", got)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM agents WHERE id = $1`, f.agent); n != 1 {
		t.Error("the refused delete took the agent")
	}
}

// A conversation's agent is one of its own team's; deleting the agent nulls
// it rather than refusing the delete.
func TestAConversationsAgentIsOfItsOwnTeam(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)

	_, err := s.pool.Exec(t.Context(), `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, agent_id)
		VALUES ($1, $2, 'u-0', 'direct', $3)`, f.team, f.channel, f.outside)
	if got := constraintName(err); got != "sessions_agent_in_team" {
		t.Errorf("another team's agent: refused by %q, want sessions_agent_in_team", got)
	}

	session := insertAgentSession(t, s, f.team, f.channel, "u-1", f.agent)
	exec(t, s, `DELETE FROM agents WHERE id = $1`, f.agent)
	if got := scalar[*uuid.UUID](t, s, `SELECT agent_id FROM sessions WHERE id = $1`, session); got != nil {
		t.Errorf("the conversation still names the deleted agent %s", got)
	}
}

// The migrations that made and moved bots give one to exactly the channels
// whose provider the gateway says has bots (gateway.HasBots): the rule is
// said in Go and in the migrations' SQL, and this holds them to one list by
// what they do, for channels made before the bots table and between its two
// parts alike.
func TestTheMigrationsGiveBotsWhereTheGatewayLooksForThem(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	providers := []string{"slack", "telegram", "whatsapp", "custom", "dashboard"}
	made := func(team uuid.UUID) map[uuid.UUID]string {
		got := map[uuid.UUID]string{}
		for _, prov := range providers {
			id := scalar[uuid.UUID](t, s, `SELECT id FROM channels WHERE team_id = $1 AND provider = $2`, team, prov)
			got[id] = prov
		}
		return got
	}
	team := func(name string) uuid.UUID {
		id := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ($1) RETURNING id`, name)
		for _, prov := range providers {
			exec(t, s, `INSERT INTO channels (team_id, provider, name)
				SELECT $1, $2::text, $2::text WHERE NOT EXISTS
				  (SELECT 1 FROM channels WHERE team_id = $1 AND provider = $2::text)`, id, prov)
		}
		return id
	}
	check := func(when string, channels map[uuid.UUID]string) {
		t.Helper()
		for id, prov := range channels {
			has := scalar[int](t, s, `SELECT count(*) FROM bots WHERE channel_id = $1`, id) == 1
			if has != gateway.HasBots(prov) {
				t.Errorf("%s: a %s channel has a bot %v; gateway.HasBots says %v", when, prov, has, gateway.HasBots(prov))
			}
		}
	}

	if _, err := p.UpTo(t.Context(), beforeChannelBots); err != nil {
		t.Fatalf("UpTo(%d): %v", beforeChannelBots, err)
	}
	before := made(team("before"))
	if _, err := p.UpTo(t.Context(), channelBots); err != nil {
		t.Fatalf("UpTo(%d): %v", channelBots, err)
	}
	check("the backfill", before)

	between := made(team("between"))
	if _, err := p.UpTo(t.Context(), botSettings); err != nil {
		t.Fatalf("UpTo(%d): %v", botSettings, err)
	}
	check("the second copy", between)
}

// A team's delete takes its agents with the rows that name them, in one
// statement. A bot's agent and a custom channel's default hold an agent
// against its own delete (NO ACTION, checked at the statement's end, so a
// cascade that takes both rows passes), never against its team's; a
// conversation's agent is nulled by the agent's delete and never holds.
func TestATeamsDeleteTakesTheAgentsItsRowsName(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	custom := insertCustomChannel(t, s, f.team, "orders", &f.agent)
	if got := insertBot(t, s, f.team, f.channel, &f.agent, nil); got != "" {
		t.Fatalf("adding a bot: refused by %q", got)
	}
	insertAgentSession(t, s, f.team, custom, "u-1", f.agent)

	// The kind of each key: a cascade's order is Postgres's, so the outcome
	// below cannot tell RESTRICT from NO ACTION; the catalogue can.
	for _, k := range []struct{ table, key, want string }{
		{"bots", "bots_agent_fkey", "a"},
		{"channels", "channels_default_agent_fkey", "a"},
		{"sessions", "sessions_agent_fkey", "n"},
	} {
		got := scalar[string](t, s, `SELECT confdeltype::text FROM pg_constraint
			WHERE conname = $1 AND conrelid = $2::regclass`, k.key, k.table)
		if got != k.want {
			t.Errorf("%s deletes as %q, want %q (a: no action, n: set null)", k.key, got, k.want)
		}
	}

	exec(t, s, `DELETE FROM teams WHERE id = $1`, f.team)
	for _, table := range []string{"agents", "bots", "channels", "sessions"} {
		if n := scalar[int](t, s, `SELECT count(*) FROM `+table+` WHERE team_id = $1`, f.team); n != 0 {
			t.Errorf("the deleted team left %d %s", n, table)
		}
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM agents WHERE id = $1`, f.outside); n != 1 {
		t.Error("deleting one team took another team's agent")
	}
}
