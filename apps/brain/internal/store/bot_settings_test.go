package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/dbkeys"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

// botSettings is 20261231093300_bot_settings.sql, which moves where a channel
// answers and its trigger word onto its bot; indexSessionAgents
// (channel_bots_test.go) is the migration before it.
const botSettings = 20261231093300

// settingsChannels are the channels a store at indexSessionAgents holds.
type settingsChannels struct {
	copied, made, changed, custom, dashboard uuid.UUID
}

// migrateToBeforeBotSettings brings a fresh store to indexSessionAgents and
// adds, with raw SQL since the generated queries name the newest columns, a
// channel the first copy gave a bot, one it gave a bot whose settings
// changed after it, one made after it (so with no bot), and a custom channel
// and the team's dashboard channel.
func migrateToBeforeBotSettings(t *testing.T) (*Store, settingsChannels) {
	t.Helper()
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), beforeChannelBots); err != nil {
		t.Fatalf("UpTo(%d): %v", beforeChannelBots, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('platform') RETURNING id`)
	channel := `INSERT INTO channels (team_id, provider, name, answers_in, trigger_word)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`
	var c settingsChannels
	c.copied = scalar[uuid.UUID](t, s, channel, team, "whatsapp", "copied", "groups", "bill")
	c.changed = scalar[uuid.UUID](t, s, channel, team, "whatsapp", "changed", "everywhere", nil)
	if _, err := p.UpTo(t.Context(), channelBots); err != nil {
		t.Fatalf("UpTo(%d): %v", channelBots, err)
	}
	// After the first copy: a change to a channel it copied, and a channel it
	// never saw.
	exec(t, s, `UPDATE channels SET answers_in = 'direct', trigger_word = 'amy' WHERE id = $1`, c.changed)
	if answers, _ := botSettingsOf(t, s, c.changed); answers != "everywhere" {
		t.Fatalf("the changed channel's bot already reads %q before the move", answers)
	}
	c.made = scalar[uuid.UUID](t, s, channel, team, "slack", "made", "direct", "joe")
	c.custom = scalar[uuid.UUID](t, s, channel, team, "custom", "orders", "everywhere", nil)
	// A team is made with its dashboard channel.
	c.dashboard = scalar[uuid.UUID](t, s, `SELECT id FROM channels WHERE team_id = $1 AND provider = 'dashboard'`, team)
	if _, err := p.UpTo(t.Context(), indexSessionAgents); err != nil {
		t.Fatalf("UpTo(%d): %v", indexSessionAgents, err)
	}
	return s, c
}

func botSettingsOf(t *testing.T, s *Store, id uuid.UUID) (answers string, word *string) {
	t.Helper()
	if err := s.pool.QueryRow(t.Context(),
		`SELECT answers_in, trigger_word FROM bots WHERE id = $1`, id).Scan(&answers, &word); err != nil {
		t.Fatalf("the bot %s: %v", id, err)
	}
	return answers, word
}

func channelsHaveSettings(t *testing.T, s *Store) bool {
	t.Helper()
	return scalar[int](t, s, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'channels' AND column_name IN ('answers_in', 'trigger_word')`) == 2
}

// A channel made after the first copy, and one whose settings changed after
// it, end with a bot that carries the channel's settings as they are now;
// custom and dashboard channels still get none; the columns leave channels.
func TestBotSettingsMoveToTheBotWhateverChangedSinceTheFirstCopy(t *testing.T) {
	s, c := migrateToBeforeBotSettings(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots WHERE id = $1`, c.made); n != 0 {
		t.Fatalf("the channel made after the first copy has %d bots before the move, want none", n)
	}
	if _, err := p.UpTo(t.Context(), botSettings); err != nil {
		t.Fatalf("UpTo(%d): %v", botSettings, err)
	}

	for _, w := range []struct {
		name    string
		id      uuid.UUID
		answers string
		word    *string
	}{
		{"copied", c.copied, "groups", ptr("bill")},
		{"changed", c.changed, "direct", ptr("amy")},
		{"made", c.made, "direct", ptr("joe")},
	} {
		answers, word := botSettingsOf(t, s, w.id)
		if answers != w.answers || deref(word) != deref(w.word) {
			t.Errorf("the bot of the %s channel = %q, %q; want %q, %q", w.name, answers, deref(word), w.answers, deref(w.word))
		}
		if ch := scalar[uuid.UUID](t, s, `SELECT channel_id FROM bots WHERE id = $1`, w.id); ch != w.id {
			t.Errorf("the bot of the %s channel is on channel %s, want its own", w.name, ch)
		}
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots WHERE channel_id IN ($1, $2)`, c.custom, c.dashboard); n != 0 {
		t.Errorf("%d bots on the custom and dashboard channels, want none", n)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'channels' AND column_name IN ('answers_in', 'trigger_word')`); n != 0 {
		t.Error("channels still has answers_in or trigger_word")
	}
}

// Rolled back, each channel takes its settings from the bot of its id, and a
// channel with no bot keeps the defaults.
func TestBotSettingsRollBackOntoTheirChannels(t *testing.T) {
	s, c := migrateToBeforeBotSettings(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), botSettings); err != nil {
		t.Fatalf("UpTo(%d): %v", botSettings, err)
	}
	exec(t, s, `UPDATE bots SET answers_in = 'groups', trigger_word = 'eve' WHERE id = $1`, c.copied)

	downTo(t, s, indexSessionAgents)
	if !channelsHaveSettings(t, s) {
		t.Fatal("rolled back, channels lacks answers_in or trigger_word")
	}
	for _, w := range []struct {
		name    string
		id      uuid.UUID
		answers string
		word    *string
	}{
		{"copied", c.copied, "groups", ptr("eve")},
		{"made", c.made, "direct", ptr("joe")},
		{"custom", c.custom, "everywhere", nil},
	} {
		var answers string
		var word *string
		if err := s.pool.QueryRow(t.Context(),
			`SELECT answers_in, trigger_word FROM channels WHERE id = $1`, w.id).Scan(&answers, &word); err != nil {
			t.Fatalf("the %s channel: %v", w.name, err)
		}
		if answers != w.answers || deref(word) != deref(w.word) {
			t.Errorf("the %s channel = %q, %q; want %q, %q", w.name, answers, deref(word), w.answers, deref(w.word))
		}
	}
}

// A channel that holds two bots, or one whose bot has another id, cannot take
// its settings back from a single bot, so the rollback is refused and changes
// nothing.
func TestBotSettingsRollBackIsRefusedForABotNotOfTheChannelsOwnID(t *testing.T) {
	for _, c := range []struct {
		name string
		// extra adds the bot that makes the rollback ambiguous.
		extra string
	}{
		{"a second bot", `WITH a AS (
			INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
			SELECT team_id, 'second', 'test/model', 1024, 'react', 5 FROM channels WHERE id = $1
			RETURNING id, team_id)
			INSERT INTO bots (team_id, channel_id, agent_id, name) SELECT a.team_id, $1, a.id, 'second' FROM a`},
		{"a bot of another id", `UPDATE bots SET id = gen_random_uuid() WHERE id = $1`},
		{"a bot with an agent", `WITH a AS (
			INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
			SELECT team_id, 'speaker', 'test/model', 1024, 'react', 5 FROM channels WHERE id = $1
			RETURNING id)
			UPDATE bots SET agent_id = (SELECT id FROM a) WHERE id = $1`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, ch := migrateToBeforeBotSettings(t)
			p, err := s.provider()
			if err != nil {
				t.Fatalf("provider: %v", err)
			}
			if _, err := p.UpTo(t.Context(), botSettings); err != nil {
				t.Fatalf("UpTo(%d): %v", botSettings, err)
			}
			exec(t, s, c.extra, ch.copied)
			bots := scalar[int](t, s, `SELECT count(*) FROM bots`)

			_, err = p.DownTo(t.Context(), indexSessionAgents)
			if err == nil || !strings.Contains(err.Error(), "first") {
				t.Fatalf("rolling back = %v, want a refusal saying what to clear first", err)
			}
			if channelsHaveSettings(t, s) {
				t.Error("the refused rollback gave channels its columns back")
			}
			if n := scalar[int](t, s, `SELECT count(*) FROM bots`); n != bots {
				t.Errorf("the refused rollback changed the bots, %d before and %d after", bots, n)
			}
			if v := scalar[int64](t, s, `SELECT max(version_id) FROM goose_db_version WHERE is_applied`); v != botSettings {
				t.Errorf("the schema is at %d after the refusal, want %d", v, botSettings)
			}
		})
	}
}

// A custom or dashboard channel with a setting that is not the default has no
// bot to keep it: the move is refused, and nothing changes.
func TestBotSettingsAreRefusedForACustomChannelWithSettings(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), indexSessionAgents); err != nil {
		t.Fatalf("UpTo(%d): %v", indexSessionAgents, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('platform') RETURNING id`)
	exec(t, s, `INSERT INTO channels (team_id, provider, name, answers_in) VALUES ($1, 'custom', 'orders', 'direct')`, team)

	_, err = p.UpTo(t.Context(), botSettings)
	if err == nil || !strings.Contains(err.Error(), "clear them first") {
		t.Fatalf("moving the settings = %v, want a refusal naming the custom channel's", err)
	}
	if !channelsHaveSettings(t, s) {
		t.Error("the refused move dropped the columns")
	}
	if v := scalar[int64](t, s, `SELECT max(version_id) FROM goose_db_version WHERE is_applied`); v != indexSessionAgents {
		t.Errorf("the schema is at %d after the refusal, want %d", v, indexSessionAgents)
	}
}

// A bot's updated_at moves only when its settings change: an edit that sends
// what is there, or nothing, leaves it.
func TestABotChangesOnlyWhenItsSettingsDo(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	word, none := "@ledger", ""
	same, other := "everywhere", "groups"
	for _, c := range []struct {
		name   string
		word   *string // the bot's word before the edit
		edit   db.UpdateBotParams
		moves  bool
		wantTW *string
	}{
		{"the same answers_in", nil, db.UpdateBotParams{AnswersIn: &same}, false, nil},
		{"nothing sent", &word, db.UpdateBotParams{}, false, &word},
		{"the same word", &word, db.UpdateBotParams{TriggerWord: &word}, false, &word},
		{"no word taken from none", nil, db.UpdateBotParams{TriggerWord: &none}, false, nil},
		{"a word taken away", &word, db.UpdateBotParams{TriggerWord: &none}, true, nil},
		{"another answers_in", nil, db.UpdateBotParams{AnswersIn: &other}, true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			team := mustCreate(t, s, "platform-bot-updated-"+uuid.NewString()[:8]).ID
			ch := mustCreateChannel(t, s, team, "whatsapp", "number")
			exec(t, s, `UPDATE bots SET trigger_word = $2, updated_at = now() - interval '1 hour' WHERE id = $1`, ch.ID, c.word)
			before := scalar[time.Time](t, s, `SELECT updated_at FROM bots WHERE id = $1`, ch.ID)

			c.edit.ID, c.edit.TeamID = ch.ID, team
			b, err := s.UpdateBot(t.Context(), c.edit)
			if err != nil {
				t.Fatalf("UpdateBot: %v", err)
			}
			if moved := b.UpdatedAt.After(before); moved != c.moves {
				t.Errorf("updated_at moved %v, want %v", moved, c.moves)
			}
			if deref(b.TriggerWord) != deref(c.wantTW) {
				t.Errorf("trigger word %q, want %q", deref(b.TriggerWord), deref(c.wantTW))
			}
		})
	}
}

// Two edits of one bot at once each keep what the other changed: the second,
// waiting on the first, reads the bot as the first left it, so a setting it
// was not sent is not put back as it was.
func TestTwoEditsOfABotAtOnceKeepEachOthersChange(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-race-"+uuid.NewString()[:8]).ID
	ch := mustCreateChannel(t, s, team, "whatsapp", "number")
	groups, word := "groups", "@ledger"

	first, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = first.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := db.New(first).UpdateBot(t.Context(), db.UpdateBotParams{ID: ch.ID, TeamID: team, AnswersIn: &groups}); err != nil {
		t.Fatalf("the first edit: %v", err)
	}
	var firstPID int
	if err := first.QueryRow(t.Context(), `SELECT pg_backend_pid()`).Scan(&firstPID); err != nil {
		t.Fatalf("the first edit's backend: %v", err)
	}

	type result struct {
		b   db.Bot
		err error
	}
	second := make(chan result, 1)
	go func() {
		b, err := s.UpdateBot(t.Context(), db.UpdateBotParams{ID: ch.ID, TeamID: team, TriggerWord: &word})
		second <- result{b, err}
	}()
	// The second edit is waiting on the first's lock before the first commits:
	// blocked by the first's backend itself, which no parallel test shares.
	storetest.WaitBlockedOn(t, s.pool, firstPID, "the second edit waiting on the first")
	if err := first.Commit(t.Context()); err != nil {
		t.Fatalf("commit: %v", err)
	}

	got := <-second
	if got.err != nil {
		t.Fatalf("the second edit: %v", got.err)
	}
	if got.b.AnswersIn != groups || deref(got.b.TriggerWord) != word {
		t.Errorf("after both edits: answers in %q, word %q; want %q and %q", got.b.AnswersIn, deref(got.b.TriggerWord), groups, word)
	}
}

// A channel is given another agent in its edit: a bot's own, or a custom
// channel's default; an edit that sends none leaves it, and another team's
// agent is refused by the key that holds an agent to the row's team.
func TestAChannelIsGivenAnotherAgentInItsEdit(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-agent-edit-"+uuid.NewString()[:8]).ID
	next := insertAgent(t, s, team, "next")

	ch := mustCreateChannel(t, s, team, "whatsapp", "number")
	_, b, err := s.UpdateChannelAndBot(t.Context(), db.UpdateChannelParams{ID: ch.ID, TeamID: team}, db.UpdateBotParams{AgentID: &next})
	if err != nil || b == nil || b.AgentID == nil || *b.AgentID != next {
		t.Fatalf("UpdateChannelAndBot = %+v, %v; want the bot speaking for %s", b, err, next)
	}
	word := "@ledger"
	if _, b, err = s.UpdateChannelAndBot(t.Context(), db.UpdateChannelParams{ID: ch.ID, TeamID: team}, db.UpdateBotParams{TriggerWord: &word}); err != nil || *b.AgentID != next {
		t.Errorf("an edit naming no agent left the bot %v, %v; want it kept", b.AgentID, err)
	}

	custom := mustCreateChannel(t, s, team, "custom", "orders")
	got, _, err := s.UpdateChannelAndBot(t.Context(), db.UpdateChannelParams{ID: custom.ID, TeamID: team, DefaultAgentID: &next}, db.UpdateBotParams{})
	if err != nil || got.DefaultAgentID == nil || *got.DefaultAgentID != next {
		t.Errorf("the custom channel's default = %v, %v; want %s", got.DefaultAgentID, err, next)
	}

	elsewhere := insertAgent(t, s, mustCreate(t, s, "elsewhere-"+uuid.NewString()[:8]).ID, "theirs")
	if _, _, err := s.UpdateChannelAndBot(t.Context(), db.UpdateChannelParams{ID: ch.ID, TeamID: team}, db.UpdateBotParams{AgentID: &elsewhere}); !dbkeys.IsAgentRefused(err) {
		t.Errorf("another team's agent: %v; want refused by the agent's key", err)
	}
}

// An edit to a channel whose provider has bots but which has lost its bot is
// ErrNoBot, and nothing is changed: a fault, not a channel saved as if it
// answered everything.
func TestAnEditToAChannelWithItsBotGoneChangesNothing(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-gone-"+uuid.NewString()[:8]).ID
	next := insertAgent(t, s, team, "next")
	ch := mustCreateChannel(t, s, team, "telegram", "support")
	exec(t, s, `DELETE FROM bots WHERE channel_id = $1`, ch.ID)

	for name, bot := range map[string]db.UpdateBotParams{
		"a bot read":    {},
		"a bot written": {AgentID: &next},
	} {
		_, got, err := s.UpdateChannelAndBot(t.Context(),
			db.UpdateChannelParams{ID: ch.ID, TeamID: team, NotifyStrangers: pgtype.Bool{Bool: !ch.NotifyStrangers, Valid: true}}, bot)
		if !errors.Is(err, ErrNoBot) || got != nil {
			t.Errorf("%s: UpdateChannelAndBot = %v, %v; want ErrNoBot", name, got, err)
		}
		if n := scalar[bool](t, s, `SELECT notify_strangers FROM channels WHERE id = $1`, ch.ID); n != ch.NotifyStrangers {
			t.Errorf("%s: the refused edit changed notify_strangers to %v", name, n)
		}
	}
}
