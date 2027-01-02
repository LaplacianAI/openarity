package triggers

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func (w *world) statusOf(t *testing.T, table, name string) string {
	t.Helper()
	var status string
	w.scan(t, &status, `SELECT status FROM `+table+` WHERE team_id = $1 AND name = $2`, w.team, name)
	return status
}

// takes has the brain take a message of the maker's in c as it comes, and keeps what comes of it. The
// runs there are left as they are.
func (w *world) takes(t *testing.T, c chat, text string, and ...func(*gateway.Yes)) gateway.Taken {
	t.Helper()
	y := gateway.Yes{Team: w.team, User: w.maker, Session: c.session}
	y.Code, _ = gateway.YesCode(text, "")
	w.scan(t, &y.Message, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text, received_at)
		VALUES ($1, $2, $3, gen_random_uuid()::text, $4, now() + interval '1 day') RETURNING id`, c.channel, c.session, w.maker, text)
	for _, set := range and {
		set(&y)
	}
	var got gateway.Taken
	if err := w.store.InTx(t.Context(), func(q *db.Queries) error {
		var err error
		got, err = w.service.TakeMessage(t.Context(), q, y)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return got
}

// granted lets the agent of the chats propose, as one that did may.
func (w *world) granted(t *testing.T, yes bool) {
	t.Helper()
	w.exec(t, `UPDATE agents SET schedule = $2 WHERE team_id = $1 AND name = 'chat'`, w.team, yes)
}

// A yes is taken as its message comes, whatever works there, and the run that asked may still. It is done
// once, and what it says is for the chat.
func TestAYesIsTakenWithNoRun(t *testing.T) {
	t.Run("a schedule, while the run that asked still works", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.propose(t, c, "summary")
		w.granted(t, true)
		if n := w.count(t, `SELECT count(*) FROM runs WHERE session_id = $1 AND finished_at IS NULL`, c.session); n != 1 {
			t.Fatalf("%d runs work there, want the one that asked", n)
		}
		code := w.codes(t)
		got := w.takes(t, c, "yes "+code)
		says(t, got.Says, "“summary” is on. Next: ", "(UTC).")
		var asker uuid.UUID
		w.scan(t, &asker, `SELECT proposed_run FROM schedules WHERE team_id = $1`, w.team)
		if got.Run != asker || len(got.Begun) != 0 || w.statusOf(t, "schedules", "summary") != Active {
			t.Errorf("it came to %+v, and the schedule is %s", got, w.statusOf(t, "schedules", "summary"))
		}
		if n := w.count(t, `SELECT count(*) FROM runs WHERE session_id = $1 AND finished_at IS NULL`, c.session); n != 1 {
			t.Errorf("%d runs work there after it", n)
		}
		if again := w.takes(t, c, "yes "+code); again.Run != uuid.Nil {
			t.Errorf("sent again it came to %+v", again)
		}
	})
	t.Run("said aloud", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.propose(t, c, "summary")
		w.granted(t, true)
		w.exec(t, `UPDATE schedules SET yes_code = '9507' WHERE team_id = $1`, w.team)
		says(t, w.takes(t, c, "Yes, nine five oh seven.").Says, "“summary” is on.")
		if got := w.statusOf(t, "schedules", "summary"); got != Active {
			t.Errorf("it is %s", got)
		}
	})
	t.Run("a watcher", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.call(t, w.say(t, c, "watch prices"), WatchToolName, map[string]any{
			"action": "create", "name": "prices", "objective": "Tell me what moved.", "source": "web_page",
			"url": "https://example.com/prices", "every": "2h",
		})
		w.granted(t, true)
		says(t, w.takes(t, c, "yes "+w.codes(t)).Says, "“prices” is on. It checks")
		if got := w.statusOf(t, "watchers", "prices"); got != Active {
			t.Errorf("it is %s", got)
		}
	})
	for action, c := range map[string]struct {
		says  string
		begun int
	}{
		askDelete: {"“summary” is deleted.", 0},
		askRunNow: {"“summary” is begun now.", 1},
	} {
		t.Run(action, func(t *testing.T) {
			w := newWorld(t)
			w.make(t, hourly("summary"))
			ch := w.chat(t)
			w.call(t, ch.origin, ScheduleToolName, map[string]any{"action": action, "ref": "summary"})
			w.granted(t, true)
			handed := len(w.runs.ids)
			got := w.takes(t, ch, "yes "+w.codes(t))
			says(t, got.Says, c.says)
			if len(got.Begun) != c.begun || len(w.runs.ids) != handed {
				t.Errorf("it began %v, and handed over %d before it was saved", got.Begun, len(w.runs.ids)-handed)
			}
		})
	}
	t.Run("a look of a watcher", func(t *testing.T) {
		w := newWorld(t)
		c := w.chat(t)
		w.call(t, w.say(t, c, "watch prices"), WatchToolName, map[string]any{
			"action": "create", "name": "prices", "objective": "Tell me what moved.", "source": "web_page",
			"url": "https://example.com/prices", "every": "2h",
		})
		w.granted(t, true)
		w.takes(t, c, "yes "+w.codes(t))
		w.call(t, w.say(t, c, "look now"), WatchToolName, map[string]any{"action": askRunNow, "ref": "prices"})
		if got := w.takes(t, c, "yes "+w.codes(t)); got.Says != "“prices” checks in a moment." || len(got.Begun) != 0 {
			t.Errorf("it came to %+v", got)
		}
	})
	t.Run("a change", func(t *testing.T) {
		w := newWorld(t)
		w.make(t, hourly("summary"))
		c := w.chat(t)
		w.call(t, c.origin, ScheduleToolName, map[string]any{"action": "update", "ref": "summary", "every": "3h"})
		w.granted(t, true)
		says(t, w.takes(t, c, "yes "+w.codes(t)).Says, "“summary” is changed. Next: ")
	})
}

// What is not taken changes nothing, and the chat is told why, where it is somebody's yes to something there.
func TestAYesThatIsNotTakenSaysWhy(t *testing.T) {
	for name, c := range map[string]struct {
		before func(*testing.T, *world, chat)
		and    func(*world, *gateway.Yes)
		want   string // "" is that nothing waits on it there
	}{
		"after its hour": {before: func(_ *testing.T, w *world, _ chat) { w.clock = w.clock.Add(2 * time.Hour) }, want: "waited more than an hour"},
		"a guest's": {before: func(t *testing.T, w *world, _ chat) {
			w.exec(t, `UPDATE team_members SET role = 'guest' WHERE user_id = $1`, w.maker)
		}, want: "you may not set up schedules"},
		"one's who may start no run": {before: func(t *testing.T, w *world, _ chat) {
			w.exec(t, `INSERT INTO roles (name) VALUES ('planner')`)
			w.exec(t, `INSERT INTO role_permissions (role, action) VALUES ('planner', 'schedule:write')`)
			w.exec(t, `UPDATE team_members SET role = 'planner' WHERE user_id = $1`, w.maker)
		}, want: "you may not start runs"},
		"where no agent may": {before: func(t *testing.T, w *world, _ chat) {
			w.exec(t, `INSERT INTO team_settings (team_id, agents_may_schedule) VALUES ($1, false)
				ON CONFLICT (team_id) DO UPDATE SET agents_may_schedule = false`, w.team)
		}, want: "does not let agents set up schedules"},
		"where that agent may not": {before: func(t *testing.T, w *world, _ chat) { w.granted(t, false) }, want: "that agent may not"},
		"two on one code": {before: func(t *testing.T, w *world, c chat) {
			w.propose(t, c, "tally")
			w.exec(t, `UPDATE schedules SET yes_code = '5555' WHERE team_id = $1`, w.team)
		}, and: func(_ *world, y *gateway.Yes) { y.Code = "5555" }, want: "two things wait on that code"},
		"somebody else's":    {and: func(w *world, y *gateway.Yes) { y.User = w.other }},
		"another code":       {and: func(_ *world, y *gateway.Yes) { y.Code = "none" }},
		"another chat's":     {and: func(_ *world, y *gateway.Yes) { y.Session = uuid.New() }},
		"to another bot":     {and: func(_ *world, y *gateway.Yes) { y.Bot = ptr(uuid.New()) }},
		"another team's":     {and: func(_ *world, y *gateway.Yes) { y.Team = uuid.New() }},
		"its words say less": {and: func(w *world, y *gateway.Yes) { y.Message = uuid.New() }, want: "only a message from the person"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			ch := w.chat(t)
			w.propose(t, ch, "summary")
			w.granted(t, true)
			if c.before != nil {
				c.before(t, w, ch)
			}
			code := strings.Fields(w.codes(t))[0]
			got := w.takes(t, ch, "yes "+code, func(y *gateway.Yes) {
				if c.and != nil {
					c.and(w, y)
				}
			})
			if c.want == "" && (got.Run != uuid.Nil || got.Says != "") {
				t.Errorf("it came to %+v", got)
			} else if c.want != "" {
				says(t, got.Says, "Nothing was changed: ", c.want)
			}
			if got := w.statusOf(t, "schedules", "summary"); got != Proposed {
				t.Errorf("it is %s", got)
			}
		})
	}
}

// What is confirmed and cannot be done is left as it was, and the message of the yes is stored all the
// same. The ask waits on, so that the same yes does it once it can be done.
func TestAYesThatCannotBeDoneIsOneToSendAgain(t *testing.T) {
	for name, c := range map[string]struct {
		ask   map[string]any
		stops func(*testing.T, *world)
		clear string // what has to go before it can be done
		why   string
		then  string
	}{
		"a name that is taken": {
			ask:   map[string]any{"action": "update", "ref": "summary", "name": "tally"},
			stops: func(t *testing.T, w *world) { w.make(t, hourly("tally")) },
			clear: `UPDATE schedules SET name = 'another' WHERE name = 'tally'`,
			why:   "you already have a schedule named", then: "“tally” is changed.",
		},
		"run while its last run works": {
			ask: map[string]any{"action": askRunNow, "ref": "summary"},
			stops: func(t *testing.T, w *world) {
				if _, err := w.service.RunNow(t.Context(), w.who(), Ref{Name: "summary"}); err != nil {
					t.Fatal(err)
				}
				w.clock = w.clock.Add(time.Minute)
			},
			clear: `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE finished_at IS NULL`,
			why:   "try again when it has finished", then: "“summary” is begun now.",
		},
		"a delete that breaks half way": {
			ask: map[string]any{"action": askDelete, "ref": "summary"},
			stops: func(t *testing.T, w *world) {
				w.exec(t, `CREATE FUNCTION breaks() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'broken'; END $$`)
				w.exec(t, `CREATE TRIGGER breaks BEFORE UPDATE ON schedules FOR EACH ROW WHEN (NEW.status = 'deleted') EXECUTE FUNCTION breaks()`)
			},
			clear: `DROP TRIGGER breaks ON schedules`,
			why:   "it could not delete just now; send the yes again", then: "“summary” is deleted.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.make(t, hourly("summary"))
			ch := w.chat(t)
			w.call(t, ch.origin, ScheduleToolName, c.ask)
			w.granted(t, true)
			c.stops(t, w)
			code := w.codes(t)
			got := w.takes(t, ch, "yes "+code)
			says(t, got.Says, unchangedSays, c.why)
			if strings.Contains(got.Says, "ask for it again") || len(got.Begun) != 0 {
				t.Errorf("it came to %+v, and the yes is to be sent again", got)
			}
			if n := w.count(t, `SELECT count(*) FROM messages WHERE text = 'yes ' || $1`, code); n != 1 {
				t.Errorf("its message is stored %d times", n)
			}
			if now, is := w.codes(t), w.statusOf(t, "schedules", "summary"); now != code || is != Active {
				t.Errorf("what waits has the code %q, and the schedule is %s", now, is)
			}
			w.exec(t, c.clear)
			says(t, w.takes(t, ch, "yes "+code).Says, c.then)
			if now := w.codes(t); now != "" {
				t.Errorf("%s waits once it is done", now)
			}
		})
	}
}

// A webhook watcher that a yes deletes keeps its secret until that is saved, and where it cannot be deleted
// it keeps it for good: it would be there, and take nothing, without it.
func TestADeleteByAYesDestroysTheSecretOnceItIsSaved(t *testing.T) {
	for name, breaks := range map[string]bool{"it is deleted": false, "it cannot be": true} {
		t.Run(name, func(t *testing.T) {
			h := newHooking(t)
			v := h.hook(t, "releases", 0)
			path := secretPath(&v.Watcher)
			c := h.chat(t)
			h.call(t, c.origin, WatchToolName, map[string]any{"action": askDelete, "ref": "releases"})
			h.granted(t, true)
			if breaks {
				h.exec(t, `CREATE FUNCTION breaks() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'broken'; END $$`)
				h.exec(t, `CREATE TRIGGER breaks BEFORE UPDATE ON watchers FOR EACH ROW WHEN (NEW.status = 'deleted') EXECUTE FUNCTION breaks()`)
			}
			got := h.takes(t, c, "yes "+h.codes(t))
			if !h.vault.has(path) {
				t.Error("its secret is destroyed before the delete is saved")
			}
			if (got.Saved == nil) != breaks {
				t.Fatalf("it came to %+v", got)
			}
			if breaks {
				says(t, got.Says, unchangedSays)
				return
			}
			says(t, got.Says, "“releases” is deleted.")
			if got.Saved(t.Context()); h.vault.has(path) {
				t.Error("its secret is there still")
			}
		})
	}
}

// It is saved with its message, or not at all: a delivery that fails after it is made again whole.
func TestAYesIsSavedWithItsMessage(t *testing.T) {
	w := newWorld(t)
	c := w.chat(t)
	w.propose(t, c, "summary")
	w.granted(t, true)
	y := gateway.Yes{Team: w.team, User: w.maker, Session: c.session, Code: w.codes(t)}
	w.scan(t, &y.Message, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text, received_at)
		VALUES ($1, $2, $3, 'm-yes', $4, now() + interval '1 day') RETURNING id`, c.channel, c.session, w.maker, "yes "+y.Code)
	lost := errors.New("the connection is lost")
	if err := w.store.InTx(t.Context(), func(q *db.Queries) error {
		if got, err := w.service.TakeMessage(t.Context(), q, y); err != nil || !strings.Contains(got.Says, "is on") {
			t.Errorf("it came to %+v, %v", got, err)
		}
		return lost
	}); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	if got := w.statusOf(t, "schedules", "summary"); got != Proposed {
		t.Errorf("it is %s, though nothing was saved", got)
	}
}
