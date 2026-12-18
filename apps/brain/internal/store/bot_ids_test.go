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
	// world is a channel with a second bot of its own id and a run through
	// it, a notice from it, and another channel of the same team.
	type world struct {
		c                 botConversation
		second, elsewhere uuid.UUID
		run               uuid.UUID
	}
	newWorld := func(t *testing.T) world {
		tag := uuid.NewString()[:8]
		team := mustCreate(t, s, "platform-bot-send-"+tag).ID
		writer := insertAgent(t, s, team, "writer")
		c := newBotConversation(t, s, "bot-send-"+tag, nil, team)
		second := c.addBot(t, s, &writer, "writer")
		elsewhere := newBotConversation(t, s, "bot-send-2-"+tag, nil, team)
		r, err := c.startRunOn(t, s, &second.ID, "hello")
		if err != nil {
			t.Fatalf("CreateChannelRun: %v", err)
		}
		if _, err := s.InsertReply(t.Context(), db.InsertReplyParams{RunID: r.ID, Kind: "answer", Text: "hi"}); err != nil {
			t.Fatalf("InsertReply: %v", err)
		}
		exec(t, s, `INSERT INTO notices (team_id, channel_id, bot_id, sender_ref, session_ref, session_kind, in_reply_to, kind)
			VALUES ($1, $2, $3, 'u-1', 'C-1', 'group', 'm-1', 'waiting')`, team, c.channel.ID, second.ID)
		return world{c: c, second: second.ID, elsewhere: elsewhere.bot.ID, run: r.ID}
	}
	// sent is the bot the claims chose for w's reply and notice. A claim
	// takes every due row, so the subtests run one after another.
	sent := func(t *testing.T, w world) (reply, notice *uuid.UUID) {
		t.Helper()
		for _, row := range claimReplies(t, s.Queries, 60) {
			if row.RunID == w.run {
				reply = row.BotID
			}
		}
		for _, row := range claimNotices(t, s) {
			if row.ChannelID == w.c.channel.ID {
				notice = row.BotID
			}
		}
		return reply, notice
	}

	t.Run("naming another channel's bot", func(t *testing.T) {
		w := newWorld(t)
		exec(t, s, `UPDATE runs SET bot_id = $2 WHERE id = $1`, w.run, w.elsewhere)
		exec(t, s, `UPDATE notices SET bot_id = $2 WHERE channel_id = $1`, w.c.channel.ID, w.elsewhere)
		reply, notice := sent(t, w)
		if idOf(reply) != w.c.bot.ID || idOf(notice) != w.c.bot.ID {
			t.Errorf("went out as %v and %v; want the channel's own %s", reply, notice, w.c.bot.ID)
		}
	})

	t.Run("its bot deleted", func(t *testing.T) {
		w := newWorld(t)
		exec(t, s, `DELETE FROM bots WHERE id = $1`, w.second)
		if n := scalar[int](t, s, `SELECT count(*) FROM notices WHERE channel_id = $1 AND bot_id IS NULL`, w.c.channel.ID); n != 1 {
			t.Errorf("%d notices left naming no bot after it went, want the one, kept", n)
		}
		reply, notice := sent(t, w)
		if idOf(reply) != w.c.bot.ID || idOf(notice) != w.c.bot.ID {
			t.Errorf("went out as %v and %v; want the channel's own %s", reply, notice, w.c.bot.ID)
		}
	})

	t.Run("its own bot", func(t *testing.T) {
		w := newWorld(t)
		reply, notice := sent(t, w)
		if idOf(reply) != w.second || idOf(notice) != w.second {
			t.Errorf("went out as %v and %v; want the bot named, %s", reply, notice, w.second)
		}
	})
}

// idOf is the id p points to, uuid.Nil for none.
func idOf(p *uuid.UUID) uuid.UUID {
	if p == nil {
		return uuid.Nil
	}
	return *p
}

// A sender let in is told so by the bot they wrote to, as they were told
// they were waiting: a person who wrote to one bot may not be reachable by
// another. A bot of another channel is never kept for them; one deleted
// before the approval, or a wait from before bots were kept, leaves the
// notice to the channel's own bot (no bot named).
func TestAnAdmittedNoticeGoesOutAsTheBotWrittenTo(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	approve := func(w stranger) error {
		_, err := s.ApproveSender(t.Context(), db.ApproveSenderParams{
			ChannelID: w.channel, SenderRef: w.ref, UserID: insertUser(t, s, "dev", "erik-"+uuid.NewString()),
		})
		return err
	}
	asNew := func(w stranger) error {
		_, err := s.ApproveSenderAsNew(t.Context(), db.ApproveSenderAsNewParams{
			ChannelID: w.channel, SenderRef: w.ref, Name: "Erik", Role: "member",
		})
		return err
	}
	for _, c := range []struct {
		name string
		// wroteTo is the bot they wrote to: "own-id" (a bot of the channel
		// with an id of its own) or "foreign" (another channel's).
		wroteTo string
		// meanwhile happens between the waiting notice and the approval.
		meanwhile string // "", "bot deleted" or "from before"
		approve   func(stranger) error
		named     bool // the admitted notice names the bot written to
	}{
		{"approved", "own-id", "", approve, true},
		{"approved as new", "own-id", "", asNew, true},
		{"wrote to another channel's bot", "foreign", "", approve, false},
		{"its bot deleted before the approval", "own-id", "bot deleted", approve, false},
		{"a wait from before bots were kept", "own-id", "from before", approve, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			team := mustCreate(t, s, "platform-admitted-"+uuid.NewString()[:8]).ID
			ch := mustCreateChannel(t, s, team, "telegram", "bot")
			record(t, s, ch.ID, "42", "Erik")
			w := stranger{team: team, channel: ch.ID, ref: "42"}
			bc := botConversation{conversation: conversation{team: w.team, channel: db.Channel{ID: w.channel}}}
			bot := bc.addBot(t, s, new(insertAgent(t, s, w.team, "writer")), "writer").ID
			if c.wroteTo == "foreign" {
				bot = newBotConversation(t, s, "bot-admitted-"+uuid.NewString()[:8], nil, w.team).bot.ID
			}
			if _, err := s.NoteWaitingSender(t.Context(), db.NoteWaitingSenderParams{
				TeamID: w.team, ChannelID: w.channel, SenderRef: w.ref,
				SessionRef: "-100", SessionKind: "group", MessageRef: "-100:7", BotID: &bot,
			}); err != nil {
				t.Fatalf("NoteWaitingSender: %v", err)
			}
			switch c.meanwhile {
			case "bot deleted":
				exec(t, s, `DELETE FROM bots WHERE id = $1`, bot)
				// The wait is kept, naming no bot: the key lets go of it.
				if n := scalar[int](t, s, `SELECT count(*) FROM pending_senders
					WHERE channel_id = $1 AND sender_ref = $2 AND notice_bot_id IS NULL`, w.channel, w.ref); n != 1 {
					t.Fatalf("%d waits naming no bot after the bot went, want the one, kept", n)
				}
			case "from before":
				exec(t, s, `UPDATE pending_senders SET notice_bot_id = NULL WHERE channel_id = $1`, w.channel)
			}
			if err := c.approve(w); err != nil {
				t.Fatalf("approve: %v", err)
			}
			got := scalar[*uuid.UUID](t, s, `SELECT bot_id FROM notices WHERE channel_id = $1 AND kind = 'admitted'`, w.channel)
			switch {
			case c.named && (got == nil || *got != bot):
				t.Errorf("the admitted notice names %v, want the bot written to, %s", got, bot)
			case !c.named && got != nil:
				t.Errorf("the admitted notice names %v, want no bot (the channel's own)", got)
			}
		})
	}
}

// After the migrations, every key they added NOT VALID is proven, and every
// index they built concurrently is valid: a failed concurrent build leaves an
// INVALID index that IF NOT EXISTS would otherwise keep.
func TestTheBotKeysAndIndexesAreProven(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	for _, name := range []string{"notices_bot_fkey", "notices_bot_in_team", "pending_senders_notice_bot_fkey"} {
		if !scalar[bool](t, s, `SELECT convalidated FROM pg_constraint WHERE conname = $1`, name) {
			t.Errorf("%s is not validated", name)
		}
	}
	for _, name := range []string{"notices_bot_idx", "pending_senders_notice_bot_idx"} {
		if !scalar[bool](t, s, `SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname = $1`, name) {
			t.Errorf("%s is not valid", name)
		}
	}
}

// Every bot on a live team's channel of the providers asked is listed for
// pointing at its own hook again, a bot of its own id too.
func TestEveryLiveBotIsListedToReconnect(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-live").ID
	writer, helper := insertAgent(t, s, team, "writer"), insertAgent(t, s, team, "helper")
	ch, own, err := s.CreateChannelWithBot(t.Context(),
		db.CreateChannelParams{TeamID: team, Provider: "telegram", Name: "acme-tg"}, &db.CreateBotParams{AgentID: &helper})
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

// A run's trigger word is its own bot's, which may have an id of its own,
// not the word of the channel's first bot; a run naming no bot reads the
// channel's first.
func TestARunsTriggerWordIsItsOwnBots(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	tag := uuid.NewString()[:8]
	team := mustCreate(t, s, "platform-bot-word-"+tag).ID
	writer := insertAgent(t, s, team, "writer")
	c := newBotConversation(t, s, "bot-word-"+tag, nil, team)
	second := c.addBot(t, s, &writer, "writer")
	exec(t, s, `UPDATE bots SET trigger_word = 'first' WHERE id = $1`, c.bot.ID)
	exec(t, s, `UPDATE bots SET trigger_word = 'second' WHERE id = $1`, second.ID)

	r, err := c.startRunOn(t, s, &second.ID, "hello")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	if got, err := s.RunTriggerWord(t.Context(), r.ID); err != nil || got != "second" {
		t.Errorf("RunTriggerWord = %q, %v; want its own bot's, second", got, err)
	}
	exec(t, s, `UPDATE runs SET bot_id = NULL WHERE id = $1`, r.ID)
	if got, err := s.RunTriggerWord(t.Context(), r.ID); err != nil || got != "first" {
		t.Errorf("RunTriggerWord naming no bot = %q, %v; want the channel's first, first", got, err)
	}
}
