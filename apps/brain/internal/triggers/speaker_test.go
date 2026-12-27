package triggers

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// voices is a Slack channel whose own bot is scout's, with a second bot for
// ledger, and an agent, mute, with no bot anywhere.
type voices struct {
	*chats
	scout, ledger, mute uuid.UUID
	ledgerBot           uuid.UUID
}

func newVoices(t *testing.T) *voices {
	t.Helper()
	v := &voices{chats: newChats(t)}
	v.clock = time.Now()
	v.plat.in = map[uuid.UUID][]string{}
	v.scout, v.ledger, v.mute = v.agent(t, "scout"), v.agent(t, "ledger"), v.agent(t, "mute")
	v.bot(t, v.slack, v.slack, v.scout)
	v.ledgerBot = uuid.New()
	v.bot(t, v.ledgerBot, v.slack, v.ledger)
	return v
}

func (v *voices) agent(t *testing.T, name string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	v.scan(t, &id, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, $2, 'test/model', 1024, 'react', 5) RETURNING id`, v.team, name)
	return id
}

func (v *voices) bot(t *testing.T, id, channel, agent uuid.UUID) {
	t.Helper()
	v.exec(t, `INSERT INTO bots (id, team_id, channel_id, name, agent_id) VALUES ($1, $2, $3, 'bot', $4)`, id, v.team, channel, agent)
}

func (v *voices) heardIn(t *testing.T, session, bot uuid.UUID) {
	t.Helper()
	v.exec(t, `INSERT INTO session_bots (session_id, bot_id) VALUES ($1, $2)`, session, bot)
}

// by is an hourly schedule of agent's, answering in target.
func by(name string, agent uuid.UUID, target Target) ScheduleInput {
	in := hourly(name)
	in.AgentID, in.Target = &agent, target
	return in
}

// spokeAs fires a schedule and is the bot its run speaks through.
func (v *voices) spokeAs(t *testing.T, id uuid.UUID) *uuid.UUID {
	t.Helper()
	v.due(t, id, v.clock.Add(-time.Second))
	v.fire(t)
	var bot *uuid.UUID
	v.scan(t, &bot, `SELECT bot_id FROM runs WHERE id = $1`, v.onlyRun(t, id))
	return bot
}

func is(got *uuid.UUID, want uuid.UUID) bool { return got != nil && *got == want }

// Two agents on one channel: each one's schedule is checked and posted as its
// own bot, not as whichever bot the channel had first.
func TestAScheduleSpeaksThroughItsAgentsBot(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	for _, c := range []struct {
		name       string
		agent, bot uuid.UUID
	}{{"scout's", v.scout, v.slack}, {"ledger's", v.ledger, v.ledgerBot}} {
		v.plat.bots = nil
		s, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by(c.name, c.agent, Target{Kind: TargetChannel, ChannelID: v.slack, Ref: "C0FIN"}))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !slices.Equal(v.plat.bots, []uuid.UUID{c.bot}) {
			t.Errorf("%s place was checked as %v, want its own bot %s", c.name, v.plat.bots, c.bot)
		}
		if got := v.spokeAs(t, s.ID); !is(got, c.bot) {
			t.Errorf("%s run speaks through %v, want %s", c.name, got, c.bot)
		}
	}
}

// An agent with no bot on a channel cannot be given a place there, whatever
// the place, and nothing is saved.
func TestAnAgentWithNoBotThereIsRefusedThePlace(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	v.letIn(t, v.slack, "U0MAKER12", v.maker)
	thread := v.session(t, v.slack, "C0FIN:1700000000.000100", "thread", &v.maker, v.clock.Add(-time.Hour))
	for name, target := range map[string]Target{
		"channel": {Kind: TargetChannel, ChannelID: v.slack, Ref: "C0FIN"},
		"chat":    {Kind: TargetChat, SessionID: thread},
		"direct":  {Kind: TargetDirect, ChannelID: v.slack},
	} {
		_, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by(name, v.mute, target))
		kindIs(t, err, Invalid, "mute has no bot on Acme Slack")
	}
	if n := v.count(t, `SELECT count(*) FROM schedules`); n != 0 || len(v.plat.bots) != 0 {
		t.Errorf("%d schedules saved and the platform asked %d times, want neither", n, len(v.plat.bots))
	}
	if _, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by("own", v.mute, Target{})); err != nil {
		t.Errorf("its own conversation = %v, want any agent able to answer there", err)
	}
}

// In a chat the agent's bot must be there: on record, or by the platform's
// word where it can say. A direct conversation is one bot's, so nobody asks.
func TestAnAgentAnswersOnlyInAChatItsBotIsIn(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	const ref = "C0FIN:1700000000.000100"
	thread := v.session(t, v.slack, ref, "thread", &v.maker, v.clock.Add(-time.Hour))
	v.heardIn(t, thread, v.slack)
	in := Target{Kind: TargetChat, SessionID: thread}

	_, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by("absent", v.ledger, in))
	kindIs(t, err, Invalid, "ledger's bot is not in that chat")
	v.plat.inErr = errors.New("dial tcp: i/o timeout")
	_, err = v.service.CreateSchedule(t.Context(), w, Origin{}, by("unknown", v.ledger, in))
	kindIs(t, err, Unavailable, "try again in a moment")
	v.plat.inErr = &gateway.Refusal{Msg: "slack said missing_scope (the app needs groups:read)"}
	_, err = v.service.CreateSchedule(t.Context(), w, Origin{}, by("refused", v.ledger, in))
	kindIs(t, err, Invalid, "could not be checked: slack said missing_scope (the app needs groups:read)")
	v.plat.inErr = gateway.ErrCannot
	_, err = v.service.CreateSchedule(t.Context(), w, Origin{}, by("unsaid", v.ledger, in))
	kindIs(t, err, Invalid, "not known to be in that chat; invite it and mention it there once")
	v.plat.inErr = nil

	v.plat.in[v.ledgerBot] = []string{ref}
	s, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by("asked", v.ledger, in))
	if err != nil {
		t.Fatalf("a chat the platform says it is in: %v", err)
	}
	if got := v.spokeAs(t, s.ID); !is(got, v.ledgerBot) {
		t.Errorf("speaks through %v, want ledger's bot", got)
	}

	direct := v.session(t, v.slack, "D0SCOUT", "direct", &v.maker, v.clock.Add(-time.Hour))
	v.heardIn(t, direct, v.slack)
	v.plat.bots, v.plat.in[v.ledgerBot] = nil, []string{"D0SCOUT"}
	_, err = v.service.CreateSchedule(t.Context(), w, Origin{}, by("theirs", v.ledger, Target{Kind: TargetChat, SessionID: direct}))
	kindIs(t, err, Invalid, "another agent's bot")
	if len(v.plat.bots) != 0 {
		t.Error("the platform was asked about a direct conversation, which is with one bot")
	}
	if _, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by("own dm", v.scout, Target{Kind: TargetChat, SessionID: direct})); err != nil {
		t.Errorf("scout in its own direct messages = %v", err)
	}
	v.heardIn(t, thread, v.ledgerBot)
	if _, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by("heard", v.ledger, in)); err != nil || len(v.plat.bots) != 0 {
		t.Errorf("a chat it is on record in = %v after %d asks, want no need to ask", err, len(v.plat.bots))
	}
}

// Direct messages are opened by the agent's own bot, and answered as it.
func TestDirectMessagesAreOpenedByTheAgentsBot(t *testing.T) {
	v := newVoices(t)
	v.letIn(t, v.slack, "U0MAKER12", v.maker)
	s := v.make(t, by("dm", v.ledger, Target{Kind: TargetDirect, ChannelID: v.slack}))
	if !slices.Equal(v.plat.bots, []uuid.UUID{v.ledgerBot}) {
		t.Errorf("opened as %v, want ledger's bot", v.plat.bots)
	}
	if got := v.spokeAs(t, s.ID); !is(got, v.ledgerBot) {
		t.Errorf("speaks through %v, want ledger's bot", got)
	}
}

// Another agent takes one over only where its bot can answer, and the runs
// then speak as it. A change that keeps the agent asks nothing.
func TestAnotherAgentTakesAScheduleOverOnlyWhereItCanAnswer(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	v.letIn(t, v.slack, "U0MAKER12", v.maker)
	s, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by("fin", v.scout, Target{Kind: TargetChannel, ChannelID: v.slack, Ref: "C0FIN"}))
	if err != nil {
		t.Fatal(err)
	}
	agentIs := func(want uuid.UUID) {
		t.Helper()
		var got *uuid.UUID
		if v.scan(t, &got, `SELECT agent_id FROM schedules WHERE id = $1`, s.ID); !is(got, want) {
			t.Errorf("its agent is %v, want %s", got, want)
		}
	}
	change := func(p SchedulePatch) error {
		_, err := v.service.UpdateSchedule(t.Context(), w, Ref{ID: s.ID}, p)
		return err
	}
	kindIs(t, change(SchedulePatch{AgentID: &v.mute}), Invalid, "mute has no bot on Acme Slack")
	kindIs(t, change(SchedulePatch{AgentID: &v.ledger}), Invalid, "ledger's bot is not in that chat")
	other := uuid.New()
	kindIs(t, change(SchedulePatch{AgentID: &other}), Invalid, "no such agent")
	agentIs(v.scout)

	v.plat.bots = nil
	if err := change(SchedulePatch{AgentID: &v.scout, Name: ptr("finance")}); err != nil || len(v.plat.bots) != 0 {
		t.Errorf("keeping its agent = %v after %d asks, want none", err, len(v.plat.bots))
	}
	v.plat.in[v.ledgerBot] = []string{"C0FIN"}
	if err := change(SchedulePatch{AgentID: &v.ledger}); err != nil {
		t.Fatal(err)
	}
	agentIs(v.ledger)
	// Its place is not checked again: one its bot has since left can still be
	// renamed with its agent sent along.
	v.plat.in[v.ledgerBot] = nil
	v.exec(t, `DELETE FROM session_bots`)
	if err := change(SchedulePatch{AgentID: &v.ledger, Name: ptr("finance, daily")}); err != nil {
		t.Errorf("keeping an agent whose bot has left = %v", err)
	}
	v.heardIn(t, s.SessionID, v.ledgerBot)
	if got := v.spokeAs(t, s.ID); !is(got, v.ledgerBot) {
		t.Errorf("speaks through %v, want ledger's bot", got)
	}

	dm := v.make(t, by("dm", v.scout, Target{Kind: TargetDirect, ChannelID: v.slack}))
	_, err = v.service.UpdateSchedule(t.Context(), w, Ref{ID: dm.ID}, SchedulePatch{AgentID: &v.ledger})
	kindIs(t, err, Invalid, "another agent's bot")
}

// An agent asking in a chat to change who runs one is told at once that the
// other cannot answer there, rather than after the person's yes.
func TestAnAskedChangeOfAgentIsCheckedWhenAsked(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	s, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by("fin", v.scout, Target{Kind: TargetChannel, ChannelID: v.slack, Ref: "C0FIN"}))
	if err != nil {
		t.Fatal(err)
	}
	o := Origin{Run: uuid.New(), Session: s.SessionID}
	_, err = v.service.ProposeScheduleChange(t.Context(), w, o, Ref{ID: s.ID}, SchedulePatch{AgentID: &v.mute})
	kindIs(t, err, Invalid, "mute has no bot")
	if n := v.count(t, `SELECT count(*) FROM schedules WHERE pending IS NOT NULL`); n != 0 {
		t.Error("the change it cannot make waits for a yes")
	}
}

// hubIs has the team's hub be an agent.
func (v *voices) hubIs(t *testing.T, agent uuid.UUID) {
	t.Helper()
	v.exec(t, `INSERT INTO team_settings (team_id, hub_agent_id) VALUES ($1, $2)
		ON CONFLICT (team_id) DO UPDATE SET hub_agent_id = excluded.hub_agent_id`, v.team, agent)
}

// kept is how many bots are kept with a schedule's or a watcher's own
// conversation, which is not the chat it may answer in.
func (v *voices) kept(t *testing.T, id uuid.UUID) int {
	t.Helper()
	return v.count(t, `SELECT count(*) FROM session_bots sb JOIN sessions s ON s.id = sb.session_id
		WHERE $1 IN (s.schedule_id, s.watcher_id)`, id)
}

// Once a schedule has posted in direct messages nobody wrote in yet, they are
// a chat with no bot on record: still its bot's, not the channel's first's,
// and not the hub's either.
func TestDirectMessagesStayTheirBotsOnceAScheduleHasPosted(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	v.letIn(t, v.slack, "U0MAKER12", v.maker)
	s := v.make(t, by("dm", v.ledger, Target{Kind: TargetDirect, ChannelID: v.slack}))
	if got := v.spokeAs(t, s.ID); !is(got, v.ledgerBot) {
		t.Fatalf("speaks through %v, want ledger's bot", got)
	}
	if n := v.count(t, `SELECT count(*) FROM sessions ss WHERE ss.provider_ref = 'D00MAKER12' AND ss.schedule_id IS NULL
		AND NOT EXISTS (SELECT 1 FROM session_bots sb WHERE sb.session_id = ss.id)`); n != 1 {
		t.Fatalf("%d chats opened with no bot on record, want the one it posted in", n)
	}
	for name, p := range map[string]SchedulePatch{"scout": {AgentID: &v.scout}, "the hub": {Hub: true}} {
		_, err := v.service.UpdateSchedule(t.Context(), w, Ref{ID: s.ID}, p)
		kindIs(t, err, Invalid, "another agent's bot, so "+name)
		_, err = v.service.ProposeScheduleChange(t.Context(), w, Origin{Run: uuid.New(), Session: s.SessionID}, Ref{ID: s.ID}, p)
		kindIs(t, err, Invalid, "another agent's bot, so "+name)
	}
	if n := v.count(t, `SELECT count(*) FROM schedules WHERE agent_id = $1 AND NOT hub AND pending IS NULL`, v.ledger); n != 1 {
		t.Error("a refused change changed it")
	}
}

// The hub answers through its agent's bot or the channel's own, so it takes
// over direct messages with either, and speaks there as that one.
func TestTheHubTakesOverOnlyDirectMessagesItCanAnswerIn(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	v.letIn(t, v.slack, "U0MAKER12", v.maker)
	direct := Target{Kind: TargetDirect, ChannelID: v.slack}
	toHub := func(id uuid.UUID) error {
		_, err := v.service.UpdateSchedule(t.Context(), w, Ref{ID: id}, SchedulePatch{Hub: true})
		return err
	}
	channelsOwn := v.make(t, by("scout's", v.scout, direct))
	if err := toHub(channelsOwn.ID); err != nil {
		t.Errorf("direct messages with the channel's own bot = %v, want the hub's to answer in", err)
	}
	hubs := v.make(t, by("ledger's", v.ledger, direct))
	v.hubIs(t, v.ledger)
	if err := toHub(hubs.ID); err != nil {
		t.Fatalf("direct messages with its agent's bot = %v, want the hub's to answer in", err)
	}
	if got := v.spokeAs(t, hubs.ID); !is(got, v.ledgerBot) {
		t.Errorf("speaks through %v, want the hub agent's bot", got)
	}
	// Elsewhere the hub is not checked, and one it has already asks nothing.
	in, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by("channel", v.ledger, Target{Kind: TargetChannel, ChannelID: v.slack, Ref: "C0FIN"}))
	if err != nil {
		t.Fatal(err)
	}
	v.hubIs(t, v.mute)
	if err := toHub(in.ID); err != nil {
		t.Errorf("a channel = %v, want the hub not checked there", err)
	}
	if err := toHub(hubs.ID); err != nil {
		t.Errorf("one the hub runs already = %v, want no check", err)
	}

	made, err := v.service.CreateWatcher(t.Context(), w, Origin{}, WatcherInput{
		Name: "prices", Objective: "Say what changed.", Source: SourceWebPage, URL: "https://example.com/prices",
		Every: time.Hour, AgentID: &v.ledger, Target: direct,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.service.UpdateWatcher(t.Context(), w, Ref{ID: made.ID}, WatcherPatch{Hub: true})
	kindIs(t, err, Invalid, "so the hub cannot answer in them")
	_, err = v.service.ProposeWatcherChange(t.Context(), w, Origin{Run: uuid.New(), Session: made.SessionID}, Ref{ID: made.ID}, WatcherPatch{Hub: true})
	kindIs(t, err, Invalid, "so the hub cannot answer in them")
}

// Direct messages from before bots were kept are with the channel's own, the
// only one it had: its agent and the hub answer there, and no other.
func TestAChatWithNoBotOnRecordIsTheChannelsOwnBots(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	old := Target{Kind: TargetChat, SessionID: v.session(t, v.slack, "D0OLD", "direct", &v.maker, v.clock.Add(-time.Hour))}
	_, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by("ledger's", v.ledger, old))
	kindIs(t, err, Invalid, "another agent's bot")
	s := v.make(t, by("scout's", v.scout, old))
	v.exec(t, `DELETE FROM session_bots`)
	if _, err := v.service.UpdateSchedule(t.Context(), w, Ref{ID: s.ID}, SchedulePatch{Hub: true}); err != nil {
		t.Errorf("given to the hub = %v, want it to answer as the channel's own bot", err)
	}
}

// A chat's bot is found with the chat, and kept with the schedule's own
// conversation: the chat may be opened anew by the time it posts.
func TestTheBotOfAPickedChatIsKeptWithTheSchedule(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	v.bot(t, v.telegram, v.telegram, v.scout)
	second := uuid.New()
	v.bot(t, second, v.telegram, v.ledger)
	group := v.session(t, v.telegram, "-100123", "group", &v.maker, v.clock.Add(-time.Hour))
	v.heardIn(t, group, second)
	for name, target := range map[string]Target{
		"chat":  {Kind: TargetChat, SessionID: group},
		"group": {Kind: TargetChannel, SessionID: group},
	} {
		s, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by(name, v.ledger, target))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if n := v.kept(t, s.ID); n != 1 {
			t.Errorf("%d bots kept with one made in a %s, want ledger's", n, name)
		}
	}
}

// The hub is held to direct messages when one is made as when one changes
// hands, and a bot it finds there is kept for its runs.
func TestTheHubIsGivenOnlyDirectMessagesItCanAnswerIn(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	direct := v.session(t, v.slack, "D0LEDGER", "direct", &v.maker, v.clock.Add(-time.Hour))
	v.heardIn(t, direct, v.ledgerBot)
	in := hourly("hub's")
	in.Target = Target{Kind: TargetChat, SessionID: direct}
	watch := WatcherInput{
		Name: "prices", Objective: "Say what changed.", Source: SourceWebPage, URL: "https://example.com/prices", Every: time.Hour, Target: in.Target,
	}
	_, err := v.service.CreateSchedule(t.Context(), w, Origin{}, in)
	kindIs(t, err, Invalid, "so the hub cannot answer in them")
	_, err = v.service.CreateWatcher(t.Context(), w, Origin{}, watch)
	kindIs(t, err, Invalid, "so the hub cannot answer in them")
	if n := v.count(t, `SELECT (SELECT count(*) FROM schedules) + (SELECT count(*) FROM watchers)`); n != 0 {
		t.Errorf("%d saved, want none", n)
	}
	v.hubIs(t, v.ledger)
	s, err := v.service.CreateSchedule(t.Context(), w, Origin{}, in)
	if err != nil {
		t.Fatalf("direct messages with the hub agent's bot = %v", err)
	}
	if got := v.spokeAs(t, s.ID); !is(got, v.ledgerBot) || v.kept(t, s.ID) != 1 {
		t.Errorf("speaks through %v with %d bots kept, want the hub agent's", got, v.kept(t, s.ID))
	}
}

// A custom channel has no bots: the hub may have its direct messages, and
// there is no bot to keep.
func TestTheHubTakesOverOnAChannelWithNoBots(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	var custom uuid.UUID
	v.scan(t, &custom, `INSERT INTO channels (team_id, provider, name, default_agent_id) VALUES ($1, 'custom', 'Desk', $2) RETURNING id`, v.team, v.scout)
	target := Target{Kind: TargetChat, SessionID: v.session(t, custom, "desk-1", "direct", &v.maker, v.clock.Add(-time.Hour))}
	s := v.make(t, by("desk", v.scout, target))
	if _, err := v.service.UpdateSchedule(t.Context(), w, Ref{ID: s.ID}, SchedulePatch{Hub: true}); err != nil {
		t.Errorf("a schedule given to the hub = %v", err)
	}
	made, err := v.service.CreateWatcher(t.Context(), w, Origin{}, WatcherInput{
		Name: "prices", Objective: "Say what changed.", Source: SourceWebPage, URL: "https://example.com/prices",
		Every: time.Hour, AgentID: &v.scout, Target: target,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.service.UpdateWatcher(t.Context(), w, Ref{ID: made.ID}, WatcherPatch{Hub: true}); err != nil {
		t.Errorf("a watcher given to the hub = %v", err)
	}
	if n := v.kept(t, s.ID) + v.kept(t, made.ID); n != 0 {
		t.Errorf("%d bots kept on a channel with none", n)
	}
}

// A bot is kept with the change that gives it the place, and not by one
// refused for something else.
func TestABotIsKeptOnlyWithTheChangeMade(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	target := Target{Kind: TargetChannel, ChannelID: v.slack, Ref: "C0FIN"}
	v.plat.in[v.ledgerBot] = []string{"C0FIN"}
	s, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by("fin", v.scout, target))
	if err != nil {
		t.Fatal(err)
	}
	watch, err := v.service.CreateWatcher(t.Context(), w, Origin{}, WatcherInput{
		Name: "prices", Objective: "Say what changed.", Source: SourceWebPage, URL: "https://example.com/prices",
		Every: time.Hour, AgentID: &v.scout, Target: target,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		noun   string
		id     uuid.UUID
		update func(name *string) error
		ask    func() error
	}{
		{"schedule", s.ID, func(name *string) error {
			_, err := v.service.UpdateSchedule(t.Context(), w, Ref{ID: s.ID}, SchedulePatch{AgentID: &v.ledger, Name: name})
			return err
		}, func() error {
			_, err := v.service.ProposeScheduleChange(t.Context(), w, Origin{Run: uuid.New(), Session: s.SessionID}, Ref{ID: s.ID}, SchedulePatch{AgentID: &v.ledger})
			return err
		}},
		{"watcher", watch.ID, func(name *string) error {
			_, err := v.service.UpdateWatcher(t.Context(), w, Ref{ID: watch.ID}, WatcherPatch{AgentID: &v.ledger, Name: name})
			return err
		}, func() error {
			_, err := v.service.ProposeWatcherChange(t.Context(), w, Origin{Run: uuid.New(), Session: watch.SessionID}, Ref{ID: watch.ID}, WatcherPatch{AgentID: &v.ledger})
			return err
		}},
	} {
		if err := c.update(ptr("")); KindOf(err) != Invalid {
			t.Fatalf("a %s with no name = %v, want it refused", c.noun, err)
		}
		if n := v.kept(t, c.id); n != 1 {
			t.Errorf("%d bots kept with a %s whose change was refused, want its own alone", n, c.noun)
		}
		// One an agent asks for is applied at the person's yes, so its bot is
		// kept when it was checked.
		if err := c.ask(); err != nil || v.kept(t, c.id) != 2 {
			t.Errorf("asking a %s to be ledger's = %v with %d bots kept, want both", c.noun, err, v.kept(t, c.id))
		}
		v.exec(t, `DELETE FROM session_bots WHERE bot_id = $1`, v.ledgerBot)
		if err := c.update(nil); err != nil || v.kept(t, c.id) != 2 {
			t.Errorf("a %s made ledger's = %v with %d bots kept, want both", c.noun, err, v.kept(t, c.id))
		}
	}
}

// A schedule from before places were checked keeps speaking as it did where
// its agent's bot is not known to be; so does one whose bot was removed.
func TestAScheduleWhoseBotIsNotKnownThereSpeaksAsTheChannel(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	target := Target{Kind: TargetChannel, ChannelID: v.slack, Ref: "C0FIN"}
	old, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by("old", v.ledger, target))
	if err != nil {
		t.Fatal(err)
	}
	v.exec(t, `DELETE FROM session_bots`)
	if got := v.spokeAs(t, old.ID); got != nil {
		t.Errorf("one never checked speaks through %v, want the channel's own bot, by none", got)
	}
	gone, err := v.service.CreateSchedule(t.Context(), w, Origin{}, by("gone", v.ledger, target))
	if err != nil {
		t.Fatal(err)
	}
	v.exec(t, `DELETE FROM bots WHERE id = $1`, v.ledgerBot)
	if got := v.spokeAs(t, gone.ID); got != nil {
		t.Errorf("one whose bot was removed speaks through %v, want none", got)
	}
}

// One no agent is named on is the hub's, and no bot is checked for it: it
// speaks through its hub agent's bot where that is known to be, as others do.
func TestTheHubsScheduleIsMadeAnywhereAsBefore(t *testing.T) {
	v := newVoices(t)
	v.hubIs(t, v.scout)
	in := hourly("hub's")
	in.Target = Target{Kind: TargetChannel, ChannelID: v.slack, Ref: "C0FIN"}
	s, err := v.service.CreateSchedule(t.Context(), v.writer(t), Origin{}, in)
	if err != nil {
		t.Fatal(err)
	}
	if got := v.spokeAs(t, s.ID); !is(got, v.slack) {
		t.Errorf("speaks through %v, want the hub agent's bot, the channel's own", got)
	}
}

// A channel with no bots names the agent to its receiver: any agent answers.
func TestAnyAgentAnswersOnAChannelWithNoBots(t *testing.T) {
	v := newVoices(t)
	var custom uuid.UUID
	v.scan(t, &custom, `INSERT INTO channels (team_id, provider, name, default_agent_id) VALUES ($1, 'custom', 'Desk', $2) RETURNING id`, v.team, v.scout)
	chat := v.session(t, custom, "desk-1", "direct", &v.maker, v.clock.Add(-time.Hour))
	target := Target{Kind: TargetChat, SessionID: chat}
	s := v.make(t, by("desk", v.mute, target))
	if got := v.spokeAs(t, s.ID); got != nil {
		t.Errorf("speaks through %v, want none", got)
	}
	page, err := v.service.Targets(t.Context(), v.who(), TargetQuery{Agent: &v.mute, Kind: TargetChat, Limit: 50})
	if err != nil || len(page.Items) != 1 || !page.Items[0].Available {
		t.Errorf("places = %+v, %v; want it pickable", page.Items, err)
	}
}

// A watcher is held to the same: when it is made, and when its agent changes.
func TestAWatcherSpeaksThroughItsAgentsBot(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	in := WatcherInput{
		Name: "prices", Objective: "Say what changed.", Source: SourceWebPage, URL: "https://example.com/prices", Every: time.Hour,
		AgentID: &v.mute, Target: Target{Kind: TargetChannel, ChannelID: v.slack, Ref: "C0FIN"},
	}
	_, err := v.service.CreateWatcher(t.Context(), w, Origin{}, in)
	kindIs(t, err, Invalid, "mute has no bot on Acme Slack")
	in.AgentID = &v.ledger
	made, err := v.service.CreateWatcher(t.Context(), w, Origin{}, in)
	if err != nil {
		t.Fatal(err)
	}
	if n := v.count(t, `SELECT count(*) FROM session_bots sb JOIN sessions s ON s.id = sb.session_id
		WHERE s.watcher_id = $1 AND sb.bot_id = $2`, made.ID, v.ledgerBot); n != 1 {
		t.Error("the bot checked for it is not kept with it")
	}
	_, err = v.service.UpdateWatcher(t.Context(), w, Ref{ID: made.ID}, WatcherPatch{AgentID: &v.mute})
	kindIs(t, err, Invalid, "mute has no bot on Acme Slack")
	_, err = v.service.ProposeWatcherChange(t.Context(), w, Origin{Run: uuid.New(), Session: made.SessionID}, Ref{ID: made.ID}, WatcherPatch{AgentID: &v.mute})
	kindIs(t, err, Invalid, "mute has no bot on Acme Slack")
}

// The places listed for an agent say which it cannot answer in, and why; what
// the person may not do is said first.
func TestPlacesAreListedForTheAgentThatIsToAnswer(t *testing.T) {
	v := newVoices(t)
	w := v.writer(t)
	v.letIn(t, v.slack, "U0MAKER12", v.maker)
	v.bot(t, v.telegram, v.telegram, v.scout)
	thread := v.session(t, v.slack, "C0FIN:1700000000.000100", "thread", &v.maker, v.clock.Add(-time.Hour))
	v.heardIn(t, thread, v.slack)
	v.session(t, v.telegram, "-100123", "group", nil, v.clock)
	v.heardIn(t, v.session(t, v.slack, "D0SCOUT", "direct", &v.maker, v.clock.Add(-time.Hour)), v.slack)
	v.plat.channels[v.slack] = []gateway.PlatformChannel{{Ref: "C0FIN", Name: "finance", Member: true}, {Ref: "C0OPS", Name: "ops"}}

	reasons := func(who Who, agent uuid.UUID) map[string]string {
		t.Helper()
		page, err := v.service.Targets(t.Context(), who, TargetQuery{Agent: &agent, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, it := range page.Items {
			if it.Available != (it.Reason == "") {
				t.Errorf("%s is available %v with the reason %q", it.Label, it.Available, it.Reason)
			}
			if it.Kind == TargetChat && it.Label == "Your direct messages" {
				got["that chat"] = it.Reason
				continue
			}
			got[it.Label] = it.Reason
			if it.Kind == TargetDirect && it.Available {
				got["detail"] = it.Detail
			}
		}
		return got
	}
	same := func(who string, got, want map[string]string) {
		t.Helper()
		for k, r := range want {
			if g, ok := got[k]; !ok || g != r {
				t.Errorf("for %s, %s says %q (listed %v), want %q", who, k, g, ok, r)
			}
		}
	}
	v.plat.bots = nil
	same("scout", reasons(w, v.scout), map[string]string{
		"A thread": "", "#finance": "", "#ops": ReasonNotInChannel, "A group": "", "that chat": "", "Your direct messages": "", "detail": "Sent by scout to you alone",
	})
	same("ledger", reasons(w, v.ledger), map[string]string{
		"A thread": ReasonAgentNotInChat, "#finance": "", "A group": ReasonAgentNoBot, "that chat": ReasonAgentNotInDirect, "Your direct messages": "", "detail": "Sent by ledger to you alone",
	})
	if !slices.Equal(v.plat.bots, []uuid.UUID{v.slack, v.ledgerBot}) {
		t.Errorf("the channels were listed as %v, want each agent's own bot", v.plat.bots)
	}
	same("mute", reasons(w, v.mute), map[string]string{
		"A thread": ReasonAgentNoBot, "#finance": ReasonAgentNoBot, "#ops": ReasonAgentNoBot, "A group": ReasonAgentNoBot, "Your direct messages": ReasonAgentNoBot,
	})
	same("mute, asked by a member", reasons(v.who(), v.mute), map[string]string{"#finance": ReasonNeedsChannelWrite, "A group": ReasonNeedsChannelWrite})

	var team, theirs uuid.UUID
	v.scan(t, &team, `INSERT INTO teams (name) VALUES ('another') RETURNING id`)
	v.scan(t, &theirs, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'theirs', 'test/model', 1024, 'react', 5) RETURNING id`, team)
	for _, other := range []uuid.UUID{uuid.New(), theirs} {
		_, err := v.service.Targets(t.Context(), w, TargetQuery{Agent: &other, Limit: 50})
		kindIs(t, err, Invalid, "no such agent")
	}
}
