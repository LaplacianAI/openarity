package store

import (
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// botsOfTheirOwn is 20261231093700_bots_of_their_own.sql, which lets a bot
// have an id, and so secrets, of its own; the migration before it is
// 20261231093600_index_run_bots.sql.
const (
	botsOfTheirOwn       = 20261231093700
	beforeBotsOfTheirOwn = 20261231093600
)

// addBot adds a bot of its own id to c's channel, speaking for agent.
func (c botConversation) addBot(t *testing.T, s *Store, agent *uuid.UUID, name string) db.Bot {
	t.Helper()
	var b db.Bot
	if err := s.pool.QueryRow(t.Context(),
		`INSERT INTO bots (team_id, channel_id, agent_id, name) VALUES ($1, $2, $3, $4)
		 RETURNING id, team_id, channel_id, agent_id, name`, c.team, c.channel.ID, agent, name,
	).Scan(&b.ID, &b.TeamID, &b.ChannelID, &b.AgentID, &b.Name); err != nil {
		t.Fatalf("adding bot %s: %v", name, err)
	}
	return b
}

// A bot's going queues its own secret path for the purge, as a channel's
// does; a channel's going queues its path and its bots' once each.
func TestABotsSecretIsDestroyedWithIt(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-secret").ID
	writer := insertAgent(t, s, team, "writer")
	c := newBotConversation(t, s, "bot-secret", nil, team)
	second := c.addBot(t, s, &writer, "writer")
	tombstoned := func(id uuid.UUID) bool {
		return scalar[int](t, s, `SELECT count(*) FROM deleted_secrets WHERE path = $1`,
			secrets.Path(team, secrets.KindChannel, id)) == 1
	}

	exec(t, s, `DELETE FROM bots WHERE id = $1`, second.ID)
	if !tombstoned(second.ID) {
		t.Error("the bot's own secret path was not queued for the purge")
	}
	if tombstoned(c.channel.ID) {
		t.Error("removing one bot queued its channel's path")
	}

	third := c.addBot(t, s, &writer, "writer again")
	exec(t, s, `DELETE FROM channels WHERE id = $1`, c.channel.ID)
	if !tombstoned(c.channel.ID) || !tombstoned(third.ID) {
		t.Error("the channel's going did not queue its own path and its bot's")
	}
}

// A waiting notice names the bot its sender wrote to, only a bot of its own
// channel; a reply goes out as its run's bot, else the channel's own.
func TestANoticeAndAReplyNameTheirBot(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-notice").ID
	writer := insertAgent(t, s, team, "writer")
	c := newBotConversation(t, s, "bot-notice", nil, team)
	second := c.addBot(t, s, &writer, "writer")
	elsewhere := newBotConversation(t, s, "bot-notice-2", nil, team)

	note := func(sender string, bot *uuid.UUID) *uuid.UUID {
		t.Helper()
		exec(t, s, `INSERT INTO pending_senders (channel_id, sender_ref, sender_name) VALUES ($1, $2, 'Asha')`, c.channel.ID, sender)
		id, err := s.NoteWaitingSender(t.Context(), db.NoteWaitingSenderParams{
			TeamID: team, ChannelID: c.channel.ID, SenderRef: sender, SessionRef: "C-1", SessionKind: "group",
			MessageRef: "m-" + sender, BotID: bot,
		})
		if err != nil {
			t.Fatalf("NoteWaitingSender(%s): %v", sender, err)
		}
		return scalar[*uuid.UUID](t, s, `SELECT bot_id FROM notices WHERE id = $1`, id)
	}
	if got := note("u-1", &second.ID); got == nil || *got != second.ID {
		t.Errorf("the notice names bot %v; want the one written to", got)
	}
	if got := note("u-2", &elsewhere.bot.ID); got != nil {
		t.Errorf("a bot of another channel was named on the notice: %v", got)
	}
	theirs := newBotConversation(t, s, "bot-notice-theirs", nil, mustCreate(t, s, "platform-bot-notice-2").ID)
	_, err := s.pool.Exec(t.Context(), `UPDATE notices SET bot_id = $2 WHERE channel_id = $1`, c.channel.ID, theirs.bot.ID)
	if got := constraintName(err); got != "notices_bot_in_team" {
		t.Errorf("another team's bot on a notice: refused by %q, want notices_bot_in_team", got)
	}

	r, err := c.startRunOn(t, s, &second.ID, "hello")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	if _, err := s.InsertReply(t.Context(), db.InsertReplyParams{RunID: r.ID, Kind: "answer", Text: "hi"}); err != nil {
		t.Fatalf("InsertReply: %v", err)
	}
	rows := claimReplies(t, s.Queries, 60)
	if len(rows) != 1 || rows[0].RunBotID == nil || *rows[0].RunBotID != second.ID ||
		rows[0].OwnBotID == nil || *rows[0].OwnBotID != c.bot.ID {
		t.Errorf("claimed %+v; want the run's bot and the channel's own", rows)
	}
}

// Every bot on a live team's channel of the providers asked is listed for
// pointing at its own hook again, a bot of its own id too.
func TestEveryLiveBotIsListedToReconnect(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-live").ID
	writer := insertAgent(t, s, team, "writer")
	ch, own, err := s.CreateChannelWithBot(t.Context(),
		db.CreateChannelParams{TeamID: team, Provider: "telegram", Name: "acme-tg"}, &db.CreateBotParams{})
	if err != nil {
		t.Fatalf("CreateChannelWithBot: %v", err)
	}
	c := botConversation{conversation: conversation{team: team, channel: ch}, bot: *own}
	second := c.addBot(t, s, &writer, "writer")
	slack := newBotConversation(t, s, "bot-live-slack", nil, team)

	rows, err := s.ListLiveBotsOf(t.Context(), []string{"telegram"})
	if err != nil {
		t.Fatalf("ListLiveBotsOf: %v", err)
	}
	got := map[uuid.UUID]bool{}
	for _, r := range rows {
		if r.TeamID == team {
			got[r.ID] = true
		}
	}
	if !got[own.ID] || !got[second.ID] || got[slack.bot.ID] || len(got) != 2 {
		t.Errorf("listed %v; want the Telegram channel's two bots, not the Slack one", got)
	}
}

// Rolled back, the notice's bot and the bots' tombstone go; migrated again,
// they come back.
func TestBotsOfTheirOwnRollBack(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), botsOfTheirOwn); err != nil {
		t.Fatalf("UpTo(%d): %v", botsOfTheirOwn, err)
	}
	downTo(t, s, beforeBotsOfTheirOwn)
	if n := scalar[int](t, s, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'notices' AND column_name = 'bot_id'`); n != 0 {
		t.Error("notices.bot_id is left after the rollback")
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM pg_trigger WHERE tgname = 'bots_tombstone_deleted_secrets'`); n != 0 {
		t.Error("the bots tombstone is left after the rollback")
	}
	if _, err := p.UpTo(t.Context(), botsOfTheirOwn); err != nil {
		t.Fatalf("migrating again: %v", err)
	}
}
