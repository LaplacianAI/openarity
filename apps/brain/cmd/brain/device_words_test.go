package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// lostMac is a computer the world's user linked, and words said on it that
// w.run took.
type lostMac struct {
	db.Device
	w *handWorld
}

func (w *handWorld) lostMac(t *testing.T) lostMac {
	t.Helper()
	ch, err := w.store.CreateChannel(t.Context(), db.CreateChannelParams{TeamID: w.team, Provider: db.DeviceProvider, Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member') ON CONFLICT DO NOTHING`, w.team, w.user)
	_, pass := auth.NewDeviceSecret(auth.DevicePass)
	_, key := auth.NewDeviceSecret(auth.DeviceKey)
	challenge, _ := auth.ChallengeOf(uuid.NewString() + uuid.NewString())
	d, err := w.store.CreateDevice(t.Context(), db.CreateDeviceParams{
		TeamID: w.team, ChannelID: ch.ID, UserID: w.user, Name: "Lost Mac", Platform: "macos", PassHash: pass, Challenge: challenge, PassSeconds: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.store.ClaimDevice(t.Context(), db.ClaimDeviceParams{PassHash: pass, Challenge: challenge, KeyHash: key}); err != nil {
		t.Fatal(err)
	}
	mac := lostMac{Device: d, w: w}
	mac.said(t, w.run)
	return mac
}

// said is something said on it that run took.
func (m lostMac) said(t *testing.T, run uuid.UUID) {
	t.Helper()
	var id uuid.UUID
	if err := m.w.raw.QueryRow(t.Context(), `
		INSERT INTO messages (channel_id, session_id, user_id, external_id, text, device_id)
		VALUES ($1, $2, $3, $4, 'find the unpaid invoices', $5) RETURNING id`,
		m.w.channel.ID, m.w.session, m.w.user, uuid.NewString(), m.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := m.w.store.MarkMessageAsks(t.Context(), db.MarkMessageAsksParams{MessageID: id, RunID: run}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.w.store.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: run, Only: &id}); err != nil {
		t.Fatal(err)
	}
}

func (m lostMac) signOut(t *testing.T) {
	t.Helper()
	if _, err := m.w.store.SignOutDevice(t.Context(), db.MarkDeviceSignedOutParams{
		ID: m.ID, ChannelID: m.ChannelID, TeamID: m.TeamID, By: m.w.user,
	}); err != nil {
		t.Fatalf("SignOutDevice: %v", err)
	}
}

func (w *handWorld) status(t *testing.T, run uuid.UUID) string {
	t.Helper()
	var st string
	if err := w.raw.QueryRow(t.Context(), `SELECT status FROM runs WHERE id = $1`, run).Scan(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

// A lost computer's orders do not go on, however far they got: not with an
// agent the work was handed to, whose run nobody's words began, and not with
// one it is still on its way to.
func TestSigningADeviceOutStopsWhatItsWordsLedTo(t *testing.T) {
	w := newHandWorld(t, "group", true)
	mac := w.lostMac(t)
	other := w.scoutRunOf(t, "g-2")

	w.post(t, w.run, 1, "Ledger, add them up.", "ledger")
	handed := w.deliver(t)
	if len(handed) != 1 {
		t.Fatalf("handed to %v, want one run", handed)
	}
	w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now(), output = 'handed over' WHERE id = $1`, w.run)
	w.post(t, handed[0], 1, "Scout, which are overdue?", "scout")

	mac.signOut(t)

	if st := w.status(t, handed[0]); st != "cancelled" {
		t.Errorf("the run the work was handed to is %s, want cancelled", st)
	}
	if state, reason := w.handover(t, handed[0], 1); state != "refused" {
		t.Errorf("the hand-over on its way is %s (%s), want it called off", state, reason)
	}
	if ids := w.deliver(t); len(ids) != 0 {
		t.Errorf("it was handed over all the same: %v", ids)
	}
	var line string
	if err := w.raw.QueryRow(t.Context(), `SELECT text FROM replies WHERE kind = 'chain' ORDER BY created_at DESC LIMIT 1`).Scan(&line); err != nil || !strings.HasPrefix(line, "Stopped by ") {
		t.Errorf("the chat is told %q (%v), want that it was stopped", line, err)
	}
	if st := w.status(t, other); st != "queued" {
		t.Errorf("a run elsewhere is %s, want it left alone", st)
	}
}

// Nothing may be at work at all, and the work still on its way from one agent
// to the next. The one that sends it on never heard the device.
func TestSigningADeviceOutCallsOffAHandoverWithNothingAtWork(t *testing.T) {
	w := newHandWorld(t, "group", true)
	mac := w.lostMac(t)
	over := func(run uuid.UUID) {
		w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now(), output = 'handed over' WHERE id = $1`, run)
	}
	w.post(t, w.run, 1, "Ledger, add them up.", "ledger")
	handed := w.deliver(t)
	over(w.run)
	w.post(t, handed[0], 1, "Scout, which are overdue?", "scout")
	over(handed[0])

	mac.signOut(t)
	if ids := w.deliver(t); len(ids) != 0 {
		t.Errorf("it was handed over all the same: %v", ids)
	}
	if state, reason := w.handover(t, handed[0], 1); state != "refused" {
		t.Errorf("the hand-over is %s (%s), want it called off", state, reason)
	}
}

// scoutRunOf is a run of Scout's in another conversation of the channel.
func (w *handWorld) scoutRunOf(t *testing.T, ref string) uuid.UUID {
	t.Helper()
	was := w.session
	defer func() { w.session = was }()
	if err := w.raw.QueryRow(t.Context(), `INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, $3, 'group') RETURNING id`,
		w.team, w.channel.ID, ref).Scan(&w.session); err != nil {
		t.Fatal(err)
	}
	return w.scoutRun(t)
}

// A run at work is asked to stop, and goes on until its worker looks. What it
// hands over meanwhile has no chain a sign-out could have found.
func TestWhatASignedOutDevicesRunHandsOverLateIsRefused(t *testing.T) {
	w := newHandWorld(t, "group", true)
	mac := w.lostMac(t)
	w.exec(t, `UPDATE runs SET status = 'running', worker = 'w1', heartbeat_at = now() WHERE id = $1`, w.run)
	mac.signOut(t)

	w.post(t, w.run, 1, "Ledger, add them up.", "ledger")
	if ids := w.deliver(t); len(ids) != 0 {
		t.Errorf("it started %v", ids)
	}
	if state, reason := w.handover(t, w.run, 1); state != "refused" || !strings.Contains(reason, "signed out") {
		t.Errorf("the hand-over is %s (%s), want it refused for the device", state, reason)
	}

	// The same from a device still linked is handed over.
	w = newHandWorld(t, "group", true)
	w.lostMac(t)
	w.post(t, w.run, 1, "Ledger, add them up.", "ledger")
	if ids := w.deliver(t); len(ids) != 1 {
		t.Errorf("from a linked device it started %v, want one run", ids)
	}
}

// Someone taken out of the team is signed out everywhere, and what they left
// at work stops with that.
func TestRemovingAMemberStopsWhatTheirDevicesBegan(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.lostMac(t)
	if err := w.store.RemoveMember(t.Context(), w.team, w.user); err != nil {
		t.Fatal(err)
	}
	if st := w.status(t, w.run); st != "cancelled" {
		t.Errorf("their run is %s, want cancelled", st)
	}

	w = newHandWorld(t, "group", true)
	w.lostMac(t)
	w.refuseCancels(t)
	if err := w.store.RemoveMember(t.Context(), w.team, w.user); !errors.Is(err, db.ErrStopPartWay) {
		t.Errorf("RemoveMember = %v, want it said that a run goes on", err)
	}
	if _, err := w.store.FindTeamMember(t.Context(), db.FindTeamMemberParams{TeamID: w.team, UserID: w.user}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("they are in the team still: %v", err)
	}
}

// An answer goes on with whoever the work was handed to, so a stream of it is
// not over when the agent that was asked is.
func TestAnAnswerIsOverWhenWhatItWasHandedToIs(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.lostMac(t)
	var message uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `SELECT message_id FROM message_asks WHERE consumed_by = $1`, w.run).Scan(&message); err != nil {
		t.Fatal(err)
	}
	answering := func(want bool, when string) {
		t.Helper()
		got, err := w.store.StillAnswering(t.Context(), db.StillAnsweringParams{MessageID: &message})
		if err != nil || got != want {
			t.Errorf("%s: still answering %v (%v), want %v", when, got, err, want)
		}
	}
	answering(true, "while it works")
	w.post(t, w.run, 1, "Ledger, add them up.", "ledger")
	w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now(), output = 'handed over' WHERE id = $1`, w.run)
	answering(true, "while the hand-over is on its way")
	handed := w.deliver(t)
	answering(true, "while the other agent works")
	w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now(), output = '£120' WHERE id = $1`, handed[0])
	answering(false, "once that is over")
}

// asked is the waiting run having asked its person something.
func (w *chatWorld) asked(t *testing.T, call, question string) {
	t.Helper()
	if _, err := w.raw.Exec(t.Context(), `
		INSERT INTO questions (team_id, run_id, root_run_id, session_id, call_id, question, expires_at)
		VALUES ($1, $2, $2, $3, $4, $5, now() + interval '1 hour')`, w.team, w.run, w.session, call, question); err != nil {
		t.Fatalf("insert question: %v", err)
	}
	if _, err := w.raw.Exec(t.Context(), `UPDATE runs SET waiting_for = 'question' WHERE id = $1`, w.run); err != nil {
		t.Fatal(err)
	}
}

func (w *chatWorld) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := w.raw.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// withBots gives the channel two bots: the agent at work's, and another's.
func (w *chatWorld) withBots(t *testing.T) (its, others gateway.Channel) {
	t.Helper()
	var other uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `
		INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'reviewer', 'test/model', 1024, 'react', 5) RETURNING id`, w.team).Scan(&other); err != nil {
		t.Fatal(err)
	}
	bot := func(agent uuid.UUID, name string) gateway.Channel {
		b, err := w.store.CreateBot(t.Context(), db.CreateBotParams{
			ID: uuid.New(), TeamID: w.team, ChannelID: w.channel.ID, AgentID: &agent, Name: name,
		})
		if err != nil {
			t.Fatal(err)
		}
		return gateway.Channel{ID: w.channel.ID, TeamID: w.team, BotID: &b.ID, AgentID: &agent}
	}
	return bot(w.agent, "triage"), bot(other, "reviewer")
}

// A platform sends a message again, and an app says it again after a lost
// connection. An answer given once is given once: it is no second message to
// the run that asked, nor, once that is over, the start of another.
func TestAnAnswerSentAgainDoesNothingAgain(t *testing.T) {
	for what, asks := range map[string]struct {
		said string
		wait func(*testing.T, *chatWorld)
	}{
		"to a question": {"on Friday", func(t *testing.T, w *chatWorld) { t.Helper(); w.asked(t, "c1", "When?") }},
		"to a request":  {"yes 7K2F", func(t *testing.T, w *chatWorld) { t.Helper(); w.ask(t, "c1", "7K2F", time.Hour, false) }},
	} {
		t.Run(what, func(t *testing.T) {
			w := newChatWorld(t, "admin")
			its, others := w.withBots(t)
			asks.wait(t, w)
			w.channel = its
			w.say(t, w.user, "m-1", asks.said, nil)
			if got := w.runs.got(); len(got) != 1 || got[0] != w.run {
				t.Fatalf("resumed %v, want the run that asked", got)
			}

			var message uuid.UUID
			if err := w.raw.QueryRow(t.Context(), `SELECT id FROM messages WHERE external_id = 'm-1'`).Scan(&message); err != nil {
				t.Fatal(err)
			}
			if on, err := w.store.StillAnswering(t.Context(), db.StillAnsweringParams{MessageID: &message}); err != nil || !on {
				t.Errorf("what comes of the answer is over at once (%v): nobody could follow it", err)
			}

			w.say(t, w.user, "m-1", asks.said, nil)
			if n := w.count(t, `SELECT count(*) FROM agent_steers`); n != 0 {
				t.Errorf("sent again, it was also sent to the run as something new, %d times", n)
			}
			if _, err := w.raw.Exec(t.Context(), `UPDATE runs SET status = 'succeeded', finished_at = now(), output = 'done' WHERE id = $1`, w.run); err != nil {
				t.Fatal(err)
			}
			w.say(t, w.user, "m-1", asks.said, nil)
			if n := w.count(t, `SELECT count(*) FROM runs`); n != 1 {
				t.Errorf("sent again after the run was over, it left %d runs, want the one", n)
			}
			if on, err := w.store.StillAnswering(t.Context(), db.StillAnsweringParams{MessageID: &message}); err != nil || on {
				t.Errorf("still answering once the run is over (%v)", err)
			}

			// Another agent in the chat was asked nothing: to it, the same
			// message is a message.
			if what == "to a question" {
				w.channel = others
				w.say(t, w.user, "m-1", asks.said, nil)
				if n := w.count(t, `SELECT count(*) FROM runs WHERE agent_id = $1`, *others.AgentID); n != 1 {
					t.Errorf("the other agent has %d runs, want one of its own", n)
				}
			}
		})
	}
}

// "stop" stops a chain. Sent again, there is none at work, and it must not be
// taken for something to work on.
func TestAStopSentAgainStartsNothing(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin') ON CONFLICT DO NOTHING`, w.team, w.user)
	w.post(t, w.run, 1, "Ledger, add them up.", "ledger")
	w.deliver(t)
	before := w.runCount(t)
	for range 2 {
		in := gateway.NewInbox(inbox{w.store.Store}, &resumes{}, discardLogger()).StoppingChains(w.store.Store)
		if err := in.Deliver(t.Context(), gateway.Channel{ID: w.channel.ID, TeamID: w.team, BotID: &w.scoutBot, AgentID: &w.scout}, []gateway.Delivery{{
			UserID: w.user,
			Inbound: gateway.Inbound{
				ExternalID: "stop-1", Author: gateway.Author{Ref: "u-1"}, Session: gateway.Session{Ref: "g-1", Kind: gateway.SessionGroup}, Text: "@acme_scout_bot stop",
				Mentions: []gateway.Mention{{Handle: "@acme_scout_bot", IsUs: true}},
			},
		}}); err != nil {
			t.Fatal(err)
		}
		if n := w.runCount(t); n != before {
			t.Fatalf("%d runs after a stop, want the %d there were", n, before)
		}
	}
	var stopped bool
	if err := w.raw.QueryRow(t.Context(), `SELECT stopped_at IS NOT NULL FROM chains WHERE session_id = $1`, w.session).Scan(&stopped); err != nil || !stopped {
		t.Errorf("the chain is not stopped (%v)", err)
	}
}

func (w *handWorld) runCount(t *testing.T) (n int) {
	t.Helper()
	if err := w.raw.QueryRow(t.Context(), `SELECT count(*) FROM runs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Which chats are read live is asked of a channel's row (db.ReadLive, held to
// the SQL by a test of its own) and of its provider. Apart, the API would take
// for the app what the gateway posts to.
func TestTheRegistryAndTheRowsAgreeOnWhatIsReadLive(t *testing.T) {
	t.Parallel()

	reg, err := newRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range reg.Names() {
		if reg.ReadLive(name) != db.ReadLive(name) {
			t.Errorf("%s is read live: %v by its provider, %v by its row", name, reg.ReadLive(name), db.ReadLive(name))
		}
	}
	if !reg.ReadLive(db.DeviceProvider) {
		t.Error("the app is not read live")
	}
}
