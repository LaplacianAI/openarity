package store

import (
	"testing"

	"github.com/google/uuid"
)

// channelBots is 20261231093000_channel_bots.sql, which gives each channel
// that can have bots one, with the channel's own id; beforeChannelBots is the
// migration before it.
const (
	channelBots       = 20261231093000
	beforeChannelBots = validateBackgroundEvents
)

// Every channel that can have bots gets one with its own id and its own
// settings, so a hook URL and a secret path name the bot too; custom and
// dashboard channels get none. Rolled back, the bots go and the channels keep
// their settings; migrated again, the same bots come back.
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
	wa := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name, answers_in, trigger_word)
		VALUES ($1, 'whatsapp', 'support line', 'groups', 'bill') RETURNING id`, team)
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
		var word *string
		var channel uuid.UUID
		if err := s.pool.QueryRow(t.Context(),
			`SELECT channel_id, name, answers_in, trigger_word FROM bots WHERE id = $1`, c.id,
		).Scan(&channel, &name, &answers, &word); err != nil {
			t.Fatalf("the bot of %s: %v", c.name, err)
		}
		if channel != c.id || name != c.name || answers != c.answers || deref(word) != deref(c.word) {
			t.Errorf("bot %s = channel %s, %q, %q, %q; want its own channel and settings",
				c.id, channel, name, answers, deref(word))
		}
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots b JOIN channels c ON c.id = b.channel_id
		WHERE c.provider IN ('custom', 'dashboard')`); n != 0 {
		t.Errorf("%d bots on custom or dashboard channels, want none", n)
	}

	downTo(t, s, beforeChannelBots)
	if tableExists(t, s, "bots") {
		t.Error("the bots table is left after the rollback")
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
	agent := `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, $2, 'm', 1024, 'react', 5) RETURNING id`
	f.agent = scalar[uuid.UUID](t, s, agent, f.team, "ledger")
	f.outside = scalar[uuid.UUID](t, s, agent, f.otherTeam, "counsel")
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
		{"an empty word", f.team, f.channel, nil, ptr(""), "bots_trigger_word_length"},
	} {
		if got := insertBot(t, s, c.team, c.channel, c.agent, c.word); got != c.want {
			t.Errorf("%s: refused by %q, want %q", c.name, got, c.want)
		}
	}
	for _, c := range []struct{ name, sql, want string }{
		{"an empty name", `INSERT INTO bots (team_id, channel_id, name) VALUES ($1, $2, '')`, "bots_name_present"},
		{"an empty bot user", `INSERT INTO bots (team_id, channel_id, name, bot_ref) VALUES ($1, $2, 'bot', '')`, "bots_ref_present"},
	} {
		_, err := s.pool.Exec(t.Context(), c.sql, f.team, f.channel)
		if got := constraintName(err); got != c.want {
			t.Errorf("%s: refused by %q, want %q", c.name, got, c.want)
		}
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots`); n != 0 {
		t.Fatalf("%d bots after the refusals, want none", n)
	}

	if got := insertBot(t, s, f.team, f.channel, &f.agent, ptr("bill")); got != "" {
		t.Fatalf("the first bot was refused by %q", got)
	}
	if got := insertBot(t, s, f.team, f.channel, &f.agent, nil); got != "bots_channel_agent_key" {
		t.Errorf("a second bot for the agent: refused by %q, want bots_channel_agent_key", got)
	}
	if got := insertBot(t, s, f.team, f.channel, nil, ptr("BILL")); got != "bots_channel_word_key" {
		t.Errorf("the word again in capitals: refused by %q, want bots_channel_word_key", got)
	}
	if got := insertBot(t, s, f.team, f.channel, nil, ptr("help")); got != "" {
		t.Errorf("a hub bot with its own word: refused by %q", got)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots`); n != 2 {
		t.Errorf("%d bots, want the two that were allowed", n)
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
	if n := scalar[int](t, s, `SELECT count(*) FROM bots`); n != 0 {
		t.Errorf("%d bots left after their channel went", n)
	}

	other := scalar[uuid.UUID](t, s,
		`INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'second') RETURNING id`, f.team)
	if got := insertBot(t, s, f.team, other, &f.agent, nil); got != "" {
		t.Fatalf("adding a bot again: refused by %q", got)
	}
	exec(t, s, `DELETE FROM teams WHERE id = $1`, f.team)
	if n := scalar[int](t, s, `SELECT count(*) FROM bots`); n != 0 {
		t.Errorf("%d bots left after their team went", n)
	}
}

// A custom or dashboard channel's default agent is one of its own team's; a
// conversation's agent is nulled, not refused, when the agent goes.
func TestAChannelsDefaultAgentAndAConversationsAgent(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	custom := scalar[uuid.UUID](t, s,
		`INSERT INTO channels (team_id, provider, name) VALUES ($1, 'custom', 'orders') RETURNING id`, f.team)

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
	exec(t, s, `UPDATE channels SET default_agent_id = NULL WHERE id = $1`, custom)

	session := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, agent_id)
		VALUES ($1, $2, 'u-1', 'direct', $3) RETURNING id`, f.team, custom, f.agent)
	exec(t, s, `DELETE FROM agents WHERE id = $1`, f.agent)
	if got := scalar[*uuid.UUID](t, s, `SELECT agent_id FROM sessions WHERE id = $1`, session); got != nil {
		t.Errorf("the conversation still names the deleted agent %s", got)
	}
}
