package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// lostMac is a computer the world's user linked, and words said on it that
// w.run took.
type lostMac struct {
	db.Device
	w     *handWorld
	first uuid.UUID // the message w.run took
}

// lostMac makes the world's conversation what a computer speaks in: its
// person's own chat with the app's agents.
func (w *handWorld) lostMac(t *testing.T) lostMac {
	t.Helper()
	w.exec(t, `UPDATE channels SET provider = $2 WHERE id = $1`, w.channel.ID, db.DeviceProvider)
	w.exec(t, `UPDATE sessions SET kind = 'direct', user_id = $2 WHERE id = $1`, w.session, w.user)
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member') ON CONFLICT DO NOTHING`, w.team, w.user)
	_, pass := auth.NewDeviceSecret(auth.DevicePass)
	_, key := auth.NewDeviceSecret(auth.DeviceKey)
	challenge, _ := auth.ChallengeOf(uuid.NewString() + uuid.NewString())
	d, err := w.store.CreateDevice(t.Context(), db.CreateDeviceParams{
		TeamID: w.team, ChannelID: w.channel.ID, UserID: w.user, Name: "Lost Mac", Platform: "macos", PassHash: pass, Challenge: challenge, PassSeconds: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.store.ClaimDevice(t.Context(), db.ClaimDeviceParams{PassHash: pass, Challenge: challenge, KeyHash: key}); err != nil {
		t.Fatal(err)
	}
	mac := lostMac{Device: d, w: w}
	mac.first = mac.said(t, w.run)
	return mac
}

// said is something said on it that run took.
func (m lostMac) said(t *testing.T, run uuid.UUID) uuid.UUID {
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
	return id
}

// answering checks whether an answer to its first words is still being
// written.
func (m lostMac) answering(t *testing.T, want bool, when string) {
	t.Helper()
	got, err := m.w.store.StillAnswering(t.Context(), db.StillAnsweringParams{MessageID: &m.first})
	if err != nil || got != want {
		t.Errorf("%s: still answering %v (%v), want %v", when, got, err, want)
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
	w.finish(t, w.run)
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
	w.post(t, w.run, 1, "Ledger, add them up.", "ledger")
	handed := w.deliver(t)
	w.finish(t, w.run)
	w.post(t, handed[0], 1, "Scout, which are overdue?", "scout")
	w.finish(t, handed[0])

	mac.signOut(t)
	// At once, and not when it is delivered: a delivery that had begun would
	// start the run after the sign-out had looked.
	if state, reason := w.handover(t, handed[0], 1); state != "refused" {
		t.Errorf("the hand-over is %s (%s), want it called off", state, reason)
	}
	if ids := w.deliver(t); len(ids) != 0 {
		t.Errorf("it was handed over all the same: %v", ids)
	}
}

// An agent at work already is given what is handed to it, and no run of the
// chain's is started: a lost computer's order goes on in a run that was begun
// for something else. The answer is over when that run is, and the sign-out
// stops it.
func TestSigningADeviceOutStopsAnAgentAtWorkThatWasHandedItsWords(t *testing.T) {
	for state, status := range map[string]string{"steered": "queued", "woken": "waiting"} {
		t.Run(state, func(t *testing.T) {
			w := newHandWorld(t, "group", true)
			mac := w.lostMac(t)
			busy := w.ledgerRun(t, status)
			w.post(t, w.run, 1, "Ledger, pay them.", "ledger")
			if ids := w.deliver(t); len(ids) != 0 {
				t.Fatalf("started %v, want Ledger's run at work handed it", ids)
			}
			if got, _ := w.handover(t, w.run, 1); got != state {
				t.Fatalf("the hand-over is %s, want %s", got, state)
			}
			w.finish(t, w.run)
			mac.answering(t, true, "while the agent it was handed to works")

			mac.signOut(t)
			if st := w.status(t, busy); st != "cancelled" {
				t.Errorf("the run that was handed the words is %s, want cancelled", st)
			}
			mac.answering(t, false, "once that is over")
		})
	}
}

// It may end before it reads what it was handed, or its delegate at work may.
// The words are then what the next run of that agent begins with. What the
// agent is asked after, from a desk, is no part of it.
func TestSigningADeviceOutStopsTheRunThatCarriesOnWithWhatWasHandedOver(t *testing.T) {
	for _, delegates := range []bool{false, true} {
		t.Run(fmt.Sprintf("delegates %v", delegates), func(t *testing.T) {
			w := newHandWorld(t, "group", true)
			mac := w.lostMac(t)
			busy := w.ledgerRun(t, "queued")
			delegate := uuid.New()
			if delegates {
				w.exec(t, `
					INSERT INTO runs (id, team_id, session_id, root_run_id, parent_run_id, parent_tool_call, depth, agent_id,
					                  agent_name, input, hub, reply_to_channel, status, worker, heartbeat_at)
					VALUES ($1, $2, $3, $4, $4, 'call-1', 1, $5, 'helper', 'x', false, false, 'running', 'w1', now())`,
					delegate, w.team, w.session, busy, w.agent)
				w.exec(t, `UPDATE runs SET status = 'waiting', waiting_since = now(), waiting_for = 'delegates' WHERE id = $1`, busy)
			}
			w.post(t, w.run, 1, "Ledger, pay them.", "ledger")
			w.deliver(t)
			w.finish(t, w.run)
			if delegates {
				w.finish(t, delegate)
			}
			next := w.finish(t, busy)
			if next == uuid.Nil {
				t.Fatal("nothing carries on with what was handed over")
			}
			mac.answering(t, true, "while that carries on")
			if got := w.handed(t, w.chains(t)); len(got) != 1 || got[0].RunID == nil || *got[0].RunID != next {
				t.Errorf("the chain is said to have gone to %+v, want the run that carries on", got)
			}

			mac.signOut(t)
			if st := w.status(t, next); st != "cancelled" {
				t.Errorf("the run that carries on is %s, want cancelled", st)
			}

			later := w.ledgerRun(t, "queued")
			if err := w.store.StopSignedOutDevice(t.Context(), mac.ID); err != nil {
				t.Fatal(err)
			}
			if st := w.status(t, later); st != "queued" {
				t.Errorf("a run asked for later is %s, want it left alone", st)
			}
			mac.answering(t, false, "though that agent works on something else")
		})
	}
}

// What an agent at work did read is its own: a run that carries on with other
// words, sent to it too late, has nothing of the lost computer's in it.
func TestSigningADeviceOutLeavesARunThatCarriesOnWithOtherWords(t *testing.T) {
	w := newHandWorld(t, "group", true)
	mac := w.lostMac(t)
	busy := w.ledgerRun(t, "queued")
	w.post(t, w.run, 1, "Ledger, pay them.", "ledger")
	w.deliver(t)
	w.finish(t, w.run)
	w.exec(t, `DELETE FROM agent_steers`) // it read them
	if err := w.store.AddSteer(t.Context(), db.AddSteerParams{RunID: busy, Text: "and what is for lunch?"}); err != nil {
		t.Fatal(err)
	}
	next := w.finish(t, busy)
	if next == uuid.Nil {
		t.Fatal("nothing carries on with the late words")
	}
	mac.answering(t, false, "while that agent works on other words")
	mac.signOut(t)
	if st := w.status(t, next); st != "queued" {
		t.Errorf("a run that was sent other words is %s, want it left alone", st)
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
	for what, run := range map[string]func(*testing.T, *handWorld) uuid.UUID{
		"it took the words": func(_ *testing.T, w *handWorld) uuid.UUID { return w.run },
		"it was handed them at work": func(t *testing.T, w *handWorld) uuid.UUID {
			t.Helper()
			busy := w.ledgerRun(t, "queued")
			w.post(t, w.run, 1, "Ledger, pay them.", "ledger")
			w.deliver(t)
			w.finish(t, w.run)
			return busy
		},
	} {
		for _, lost := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, signed out %v", what, lost), func(t *testing.T) {
				w := newHandWorld(t, "group", true)
				mac := w.lostMac(t)
				working := run(t, w)
				w.exec(t, `UPDATE runs SET status = 'running', worker = 'w1', heartbeat_at = now() WHERE id = $1`, working)
				if lost {
					mac.signOut(t)
				}
				to := "ledger"
				if working != w.run {
					to = "scout"
				}
				w.post(t, working, 2, "Your turn.", to)
				started := len(w.deliver(t))
				state, reason := w.handover(t, working, 2)
				if lost && (started != 0 || state != "refused" || !strings.Contains(reason, "signed out")) {
					t.Errorf("started %d, and the hand-over is %s (%s); want it refused for the device", started, state, reason)
				}
				if !lost && (started != 1 || state != "started") {
					t.Errorf("from a linked device it started %d, and is %s (%s); want one run", started, state, reason)
				}
			})
		}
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
	mac := w.lostMac(t)
	mac.answering(t, true, "while it works")
	w.post(t, w.run, 1, "Ledger, add them up.", "ledger")
	w.finish(t, w.run)
	mac.answering(t, true, "while the hand-over is on its way")
	handed := w.deliver(t)
	mac.answering(t, true, "while the other agent works")
	w.finish(t, handed[0])
	mac.answering(t, false, "once that is over")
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

// tells delivers one message to Scout in the group, said aloud, as often as it
// is sent.
func (w *handWorld) tells(t *testing.T, id, text string, chains gateway.ChainStopper) {
	t.Helper()
	w.tellsBot(t, w.scoutBot, w.scout, id, text, chains, "Scout")
}

// tellsBot delivers it to one bot, of all whose names it calls.
func (w *handWorld) tellsBot(t *testing.T, bot, agent uuid.UUID, id, text string, chains gateway.ChainStopper, called ...string) {
	t.Helper()
	in := gateway.NewInbox(inbox{w.store.Store}, &resumes{}, discardLogger()).StoppingChains(chains)
	if err := in.Deliver(t.Context(), gateway.Channel{ID: w.channel.ID, TeamID: w.team, BotID: &bot, AgentID: &agent}, []gateway.Delivery{{
		UserID: w.user,
		Inbound: gateway.Inbound{
			ExternalID: id, Author: gateway.Author{Ref: "u-1"}, Session: gateway.Session{Ref: "g-1", Kind: gateway.SessionGroup}, Text: text,
			Mentions: []gateway.Mention{{Handle: "@acme_bot", IsUs: true}},
		},
		Called: called,
	}}); err != nil {
		t.Fatal(err)
	}
}

// stop is one "Scout, stop" said in the group, and whether its newest chain is
// stopped after.
func (w *handWorld) stop(t *testing.T, chains gateway.ChainStopper) (stopped bool) {
	t.Helper()
	w.tells(t, "stop-1", "Scout, stop", chains)
	if err := w.raw.QueryRow(t.Context(), `SELECT stopped_at IS NOT NULL FROM chains WHERE session_id = $1 ORDER BY created_at DESC LIMIT 1`,
		w.session).Scan(&stopped); err != nil {
		t.Fatal(err)
	}
	return stopped
}

// chainAtWork is Scout having handed its work to Ledger, from someone who may
// stop it.
func (w *handWorld) chainAtWork(t *testing.T) {
	t.Helper()
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin') ON CONFLICT DO NOTHING`, w.team, w.user)
	w.post(t, w.run, 1, "Ledger, add them up.", "ledger")
	w.deliver(t)
}

// "stop" stops a chain. Sent again, there is none at work, and it must not be
// taken for something to work on.
func TestAStopSentAgainStartsNothing(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.chainAtWork(t)
	before := w.runCount(t)
	for range 2 {
		if !w.stop(t, w.store.Store) {
			t.Error("the chain is not stopped")
		}
		if n := w.runCount(t); n != before {
			t.Fatalf("%d runs after a stop, want the %d there were", n, before)
		}
	}
}

// Two agents told to stop are told one after the other. The first stops the
// chain, with the other's run in it, and the other must not begin a new one to
// ask what there is to stop. Told anything else, it does.
func TestOfTwoToldToStopTheSecondBeginsNothing(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.chainAtWork(t)
	before := w.runCount(t)
	both := func(id, text string) {
		t.Helper()
		w.tellsBot(t, w.scoutBot, w.scout, id, text, w.store.Store, "Scout", "Ledger")
		w.exec(t, `UPDATE runs SET status = 'cancelled', finished_at = now() WHERE cancel_requested_at IS NOT NULL AND finished_at IS NULL`)
		w.tellsBot(t, w.bot, w.agent, id, text, w.store.Store, "Scout", "Ledger")
	}
	both("stop-1", "Scout and Ledger, stop")
	if n := w.count(t, "chains WHERE stopped_at IS NOT NULL"); n != 1 {
		t.Errorf("%d chains stopped, want the one at work", n)
	}
	if n := w.runCount(t); n != before {
		t.Errorf("%d runs after the stop, want the %d there were", n, before)
	}
	both("m-2", "Scout and Ledger, what broke?")
	if n := w.runCount(t); n != before+2 {
		t.Errorf("%d runs after a question to both, want one more of each than %d", n, before)
	}
}

// chainWithout is a chain at work in the chat that Scout has no part in.
func (w *handWorld) chainWithout(t *testing.T) (run uuid.UUID) {
	t.Helper()
	run = w.ledgerRun(t, "queued")
	w.beginsAChain(t, run)
	return run
}

func (w *handWorld) beginsAChain(t *testing.T, run uuid.UUID) {
	t.Helper()
	chain := uuid.New()
	w.exec(t, `INSERT INTO chains (id, team_id, session_id, started_by_run, max_handovers, token_budget) VALUES ($1, $2, $3, $4, 5, 1000)`,
		chain, w.team, w.session, run)
	w.exec(t, `UPDATE runs SET chain_id = $2, chain_hop = 0 WHERE id = $1`, run, chain)
}

// Two agents are at work in one chat, each on something of its own, though Scout
// did a part of what Ledger is on. Told to stop, each stops what it is at work
// on, whichever of the two is told first.
func TestAStopIsForWhatTheOneItNamesIsAtWorkOn(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin') ON CONFLICT DO NOTHING`, w.team, w.user)
	ledgers := w.chainWithout(t)
	w.exec(t, `UPDATE runs SET chain_id = (SELECT chain_id FROM runs WHERE id = $2), chain_hop = 0, created_at = now() - interval '1 minute' WHERE id = $1`, w.run, ledgers)
	w.finish(t, w.run)
	w.scoutRun(t)
	runs := w.runCount(t)
	for _, c := range []struct {
		text          string
		called        []string
		steers, chain int
	}{
		{"Scout, stop", []string{"Scout"}, 1, 0},
		{"Ledger, stop", []string{"Ledger"}, 0, 1},
		{"Ledger and Scout, stop", []string{"Ledger", "Scout"}, 1, 1},
		{"Scout and Ledger, stop", []string{"Scout", "Ledger"}, 1, 1},
	} {
		for _, name := range c.called {
			bot, agent := w.scoutBot, w.scout
			if name == "Ledger" {
				bot, agent = w.bot, w.agent
			}
			w.tellsBot(t, bot, agent, c.text, c.text, w.store.Store, c.called...)
		}
		if n, steers, stopped := w.runCount(t), w.count(t, "agent_steers"), w.count(t, "chains WHERE stopped_at IS NOT NULL"); n != runs || steers != c.steers || stopped != c.chain {
			t.Errorf("%q: it began %d runs, steered %d and stopped %d chains; want none, %d and %d", c.text, n-runs, steers, stopped, c.steers, c.chain)
		}
		// As it was, for the next.
		w.exec(t, `DELETE FROM agent_steers`)
		w.exec(t, `UPDATE runs SET status = 'queued', finished_at = NULL, cancel_requested_at = NULL WHERE id = $1`, ledgers)
		w.exec(t, `UPDATE chains SET stopped_at = NULL, stopped_by = NULL`)
	}
}

// Any other message is answered once, though the chain it is about goes on.
func TestAMessageToAChainAtWorkIsHeardOnce(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.chainAtWork(t)
	w.tells(t, "m-1", "and the late fees", w.store.Store)
	if n := w.count(t, "agent_steers"); n != 1 {
		t.Fatalf("%d steers, want the message given to Scout's run", n)
	}
	if _, err := w.store.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: w.run}); err != nil { // it read it
		t.Fatal(err)
	}
	w.exec(t, `DELETE FROM agent_steers`)
	w.tells(t, "m-1", "and the late fees", w.store.Store)
	if n := w.count(t, "agent_steers"); n != 0 {
		t.Errorf("sent again, it was given to the run again")
	}
}

// ended is a brain that ended before it could ask a chain to stop.
type ended struct{}

func (ended) StopChainRuns(context.Context, uuid.UUID, *uuid.UUID, string) (db.ChainStop, error) {
	return db.ChainStop{}, context.Canceled
}

// The brain may end between taking a "stop" and asking the chain to. Whoever
// sent it sends it again, and it must stop the chain then: only noted as
// taken, it did nothing. It is that chain's stop, and none of one begun since.
func TestAStopThatDidNotGetThroughStopsTheChainWhenSentAgain(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.chainAtWork(t)
	before := w.runCount(t)
	if w.stop(t, ended{}) {
		t.Fatal("the chain is stopped by a brain that ended")
	}
	if !w.stop(t, w.store.Store) {
		t.Error("sent again, it stopped nothing")
	}
	if n := w.runCount(t); n != before {
		t.Errorf("%d runs after the stops, want the %d there were", n, before)
	}

	w.run = w.scoutRun(t)
	w.chainAtWork(t)
	if w.stop(t, w.store.Store) {
		t.Error("sent once more, it stopped a chain begun since")
	}
}

// So it does when another agent has begun something since: that is the newest
// chain of the chat, and not what the stop was for. A new stop is for that one,
// and so is the same one to the other agent, whose bot got it too.
func TestAStopSentAgainIsForTheChainItWasTakenFor(t *testing.T) {
	type told struct{ who, id, stopped string }
	for text, c := range map[string]struct {
		called []string
		then   [][]told
	}{
		"Scout, stop": {[]string{"Scout"}, [][]told{
			{{"Scout", "stop-1", "its own"}, {"Scout", "stop-1", "its own"}},
		}},
		"stop": {nil, [][]told{
			{{"Scout", "stop-1", "its own"}, {"Scout", "stop-1", "its own"}},
			{{"Scout", "stop-2", "the one since"}, {"Scout", "stop-1", "its own, the one since"}},
			{{"Ledger", "stop-1", "the one since"}, {"Scout", "stop-1", "its own, the one since"}},
		}},
	} {
		for _, then := range c.then {
			w := newHandWorld(t, "group", true)
			w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin') ON CONFLICT DO NOTHING`, w.team, w.user)
			w.beginsAChain(t, w.run)
			w.tellsBot(t, w.scoutBot, w.scout, "stop-1", text, ended{}, c.called...)
			since := w.chainWithout(t)
			for _, m := range then {
				bot, agent := w.scoutBot, w.scout
				if m.who == "Ledger" {
					bot, agent = w.bot, w.agent
				}
				w.tellsBot(t, bot, agent, m.id, text, w.store.Store, c.called...)
				var stopped string
				if err := w.raw.QueryRow(t.Context(), `
					SELECT coalesce(string_agg(CASE WHEN started_by_run = $1 THEN 'the one since' ELSE 'its own' END, ', ' ORDER BY created_at), 'none')
					FROM chains WHERE stopped_at IS NOT NULL`, since).Scan(&stopped); err != nil {
					t.Fatal(err)
				}
				if stopped != m.stopped {
					t.Errorf("%q, %s to %s: stopped are %s, want %s", text, m.id, m.who, stopped, m.stopped)
				}
			}
		}
	}
}

// Said to an agent with nothing at work, a "stop" stops nothing. The answer is
// lost, and it is sent again after they asked for something new: that goes on,
// with whoever it was handed to.
func TestAStopThatFoundNothingStopsNothingBegunSince(t *testing.T) {
	chain := func(t *testing.T, w *handWorld) {
		t.Helper()
		w.run = w.scoutRun(t)
		w.chainAtWork(t)
	}
	for what, begin := range map[string]func(t *testing.T, w *handWorld){
		"a run":   func(t *testing.T, w *handWorld) { t.Helper(); w.scoutRun(t) },
		"a chain": chain,
		"a chain it is done in": func(t *testing.T, w *handWorld) {
			t.Helper()
			chain(t, w)
			w.finish(t, w.run)
		},
		"a chain another began before": func(t *testing.T, w *handWorld) {
			t.Helper()
			chain(t, w)
			w.exec(t, `UPDATE runs SET created_at = now() - interval '1 hour' WHERE agent_id = $1`, w.agent)
		},
		"another agent's run": func(t *testing.T, w *handWorld) { t.Helper(); w.ledgerRun(t, "queued") },
	} {
		w := newHandWorld(t, "group", true)
		w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin') ON CONFLICT DO NOTHING`, w.team, w.user)
		w.finish(t, w.run) // what it did before is over
		before := w.runCount(t)
		w.tells(t, "stop-1", "Scout, stop", w.store.Store)
		if n := w.runCount(t); n != before {
			t.Fatalf("%s: %d runs after a stop that found nothing, want %d", what, n, before)
		}
		begin(t, w)
		runs := w.runCount(t)
		w.tells(t, "stop-1", "Scout, stop", w.store.Store)
		if n, steers, stopped := w.runCount(t), w.count(t, "agent_steers"), w.count(t, "chains WHERE stopped_at IS NOT NULL"); n != runs || steers != 0 || stopped != 0 {
			t.Errorf("%s: sent again it made %d runs, %d steers and stopped %d chains; want nothing done", what, n-runs, steers, stopped)
		}
	}
}

// Two are told to stop, and the brain fails between them. Sent again, the
// second is stopped too: it was at work when it was said, and what it handed on
// since is the same work.
func TestAStopThatOneOfTwoNeverHeardStopsItWhenSentAgain(t *testing.T) {
	for what, c := range map[string]struct {
		since         func(t *testing.T, w *handWorld)
		steers, chain int
	}{
		"still at work":         {func(*testing.T, *handWorld) {}, 1, 0},
		"it handed the work on": {func(t *testing.T, w *handWorld) { t.Helper(); w.chainAtWork(t); w.finish(t, w.run) }, 0, 1},
		"a hand-over on its way": {func(t *testing.T, w *handWorld) {
			t.Helper()
			w.post(t, w.run, 1, "Ledger, add them up.", "ledger")
			w.finish(t, w.run)
		}, 0, 1},
		"it finished, and no more": {func(t *testing.T, w *handWorld) { t.Helper(); w.finish(t, w.run) }, 0, 0},
		"another chain began":      {func(t *testing.T, w *handWorld) { t.Helper(); w.chainWithout(t) }, 1, 0},
	} {
		w := newHandWorld(t, "group", true)
		w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin') ON CONFLICT DO NOTHING`, w.team, w.user)
		// Ledger, with nothing at work, heard it. Scout, at work, did not.
		w.tellsBot(t, w.bot, w.agent, "stop-1", "Ledger and Scout, stop", w.store.Store, "Ledger", "Scout")
		if n := w.count(t, "message_asks"); n != 0 {
			t.Fatalf("%s: it asked %d, want nobody", what, n)
		}
		c.since(t, w)
		w.tellsBot(t, w.scoutBot, w.scout, "stop-1", "Ledger and Scout, stop", w.store.Store, "Ledger", "Scout")
		if steers, stopped := w.count(t, "agent_steers"), w.count(t, "chains WHERE stopped_at IS NOT NULL"); steers != c.steers || stopped != c.chain {
			t.Errorf("%s: %d steers and %d chains stopped, want %d and %d", what, steers, stopped, c.steers, c.chain)
		}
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

// A yes to what an agent proposed is taken at once, also while that agent works. The app shows the answer as
// any other, though no run made it, and the agent reads what came of it the next time it is asked.
func TestAYesAtAComputerIsTakenWhileItsAgentWorks(t *testing.T) {
	llm := newScriptedLLM(t)
	busy, working := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var last atomic.Value // the last request that asks whether it is on
	llm.script = func(request string, results int) (content, tool, args string) {
		switch {
		case strings.Contains(request, "Is it on?"):
			last.Store(request)
			return "It is.", "", ""
		case strings.Contains(request, "Write the report"):
			once.Do(func() { close(working) })
			<-busy
			return "The report is done.", "", ""
		case results == 0:
			return "", "schedule", `{"action":"create","name":"summary","objective":"Summarise.","every":"1h"}`
		}
		return "Reply yes and the code.", "", ""
	}
	m := linkMac(t, newBrain(t, llm))
	if _, err := m.raw.Exec(t.Context(), `UPDATE agents SET schedule = true WHERE team_id = $1 AND name = 'triage'`, m.team); err != nil {
		t.Fatal(err)
	}
	startWorker(t)

	m.hear(t, "/device/say", said("k-1", "Summarise each hour."), 60*time.Second)
	var code string
	if err := m.raw.QueryRow(t.Context(), `SELECT yes_code FROM schedules WHERE team_id = $1 AND name = 'summary' AND status = 'proposed'`, m.team).Scan(&code); err != nil {
		t.Fatalf("what it proposed: %v", err)
	}

	report := make(chan struct{})
	go func() {
		defer close(report)
		resp := m.as(t, m.key, http.MethodPost, "/device/say", said("k-2", "Write the report."))
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	free := sync.OnceFunc(func() { close(busy); <-report })
	defer free()
	select {
	case <-working:
	case <-time.After(60 * time.Second):
		t.Fatal("it never began on the report")
	}

	// Read up to the end of that answer: the chat goes on with the report.
	resp := m.as(t, m.key, http.MethodPost, "/device/say", said("k-3", "yes "+code))
	stop := time.AfterFunc(20*time.Second, func() { _ = resp.Body.Close() })
	var done stream.RunFinished
	over, begun := "", map[string]string{} // the agent of each
	for r := stream.NewReader(resp.Body); done.Output == ""; {
		env, err := r.Next()
		if err != nil {
			t.Fatalf("no answer to the yes while it works: %v", err)
		}
		if b, ok := env.Event.(stream.RunStarted); ok {
			begun[env.RunID] = b.Agent
		}
		done, _ = env.Event.(stream.RunFinished)
		over = env.RunID
	}
	stop.Stop()
	_ = resp.Body.Close()
	if begun[over] == "" {
		t.Errorf("run %s is over and was never said to begin, so that nobody shows it: %v", over, begun)
	}
	if done.Status != stream.StatusSucceeded || !strings.HasPrefix(done.Output, "“summary” is on. Next: ") {
		t.Errorf("the yes is answered with %+v", done)
	}
	if n := m.count(t, `SELECT count(*) FROM schedules WHERE name = 'summary' AND status = 'active'`); n != 1 {
		t.Error("the schedule is not on")
	}
	if n := m.count(t, `SELECT count(*) FROM runs WHERE status = 'running'`); n != 1 {
		t.Errorf("%d runs are at work, want the one on the report", n)
	}
	free()

	m.hear(t, "/device/say", said("k-4", "Is it on?"), 60*time.Second)
	if request, _ := last.Load().(string); !strings.Contains(request, "yes "+code) || !strings.Contains(request, "is on. Next: ") {
		t.Errorf("its agent does not read what came of the yes: %.3000s", request)
	}
	if n := m.count(t, `SELECT count(*) FROM runs WHERE started_at IS NULL AND status = 'succeeded'`); n != 1 {
		t.Errorf("%d runs stand for a yes, want one", n)
	}
}
