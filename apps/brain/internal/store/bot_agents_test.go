package store

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// botConversation is a conversation on a Slack channel whose one bot speaks
// for agent (nil: the team's hub).
type botConversation struct {
	conversation
	bot db.Bot
}

func newBotConversation(t *testing.T, s *Store, name string, agent *uuid.UUID, team uuid.UUID) botConversation {
	t.Helper()
	ch, bot, err := s.CreateChannelWithBot(t.Context(),
		db.CreateChannelParams{TeamID: team, Provider: "slack", Name: name},
		&db.CreateBotParams{AgentID: agent})
	if err != nil || bot == nil {
		t.Fatalf("CreateChannelWithBot: %v (bot %v)", err, bot)
	}
	return botConversation{
		conversation: conversation{
			team:    team,
			channel: ch,
			session: mustEnsureSession(t, s, team, ch.ID, "C-"+name, "group"),
			user:    insertUser(t, s, "dev", name),
		},
		bot: *bot,
	}
}

// startRunOn is startRun for a message that came in on bot.
func (c botConversation) startRunOn(t *testing.T, s *Store, bot *uuid.UUID, input string) (db.Run, error) {
	t.Helper()
	return s.CreateChannelRun(t.Context(), db.CreateChannelRunParams{
		ID: uuid.New(), TeamID: c.team, SessionID: c.session.ID, UserID: &c.user, Input: input, BotID: bot,
	})
}

// A message sent to a bot is answered by the agent the bot speaks for: no
// hub run, and the agent's own transcript in the conversation. A message
// with no bot, or to a bot with no agent, is the hub's.
func TestABotsMessageIsAnsweredByItsAgent(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-agent").ID
	hub := insertAgent(t, s, team, "hub")
	setHub(t, s, team, &hub)
	writer := insertAgent(t, s, team, "writer")
	c := newBotConversation(t, s, "bot-agent", &writer, team)

	r, err := c.startRunOn(t, s, &c.bot.ID, "draft the reply")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	if r.Hub || r.AgentID == nil || *r.AgentID != writer || r.AgentName != "writer" ||
		r.Transcript == nil || *r.Transcript != "session:"+c.session.ID.String()+":agent:"+writer.String() {
		t.Errorf("run = hub %v agent %v %q transcript %v; want writer's own, not the hub's",
			r.Hub, r.AgentID, r.AgentName, r.Transcript)
	}
	// One writer to its transcript: the per-agent lookup finds it, and the
	// hub's finds nothing.
	if got, err := s.ActiveAgentRun(t.Context(), db.ActiveAgentRunParams{
		SessionID: c.session.ID, AgentID: &writer, TeamID: team,
	}); err != nil || got != r.ID {
		t.Errorf("ActiveAgentRun(writer) = %v, %v; want the run", got, err)
	}
	if _, err := s.ActiveAgentRun(t.Context(), db.ActiveAgentRunParams{
		SessionID: c.session.ID, TeamID: team,
	}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("ActiveAgentRun(hub) err = %v, want none at work", err)
	}
	settle(t, s, r.ID)

	r, err = c.startRunOn(t, s, nil, "and now?")
	if err != nil {
		t.Fatalf("CreateChannelRun(no bot): %v", err)
	}
	if !r.Hub || r.AgentID == nil || *r.AgentID != hub {
		t.Errorf("no bot: run = hub %v agent %v; want the hub", r.Hub, r.AgentID)
	}
	settle(t, s, r.ID)

	exec(t, s, `UPDATE bots SET agent_id = NULL WHERE id = $1`, c.bot.ID)
	r, err = c.startRunOn(t, s, &c.bot.ID, "and the hub?")
	if err != nil {
		t.Fatalf("CreateChannelRun(hub bot): %v", err)
	}
	if !r.Hub || r.AgentID == nil || *r.AgentID != hub {
		t.Errorf("a bot with no agent: run = hub %v agent %v; want the hub", r.Hub, r.AgentID)
	}
}

// A bot named for a run is one of the conversation's own channel, or there
// is no run: never one quietly answered by the hub in its place.
func TestAnotherChannelsBotStartsNoRun(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-elsewhere").ID
	hub := insertAgent(t, s, team, "hub")
	setHub(t, s, team, &hub)
	writer := insertAgent(t, s, team, "writer")
	here := newBotConversation(t, s, "bot-here", nil, team)
	elsewhere := newBotConversation(t, s, "bot-elsewhere", &writer, team)

	if _, err := here.startRunOn(t, s, &elsewhere.bot.ID, "hello"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("CreateChannelRun with another channel's bot: err = %v, want no run", err)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM runs WHERE session_id = $1`, here.session.ID); n != 0 {
		t.Errorf("%d runs started with another channel's bot, want none", n)
	}
}

// A conversation started with an agent is that agent's, before the bot's;
// started once, a later message naming another agent changes nothing. Only
// an agent of the team: one of another team's is no agent at all.
func TestAConversationsAgentAnswersBeforeItsBots(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-picked").ID
	triage := insertAgent(t, s, team, "triage")
	picked := insertAgent(t, s, team, "writer")
	c := newBotConversation(t, s, "bot-picked", &triage, team)

	session, err := s.EnsureSession(t.Context(), db.EnsureSessionParams{
		TeamID: team, ChannelID: c.channel.ID, ProviderRef: "D-picked", Kind: "direct", AgentID: &picked,
	})
	if err != nil || session.AgentID == nil || *session.AgentID != picked {
		t.Fatalf("EnsureSession = %v, %v; want the picked agent kept", session.AgentID, err)
	}
	c.session = session
	r, err := c.startRunOn(t, s, &c.bot.ID, "draft it")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	if r.Hub || r.AgentID == nil || *r.AgentID != picked {
		t.Errorf("run = hub %v agent %v; want the picked agent before the bot's", r.Hub, r.AgentID)
	}

	again, err := s.EnsureSession(t.Context(), db.EnsureSessionParams{
		TeamID: team, ChannelID: c.channel.ID, ProviderRef: "D-picked", Kind: "direct", AgentID: &triage,
	})
	if err != nil || again.ID != session.ID || again.AgentID == nil || *again.AgentID != picked {
		t.Errorf("EnsureSession again = %v agent %v, %v; want the same conversation, still the picked agent",
			again.ID, again.AgentID, err)
	}

	theirs := insertAgent(t, s, mustCreate(t, s, "platform-bot-theirs").ID, "writer")
	session, err = s.EnsureSession(t.Context(), db.EnsureSessionParams{
		TeamID: team, ChannelID: c.channel.ID, ProviderRef: "D-theirs", Kind: "direct", AgentID: &theirs,
	})
	if err != nil || session.AgentID != nil {
		t.Errorf("EnsureSession(another team's agent) = %v, %v; want no agent", session.AgentID, err)
	}
}

// A channel's bot is made with it, of its id and name; a custom channel is
// made with none. Updating changes the channel and its bot together, and a
// channel with no bot changes alone.
func TestAChannelIsMadeWithItsBot(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-made").ID
	word := "bill"
	ch, bot, err := s.CreateChannelWithBot(t.Context(),
		db.CreateChannelParams{TeamID: team, Provider: "whatsapp", Name: "support line"},
		&db.CreateBotParams{AnswersIn: new("groups"), TriggerWord: &word})
	if err != nil || bot == nil {
		t.Fatalf("CreateChannelWithBot: %v (bot %v)", err, bot)
	}
	if bot.ID != ch.ID || bot.ChannelID != ch.ID || bot.TeamID != team || bot.Name != "support line" ||
		bot.AnswersIn != "groups" || deref(bot.TriggerWord) != "bill" {
		t.Errorf("bot = %+v; want the channel's id, team and name, with its settings", bot)
	}

	custom, none, err := s.CreateChannelWithBot(t.Context(),
		db.CreateChannelParams{TeamID: team, Provider: "custom", Name: "orders"}, nil)
	if err != nil || none != nil {
		t.Fatalf("CreateChannelWithBot(custom) = %v, %v; want no bot", none, err)
	}

	quiet := false
	_, got, err := s.UpdateChannelAndBot(t.Context(),
		db.UpdateChannelParams{ID: ch.ID, TeamID: team, NotifyStrangers: pgtype.Bool{Bool: quiet, Valid: true}},
		db.UpdateBotParams{AnswersIn: new("direct"), TriggerWord: new("")})
	if err != nil || got == nil || got.AnswersIn != "direct" || got.TriggerWord != nil {
		t.Errorf("UpdateChannelAndBot = %+v, %v; want the bot answering in direct chats with no word", got, err)
	}
	if scalar[bool](t, s, `SELECT notify_strangers FROM channels WHERE id = $1`, ch.ID) {
		t.Error("the channel's own setting was not changed with its bot's")
	}

	if _, got, err := s.UpdateChannelAndBot(t.Context(),
		db.UpdateChannelParams{ID: custom.ID, TeamID: team, NotifyStrangers: pgtype.Bool{Bool: quiet, Valid: true}},
		db.UpdateBotParams{}); err != nil || got != nil {
		t.Errorf("UpdateChannelAndBot(custom) = %v, %v; want the channel alone", got, err)
	}

	// A bot is never made for a channel of another team.
	other := mustCreate(t, s, "platform-bot-made-2").ID
	if _, _, err := s.CreateChannelWithBot(t.Context(),
		db.CreateChannelParams{TeamID: other, Provider: "slack", Name: "acme"},
		&db.CreateBotParams{TeamID: team, ChannelID: ch.ID}); err != nil {
		t.Fatalf("CreateChannelWithBot ignores a bot's own ids: %v", err)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots WHERE channel_id = $1`, ch.ID); n != 1 {
		t.Errorf("%d bots on the first channel; the second channel's bot went elsewhere", n)
	}
}

// A run records the bot it answers through, and what came in as it finished
// is answered by a run through the same bot: the same agent, in its own
// transcript, never the hub's.
func TestAFollowUpRunKeepsItsBot(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-follow").ID
	hub := insertAgent(t, s, team, "hub")
	setHub(t, s, team, &hub)
	writer := insertAgent(t, s, team, "writer")
	c := newBotConversation(t, s, "bot-follow", &writer, team)

	r, err := c.startRunOn(t, s, &c.bot.ID, "draft it")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	if r.BotID == nil || *r.BotID != c.bot.ID {
		t.Fatalf("the run records bot %v; want the one it came in through", r.BotID)
	}
	running(t, s, r.ID)
	if err := s.AddSteer(t.Context(), db.AddSteerParams{RunID: r.ID, Text: "Asha: and the totals"}); err != nil {
		t.Fatalf("AddSteer: %v", err)
	}
	followUp := endChannelRun(t, s, r.ID, "succeeded", "Done.", "")
	if followUp == uuid.Nil {
		t.Fatal("no run was started for the leftover steer")
	}
	next, err := s.GetRun(t.Context(), followUp)
	if err != nil {
		t.Fatalf("GetRun(%s): %v", followUp, err)
	}
	if next.Hub || next.AgentID == nil || *next.AgentID != writer || next.BotID == nil || *next.BotID != c.bot.ID ||
		next.Transcript == nil || *next.Transcript != *r.Transcript {
		t.Errorf("follow-up = hub %v agent %v bot %v transcript %v; want writer's, through the same bot, in its transcript",
			next.Hub, next.AgentID, next.BotID, next.Transcript)
	}

	// The bot given to another agent since: what came after the run is
	// still the run's agent's, copied, not chosen again.
	editor := insertAgent(t, s, team, "editor")
	exec(t, s, `UPDATE bots SET agent_id = $2 WHERE id = $1`, c.bot.ID, editor)
	running(t, s, followUp)
	if err := s.AddSteer(t.Context(), db.AddSteerParams{RunID: followUp, Text: "Asha: one more"}); err != nil {
		t.Fatalf("AddSteer: %v", err)
	}
	again := endChannelRun(t, s, followUp, "succeeded", "Done again.", "")
	if then, err := s.GetRun(t.Context(), again); err != nil || then.AgentID == nil || *then.AgentID != writer {
		t.Errorf("after the bot moved to another agent, the follow-up = %v, %v; want still writer's", then.AgentID, err)
	}

	// Deleting the bot nulls the runs that name it; their history stays. The
	// bot goes from the agent it speaks for first, as the agent's own delete
	// would be refused while it does.
	exec(t, s, `UPDATE bots SET agent_id = NULL WHERE id = $1`, c.bot.ID)
	exec(t, s, `DELETE FROM bots WHERE id = $1`, c.bot.ID)
	if n := scalar[int](t, s, `SELECT count(*) FROM runs WHERE session_id = $1 AND bot_id IS NOT NULL`, c.session.ID); n != 0 {
		t.Errorf("%d runs still name the deleted bot; want every one nulled", n)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM runs WHERE session_id = $1`, c.session.ID); n != 3 {
		t.Errorf("%d runs left after the bot went; want all three kept", n)
	}
}

// A run names a bot of its own team only.
func TestARunsBotIsOfItsOwnTeam(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-runteam").ID
	other := mustCreate(t, s, "platform-bot-runteam-2").ID
	c := newBotConversation(t, s, "bot-runteam", nil, team)
	theirs := newBotConversation(t, s, "bot-runteam-2", nil, other)
	r, err := c.startRunOn(t, s, &c.bot.ID, "hello")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	_, err = s.pool.Exec(t.Context(), `UPDATE runs SET bot_id = $2 WHERE id = $1`, r.ID, theirs.bot.ID)
	if got := constraintName(err); got != "runs_bot_in_team" {
		t.Errorf("another team's bot on a run: refused by %q, want runs_bot_in_team", got)
	}
}

// A team's delete takes its bots, its channels and conversations naming its
// agents, and the agents, together: no key between them refuses it.
func TestATeamGoesWithItsBotsAndAgents(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-bot-teamgone").ID
	writer := insertAgent(t, s, team, "writer")
	c := newBotConversation(t, s, "bot-teamgone", &writer, team)
	custom, _, err := s.CreateChannelWithBot(t.Context(),
		db.CreateChannelParams{TeamID: team, Provider: "custom", Name: "orders"}, nil)
	if err != nil {
		t.Fatalf("CreateChannelWithBot(custom): %v", err)
	}
	exec(t, s, `UPDATE channels SET default_agent_id = $2 WHERE id = $1`, custom.ID, writer)
	exec(t, s, `UPDATE sessions SET agent_id = $2 WHERE id = $1`, c.session.ID, writer)
	if _, err := c.startRunOn(t, s, &c.bot.ID, "hello"); err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}

	exec(t, s, `DELETE FROM teams WHERE id = $1`, team)
	for _, table := range []string{"bots", "channels", "sessions", "agents", "runs"} {
		if n := scalar[int](t, s, `SELECT count(*) FROM `+table+` WHERE team_id = $1`, team); n != 0 {
			t.Errorf("%d %s left after their team went", n, table)
		}
	}
}

// An agent a bot speaks for, or a channel's default, is refused its delete
// by the keys the API names (agents.holderConstraints), and what holds it is
// listed: the bot by its channel, the channel by itself.
func TestWhatHoldsAnAgentIsNamed(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-holders-"+uuid.NewString()[:8]).ID
	writer := insertAgent(t, s, team, "writer")
	c := newBotConversation(t, s, "holders", &writer, team)
	hook := mustCreateChannel(t, s, team, "custom", "webhooks")

	if err := s.DeleteAgent(t.Context(), writer); constraintName(err) != "bots_agent_fkey" {
		t.Errorf("deleting an agent a bot speaks for: %v, want refused by bots_agent_fkey", err)
	}
	exec(t, s, `UPDATE bots SET agent_id = NULL WHERE id = $1`, c.bot.ID)
	exec(t, s, `UPDATE channels SET default_agent_id = $2 WHERE id = $1`, hook.ID, writer)
	if err := s.DeleteAgent(t.Context(), writer); constraintName(err) != "channels_default_agent_fkey" {
		t.Errorf("deleting a channel's default agent: %v, want refused by channels_default_agent_fkey", err)
	}

	exec(t, s, `UPDATE bots SET agent_id = $2 WHERE id = $1`, c.bot.ID, writer)
	got, err := s.ListAgentHolders(t.Context(), writer)
	want := []string{`bot "` + c.bot.Name + `" in "` + c.channel.Name + `"`, `channel "webhooks"`}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("ListAgentHolders = %v, %v; want %v", got, err, want)
	}
}

// CreateChannelRun's pick, in order: the builder in its conversation, the
// agent the conversation was started with, the bot's agent, the hub. The
// same table is TestWhoAnswersIsInOrder's in internal/gateway, for the Go
// rule that finds the run at work: the two must not drift.
func TestWhoAnswersIsTheSameInTheDatabase(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	for i, c := range []struct {
		name               string
		builder            bool
		conversationsAgent bool
		botsAgent          bool
		want               string // "builder", "conversation", "bot" or "hub"
	}{
		{"the builder", true, true, true, "builder"},
		{"the conversation's agent", false, true, true, "conversation"},
		{"the bot's agent", false, false, true, "bot"},
		{"the hub", false, false, false, "hub"},
	} {
		team := mustCreate(t, s, "platform-who-"+uuid.NewString()[:8]).ID
		hub := insertAgent(t, s, team, "hub")
		setHub(t, s, team, &hub)
		conversation, bots := insertAgent(t, s, team, "starter"), insertAgent(t, s, team, "writer")
		var botAgent *uuid.UUID
		if c.botsAgent {
			botAgent = &bots
		}
		bc := newBotConversation(t, s, fmt.Sprintf("who-%d", i), botAgent, team)
		if c.conversationsAgent {
			exec(t, s, `UPDATE sessions SET agent_id = $2 WHERE id = $1`, bc.session.ID, conversation)
		}
		if c.builder {
			exec(t, s, `UPDATE sessions SET builder = true WHERE id = $1`, bc.session.ID)
		}
		r, err := bc.startRunOn(t, s, &bc.bot.ID, "hello")
		if err != nil {
			t.Fatalf("%s: CreateChannelRun: %v", c.name, err)
		}
		if c.want == "builder" {
			if !r.Builder || r.Hub {
				t.Errorf("%s: run builder %v hub %v; want the builder's", c.name, r.Builder, r.Hub)
			}
			continue
		}
		want := map[string]uuid.UUID{"conversation": conversation, "bot": bots, "hub": hub}[c.want]
		if r.AgentID == nil || *r.AgentID != want || r.Hub != (c.want == "hub") || r.Builder {
			t.Errorf("%s: run agent %v hub %v builder %v; want %s (%s)", c.name, r.AgentID, r.Hub, r.Builder, want, c.want)
		}
	}
}

// The hub's run at work is the conversation's hub run, whichever agent is
// the hub now, and never a named agent's run beside it.
func TestTheHubsRunAtWorkIsAnyHubsNeverAnAgents(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "platform-hub-run-"+uuid.NewString()[:8]).ID
	hub := insertAgent(t, s, team, "hub")
	setHub(t, s, team, &hub)
	writer := insertAgent(t, s, team, "writer")
	c := newBotConversation(t, s, "hub-run", nil, team)

	r, err := c.startRunOn(t, s, nil, "hello")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	// The team chooses another hub while it works: still the hub's run.
	other := insertAgent(t, s, team, "orchestrator")
	setHub(t, s, team, &other)
	if got, err := s.ActiveHubRun(t.Context(), c.session.ID); err != nil || got != r.ID {
		t.Errorf("ActiveHubRun = %v, %v; want the hub's run %s, the hub changed or not", got, err, r.ID)
	}

	// A named agent's run at work instead: the hub's lookup passes it over.
	exec(t, s, `UPDATE runs SET hub = false, agent_id = $2 WHERE id = $1`, r.ID, writer)
	if _, err := s.ActiveHubRun(t.Context(), c.session.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("ActiveHubRun with only an agent's run at work: err = %v, want none", err)
	}
}
