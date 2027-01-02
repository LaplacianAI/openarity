package triggers

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// took is what TakeYes says in o's run.
func (w *world) took(t *testing.T, o Origin) string {
	t.Helper()
	got, err := w.service.TakeYes(t.Context(), w.runOf(o))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (w *world) statusOf(t *testing.T, table, name string) string {
	t.Helper()
	var status string
	w.scan(t, &status, `SELECT status FROM `+table+` WHERE team_id = $1 AND name = $2`, w.team, name)
	return status
}

// An agent read "yes 4821", listed what waits and said that the yes had not registered, twice. A yes
// that says nothing else is taken before it is asked, and by the rules its own confirm has.
func TestAYesIsTakenBeforeItsAgentIsAsked(t *testing.T) {
	t.Run("a schedule, once", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.propose(t, c, "summary")
		o := w.yes(t, c)
		says(t, w.took(t, o), `Confirmed "summary"`, "nothing left to confirm")
		if got := w.statusOf(t, "schedules", "summary"); got != Active {
			t.Errorf("it is %s, want active", got)
		}
		if got := w.took(t, o); got != "" {
			t.Errorf("taken again it says %q", got)
		}
	})
	t.Run("a watcher", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.call(t, w.say(t, c, "watch prices"), WatchToolName, map[string]any{
			"action": "create", "name": "prices", "objective": "Tell me what moved.", "source": "web_page",
			"url": "https://example.com/prices", "every": "2h",
		})
		says(t, w.took(t, w.yes(t, c)), `Confirmed "prices"`)
		if got := w.statusOf(t, "watchers", "prices"); got != Active {
			t.Errorf("it is %s, want active", got)
		}
	})
	t.Run("what waits on one that runs", func(t *testing.T) {
		w := newWorld(t)
		w.make(t, hourly("summary"))
		c := w.chat(t)
		w.call(t, c.origin, ScheduleToolName, map[string]any{"action": askDelete, "ref": "summary"})
		says(t, w.took(t, w.yes(t, c)), `Deleted "summary"`)
	})
}

// What is not its person's plain yes, in the chat where they were asked, changes nothing.
func TestOnlyAPlainYesIsTaken(t *testing.T) {
	for name, text := range map[string]string{
		"no": "no CODE", "in a sentence": "do not do CODE yet", "another code": "yes 0000", "no code": "yes",
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			c := w.chat(t)
			w.propose(t, c, "summary")
			w.exec(t, `UPDATE schedules SET yes_code = '4821' WHERE team_id = $1`, w.team)
			if got := w.took(t, w.say(t, c, strings.ReplaceAll(text, "CODE", "4821"))); got != "" {
				t.Errorf("%q came to %q", text, got)
			}
			if got := w.statusOf(t, "schedules", "summary"); got != Proposed {
				t.Errorf("after %q it is %s", text, got)
			}
		})
	}
	t.Run("in another conversation", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.propose(t, c, "summary")
		code := w.codes(t)
		elsewhere := c
		w.scan(t, &elsewhere.session, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, user_id) VALUES ($1, $2, 'elsewhere', 'direct', $3) RETURNING id`,
			w.team, c.channel, w.maker)
		says(t, w.took(t, w.say(t, elsewhere, "yes "+code)), "Refused:", "confirmed in the conversation it was proposed in")
		if got := w.statusOf(t, "schedules", "summary"); got != Proposed {
			t.Errorf("it is %s", got)
		}
	})
	t.Run("a code that two wait on", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.propose(t, c, "summary")
		w.propose(t, c, "tally")
		w.exec(t, `UPDATE schedules SET yes_code = '5555' WHERE team_id = $1`, w.team)
		if got := w.took(t, w.say(t, c, "yes 5555")); got != "" {
			t.Errorf("it guessed: %q", got)
		}
	})
	t.Run("where agents may not schedule any more", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.propose(t, c, "summary")
		o := w.yes(t, c)
		w.exec(t, `INSERT INTO team_settings (team_id, agents_may_schedule) VALUES ($1, false)
			ON CONFLICT (team_id) DO UPDATE SET agents_may_schedule = false`, w.team)
		says(t, w.took(t, o), "not acted on", "do not let agents schedule")
		if got := w.statusOf(t, "schedules", "summary"); got != Proposed {
			t.Errorf("it is %s", got)
		}
		if got := w.took(t, w.say(t, c, "yes 0000")); got != "" {
			t.Errorf("a code that nothing waits on came to %q", got)
		}
	})
	t.Run("of one who may not schedule any more", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.propose(t, c, "summary")
		o := w.yes(t, c)
		w.exec(t, `UPDATE team_members SET role = 'guest' WHERE user_id = $1`, w.maker)
		says(t, w.took(t, o), "not acted on", "schedule:write")
		if got := w.statusOf(t, "schedules", "summary"); got != Proposed {
			t.Errorf("it is %s", got)
		}
	})
	t.Run("of somebody else", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.propose(t, c, "summary")
		r := w.runOf(w.yes(t, c))
		r.User = w.other
		if got, err := w.service.TakeYes(t.Context(), r); err != nil || got != "" {
			t.Errorf("it came to %q, %v", got, err)
		}
		if got := w.statusOf(t, "schedules", "summary"); got != Proposed {
			t.Errorf("it is %s", got)
		}
	})
	t.Run("of an agent that may not propose any more", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.propose(t, c, "summary")
		r := w.runOf(w.yes(t, c))
		r.Ungranted = true
		got, err := w.service.TakeYes(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		says(t, got, "not acted on", "this agent may not set up schedules")
		if got := w.statusOf(t, "schedules", "summary"); got != Proposed {
			t.Errorf("it is %s", got)
		}
	})
	t.Run("for one reason, the nearest", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.propose(t, c, "summary")
		r := w.runOf(w.yes(t, c))
		r.Ungranted = true
		w.exec(t, `UPDATE team_members SET role = 'guest' WHERE user_id = $1`, w.maker)
		if got, err := w.service.TakeYes(t.Context(), r); err != nil || !strings.Contains(got, "schedule:write") || strings.Contains(got, "this agent") {
			t.Errorf("it came to %q, %v", got, err)
		}
	})
	t.Run("of a run that no message began", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.propose(t, c, "summary")
		o := w.yes(t, c)
		w.exec(t, `UPDATE runs SET message_id = NULL WHERE id = $1`, o.Run)
		if got := w.took(t, o); got != "" {
			t.Errorf("it came to %q", got)
		}
		if got := w.statusOf(t, "schedules", "summary"); got != Proposed {
			t.Errorf("it is %s", got)
		}
	})
	t.Run("after its hour", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.propose(t, c, "summary")
		o := w.yes(t, c)
		w.clock = w.clock.Add(2 * time.Hour)
		says(t, w.took(t, o), "Refused:", "lapsed")
		if got := w.statusOf(t, "schedules", "summary"); got != Proposed {
			t.Errorf("it is %s", got)
		}
	})
}

// On a channel with a word of its own, a yes holds that as well.
func TestAYesMayHoldTheBotsWord(t *testing.T) {
	w := newWorld(t)
	c := w.chat(t)
	w.propose(t, c, "summary")
	code := w.codes(t)
	if got := w.took(t, w.say(t, c, "oa, yes "+code)); got != "" {
		t.Fatalf("with no such word it came to %q", got)
	}
	w.exec(t, `INSERT INTO bots (id, team_id, channel_id, name, agent_id, trigger_word)
		SELECT $2, $1, $2, 'oa', id, 'oa' FROM agents WHERE team_id = $1 LIMIT 1
		ON CONFLICT (id) DO UPDATE SET trigger_word = 'oa'`, w.team, c.channel)
	says(t, w.took(t, w.say(t, c, "oa, yes "+code)), `Confirmed "summary"`)
}

// In a group with several bots a yes names none of them. It is for the one whose run asked.
func TestAYesWaitsForTheBotThatAsked(t *testing.T) {
	w := newWorld(t)
	c := w.chat(t)
	w.propose(t, c, "summary")
	var bot, channel uuid.UUID
	w.scan(t, &channel, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'telegram', 'group') RETURNING id`, w.team)
	w.scan(t, &bot, `INSERT INTO bots (team_id, channel_id, agent_id, name) SELECT $1, $2, id, 'asker' FROM agents WHERE team_id = $1 LIMIT 1 RETURNING id`, w.team, channel)
	w.exec(t, `UPDATE runs SET bot_id = $2 WHERE id = (SELECT proposed_run FROM schedules WHERE team_id = $1 AND name = 'summary')`, w.team, bot)
	other := uuid.New()
	own := db.YesWaitsForBotParams{TeamID: w.team, Maker: w.maker, Code: w.codes(t), SessionID: c.session, BotID: &bot}
	for name, c := range map[string]struct {
		change func(*db.YesWaitsForBotParams)
		want   bool
	}{
		"its own":              {func(*db.YesWaitsForBotParams) {}, true},
		"another bot's":        {func(p *db.YesWaitsForBotParams) { p.BotID = &other }, false},
		"no bot's":             {func(p *db.YesWaitsForBotParams) { p.BotID = nil }, false},
		"another code":         {func(p *db.YesWaitsForBotParams) { p.Code = "none" }, false},
		"somebody else's":      {func(p *db.YesWaitsForBotParams) { p.Maker = w.other }, false},
		"another conversation": {func(p *db.YesWaitsForBotParams) { p.SessionID = uuid.New() }, false},
		"another team's":       {func(p *db.YesWaitsForBotParams) { p.TeamID = uuid.New() }, false},
	} {
		p := own
		c.change(&p)
		if got, err := w.store.YesWaitsForBot(t.Context(), p); err != nil || got != c.want {
			t.Errorf("%s: %v, %v; want %v", name, got, err, c.want)
		}
	}
}
