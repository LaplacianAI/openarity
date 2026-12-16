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

	// The channel's own bot shares the channel's path: its going alone,
	// the channel living on, queues nothing the channel still reads.
	exec(t, s, `DELETE FROM bots WHERE id = $1`, c.bot.ID)
	if tombstoned(c.channel.ID) {
		t.Error("removing the channel's own bot queued the path the channel still reads")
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
	if len(rows) != 1 || rows[0].BotID == nil || *rows[0].BotID != second.ID {
		t.Errorf("claimed %+v; want it to go out as the run's bot", rows)
	}
}

// A reply or a notice goes out only as a bot of its own channel: a run or a
// notice naming another channel's bot, even the team's own, goes out as its
// channel's own bot, never with that channel's credentials. A bot deleted
// before its reply went leaves the reply to the channel's own bot, and the
// notice naming it stays, naming none.
func TestASendGoesOutAsABotOfItsOwnChannel(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-send").ID
	writer := insertAgent(t, s, team, "writer")
	c := newBotConversation(t, s, "bot-send", nil, team)
	second := c.addBot(t, s, &writer, "writer")
	elsewhere := newBotConversation(t, s, "bot-send-2", nil, team)

	r, err := c.startRunOn(t, s, &second.ID, "hello")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	reply := func() db.ClaimDueRepliesRow {
		t.Helper()
		exec(t, s, `DELETE FROM replies WHERE run_id = $1`, r.ID)
		if _, err := s.InsertReply(t.Context(), db.InsertReplyParams{RunID: r.ID, Kind: "answer", Text: "hi"}); err != nil {
			t.Fatalf("InsertReply: %v", err)
		}
		var mine []db.ClaimDueRepliesRow
		for _, row := range claimReplies(t, s.Queries, 60) {
			if row.RunID == r.ID {
				mine = append(mine, row)
			}
		}
		if len(mine) != 1 {
			t.Fatalf("claimed %d replies of the run, want 1", len(mine))
		}
		return mine[0]
	}
	notice := func() db.ClaimDueNoticesRow {
		t.Helper()
		for _, row := range claimNotices(t, s) {
			if row.ChannelID == c.channel.ID {
				return row
			}
		}
		t.Fatal("the channel's notice was not claimed")
		return db.ClaimDueNoticesRow{}
	}
	exec(t, s, `INSERT INTO notices (team_id, channel_id, bot_id, sender_ref, session_ref, session_kind, in_reply_to, kind)
		VALUES ($1, $2, $3, 'u-1', 'C-1', 'group', 'm-1', 'waiting')`, team, c.channel.ID, elsewhere.bot.ID)
	exec(t, s, `UPDATE runs SET bot_id = $2 WHERE id = $1`, r.ID, elsewhere.bot.ID)

	if got := reply().BotID; got == nil || *got != c.bot.ID {
		t.Errorf("a reply of a run naming another channel's bot goes out as %v, want the channel's own %s", got, c.bot.ID)
	}
	if got := notice().BotID; got == nil || *got != c.bot.ID {
		t.Errorf("a notice naming another channel's bot goes out as %v, want the channel's own %s", got, c.bot.ID)
	}

	exec(t, s, `UPDATE runs SET bot_id = $2 WHERE id = $1`, r.ID, second.ID)
	exec(t, s, `UPDATE notices SET bot_id = $2, status = 'pending', next_attempt_at = now() WHERE channel_id = $1`, c.channel.ID, second.ID)
	exec(t, s, `DELETE FROM bots WHERE id = $1`, second.ID)
	if got := reply().BotID; got == nil || *got != c.bot.ID {
		t.Errorf("a reply whose bot was deleted goes out as %v, want the channel's own %s", got, c.bot.ID)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM notices WHERE channel_id = $1 AND bot_id IS NULL`, c.channel.ID); n != 1 {
		t.Errorf("%d notices left naming no bot after it went, want the one, kept", n)
	}
	if got := notice().BotID; got == nil || *got != c.bot.ID {
		t.Errorf("a notice whose bot was deleted goes out as %v, want the channel's own %s", got, c.bot.ID)
	}
}

// A sender let in is told so by the bot they wrote to, as they were told
// they were waiting: a person who wrote to one bot may not be reachable by
// another. A bot of another channel is never kept for them.
func TestAnAdmittedNoticeGoesOutAsTheBotWrittenTo(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	for _, c := range []struct {
		name    string
		foreign bool
		approve func(stranger) error
	}{
		{"approved", false, func(w stranger) error {
			_, err := s.ApproveSender(t.Context(), db.ApproveSenderParams{
				ChannelID: w.channel, SenderRef: w.ref, UserID: insertUser(t, s, "dev", "erik-"+uuid.NewString()),
			})
			return err
		}},
		{"approved as new", false, func(w stranger) error {
			_, err := s.ApproveSenderAsNew(t.Context(), db.ApproveSenderAsNewParams{
				ChannelID: w.channel, SenderRef: w.ref, Name: "Erik", Role: "member",
			})
			return err
		}},
		{"wrote to another channel's bot", true, func(w stranger) error {
			_, err := s.ApproveSender(t.Context(), db.ApproveSenderParams{
				ChannelID: w.channel, SenderRef: w.ref, UserID: insertUser(t, s, "dev", "erik-"+uuid.NewString()),
			})
			return err
		}},
	} {
		team := mustCreate(t, s, "platform-admitted-"+uuid.NewString()[:8]).ID
		ch := mustCreateChannel(t, s, team, "telegram", "bot")
		record(t, s, ch.ID, "42", "Erik")
		w := stranger{team: team, channel: ch.ID, ref: "42"}
		bc := botConversation{conversation: conversation{team: w.team, channel: db.Channel{ID: w.channel}}}
		bot := bc.addBot(t, s, new(insertAgent(t, s, w.team, "writer")), "writer").ID
		if c.foreign {
			bot = newBotConversation(t, s, "bot-admitted-"+uuid.NewString()[:8], nil, w.team).bot.ID
		}
		if _, err := s.NoteWaitingSender(t.Context(), db.NoteWaitingSenderParams{
			TeamID: w.team, ChannelID: w.channel, SenderRef: w.ref,
			SessionRef: "-100", SessionKind: "group", MessageRef: "-100:7", BotID: &bot,
		}); err != nil {
			t.Fatalf("%s: NoteWaitingSender: %v", c.name, err)
		}
		if err := c.approve(w); err != nil {
			t.Fatalf("%s: approve: %v", c.name, err)
		}
		got := scalar[*uuid.UUID](t, s, `SELECT bot_id FROM notices WHERE channel_id = $1 AND kind = 'admitted'`, w.channel)
		switch {
		case c.foreign && got != nil:
			t.Errorf("%s: the admitted notice names %v, want no bot (the channel's own)", c.name, got)
		case !c.foreign && (got == nil || *got != bot):
			t.Errorf("%s: the admitted notice names %v, want the bot written to, %s", c.name, got, bot)
		}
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

// Rolled back, the notice's and the waiting sender's bot and the bots'
// tombstone go; migrated again, they come back.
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
	if n := scalar[int](t, s, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'pending_senders' AND column_name = 'notice_bot_id'`); n != 0 {
		t.Error("pending_senders.notice_bot_id is left after the rollback")
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM pg_trigger WHERE tgname = 'bots_tombstone_deleted_secrets'`); n != 0 {
		t.Error("the bots tombstone is left after the rollback")
	}
	if _, err := p.UpTo(t.Context(), botsOfTheirOwn); err != nil {
		t.Fatalf("migrating again: %v", err)
	}
}
