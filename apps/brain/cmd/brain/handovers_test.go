package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// handWorld is a Telegram group with two agents' bots in it, Scout's and
// Ledger's, and a run of Scout's answering a person there, against
// Postgres: what an agent handing work to another meets.
type handWorld struct {
	*runWorld
	channel  db.Channel
	scout    uuid.UUID // Scout's agent; w.agent is Ledger
	scoutBot uuid.UUID
	bot      uuid.UUID // Ledger's bot
	session  uuid.UUID
	run      uuid.UUID
	reg      gateway.Registry
	decider  *gateway.HandoverDecider
}

func newHandWorld(t *testing.T, kind string, ledgerInChat bool, opts ...store.Option) *handWorld {
	t.Helper()
	w := &handWorld{runWorld: newRunWorld(t, opts...)}
	reg, err := newRegistry()
	if err != nil {
		t.Fatal(err)
	}
	w.reg = reg
	w.decider = gateway.NewHandoverDecider(discardLogger(), decideStore{w.store.Store}, reg, notThere{})
	if _, err := w.raw.Exec(t.Context(), `UPDATE agents SET name = 'ledger' WHERE id = $1`, w.agent); err != nil {
		t.Fatal(err)
	}
	if err := w.raw.QueryRow(t.Context(), `
		INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'scout', 'test/model', 1024, 'react', 5) RETURNING id`, w.team).Scan(&w.scout); err != nil {
		t.Fatal(err)
	}
	if w.channel, err = w.store.CreateChannel(t.Context(), db.CreateChannelParams{
		TeamID: w.team, Provider: "telegram", Name: "Acme finance",
	}); err != nil {
		t.Fatal(err)
	}
	scoutRef, ledgerRef := "acme_scout_bot", "acme_ledger_bot"
	scoutBot, err := w.store.CreateBot(t.Context(), db.CreateBotParams{
		ID: w.channel.ID, TeamID: w.team, ChannelID: w.channel.ID, AgentID: &w.scout, Name: "scout", BotRef: &scoutRef,
	})
	if err != nil {
		t.Fatal(err)
	}
	w.scoutBot = scoutBot.ID
	ledgerBot, err := w.store.CreateBot(t.Context(), db.CreateBotParams{
		ID: uuid.New(), TeamID: w.team, ChannelID: w.channel.ID, AgentID: &w.agent, Name: "ledger", BotRef: &ledgerRef,
	})
	if err != nil {
		t.Fatal(err)
	}
	w.bot = ledgerBot.ID
	if err := w.raw.QueryRow(t.Context(), `
		INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, 'g-1', $3) RETURNING id`,
		w.team, w.channel.ID, kind).Scan(&w.session); err != nil {
		t.Fatal(err)
	}
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO session_bots (session_id, bot_id) VALUES ($1, $2)`, w.session, w.scoutBot); err != nil {
		t.Fatal(err)
	}
	if ledgerInChat {
		if _, err := w.raw.Exec(t.Context(), `INSERT INTO session_bots (session_id, bot_id) VALUES ($1, $2)`, w.session, w.bot); err != nil {
			t.Fatal(err)
		}
	}
	w.run = w.scoutRun(t)
	return w
}

// notThere is a platform that says no bot asked about is in the chat.
type notThere struct{}

func (notThere) InChat(context.Context, gateway.ChannelBot, string) (bool, error) {
	return false, nil
}

// scoutRun is a top-level run of Scout's at work in the conversation,
// queued: one running is held by a worker.
func (w *handWorld) scoutRun(t *testing.T) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := w.raw.Exec(t.Context(), `
		INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, input, hub, reply_to_channel,
		                  user_id, status, transcript, bot_id)
		VALUES ($1, $2, $3, $1, $4, 'scout', 'find the unpaid invoices', false, true, $5, 'queued',
		        agent_transcript($3, $4, false, false), $6)`,
		id, w.team, w.session, w.scout, w.user, w.scoutBot); err != nil {
		t.Fatal(err)
	}
	return id
}

// ledgerRun is a run of Ledger's in the conversation, on something else: at
// work (queued), or parked until its delegates report (waiting).
func (w *handWorld) ledgerRun(t *testing.T, status string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	w.exec(t, `
		INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, input, hub, reply_to_channel,
		                  user_id, status, waiting_since, waiting_for, transcript, bot_id)
		VALUES ($1, $2, $3, $1, $4, 'ledger', 'reconcile', false, true, $5, $6,
		        CASE WHEN $6 = 'waiting' THEN now() END, CASE WHEN $6 = 'waiting' THEN 'delegates' END,
		        agent_transcript($3, $4, false, false), $7)`,
		id, w.team, w.session, w.agent, w.user, status, w.bot)
	return id
}

// finish ends a run as its worker does, and says the run that carries on with
// what it never read, uuid.Nil for none.
func (w *handWorld) finish(t *testing.T, run uuid.UUID) uuid.UUID {
	t.Helper()
	w.exec(t, `UPDATE runs SET status = 'running', worker = 'w1', heartbeat_at = now(), waiting_since = NULL, waiting_for = NULL WHERE id = $1`, run)
	output := "done"
	n, next, err := w.store.FinishRunWithEvent(t.Context(),
		db.FinishRunParams{ID: run, Worker: "w1", Status: "succeeded", Output: &output},
		db.AppendRunEventParams{RunID: run, Kind: "finished", Payload: []byte(`{}`), Worker: "w1"})
	if err != nil || n != 1 {
		t.Fatalf("FinishRunWithEvent(%s) = %d, %v; want the run ended", run, n, err)
	}
	return next
}

// post hands text over to names from run's said event seq, as reply does.
func (w *handWorld) post(t *testing.T, run uuid.UUID, seq int32, text string, names ...string) gateway.HandoverDecision {
	t.Helper()
	h, err := w.decider.DecideHandovers(t.Context(), run, seq, text, names)
	if err != nil {
		t.Fatalf("DecideHandovers: %v", err)
	}
	return h
}

func (w *handWorld) deliver(t *testing.T) []uuid.UUID {
	t.Helper()
	return w.drain(t).ids
}

// drain delivers what is pending once, and says what it started and woke.
func (w *handWorld) drain(t *testing.T) *started {
	t.Helper()
	runs := &started{}
	h := gateway.NewHandovers(handoverStore{w.store.Store}, runs, discardLogger())
	if _, err := h.Drain(t.Context()); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	return runs
}

// handover is the state and reason of the hand-over a post made to agent.
func (w *handWorld) handover(t *testing.T, from uuid.UUID, seq int32) (state, reason string) {
	t.Helper()
	if err := w.raw.QueryRow(t.Context(), `SELECT state, coalesce(reason, '') FROM handovers WHERE from_run_id = $1 AND event_seq = $2`,
		from, seq).Scan(&state, &reason); err != nil {
		t.Fatalf("read the hand-over of %s at %d: %v", from, seq, err)
	}
	return state, reason
}

// tieHigh and tieLow are ids for runs begun at one time, written high
// first, so only an order that breaks ties by id picks tieLow.
var (
	tieHigh = uuid.MustParse("ffffffff-0000-4000-8000-000000000000")
	tieLow  = uuid.MustParse("00000000-0000-4000-8000-000000000001")
)

// stopSeenWithin is how long a test watches for a stop's ask to be in
// flight before it gives up.
const stopSeenWithin = 10 * time.Second

// newlyAsked is a runs trigger's test for an update that asks a run to stop.
const newlyAsked = `NEW.cancel_requested_at IS NOT NULL AND OLD.cancel_requested_at IS NULL`

// refuseCancels makes asking runs to stop fail, only those given when any
// are, until the returned func lifts it.
func (w *handWorld) refuseCancels(t *testing.T, only ...uuid.UUID) (lift func()) {
	t.Helper()
	which := ""
	if len(only) > 0 {
		ids := make([]string, len(only))
		for i, id := range only {
			ids[i] = "'" + id.String() + "'"
		}
		which = " AND NEW.id IN (" + strings.Join(ids, ", ") + ")"
	}
	w.exec(t, `CREATE OR REPLACE FUNCTION refuse_cancel() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF `+newlyAsked+which+`
		THEN RAISE EXCEPTION 'no cancel'; END IF; RETURN NEW; END $$`)
	w.exec(t, `CREATE OR REPLACE TRIGGER refuse_cancel BEFORE UPDATE ON runs FOR EACH ROW EXECUTE FUNCTION refuse_cancel()`)
	return func() { w.exec(t, `DROP TRIGGER refuse_cancel ON runs`) }
}

// refuseChainLines makes writing chain lines fail until the returned func
// lifts it.
func (w *handWorld) refuseChainLines(t *testing.T) (lift func()) {
	t.Helper()
	w.exec(t, `CREATE OR REPLACE FUNCTION refuse_chain_lines() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.kind = 'chain' THEN RAISE EXCEPTION 'no lines'; END IF; RETURN NEW; END $$`)
	w.exec(t, `CREATE OR REPLACE TRIGGER refuse_chain_lines BEFORE INSERT ON replies FOR EACH ROW EXECUTE FUNCTION refuse_chain_lines()`)
	return func() { w.exec(t, `DROP TRIGGER refuse_chain_lines ON replies`) }
}

// slowCancels makes each ask of a run to stop take d first.
func (w *handWorld) slowCancels(t *testing.T, d time.Duration) {
	t.Helper()
	w.exec(t, fmt.Sprintf(`CREATE OR REPLACE FUNCTION slow_cancel() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF %s THEN PERFORM pg_sleep(%f); END IF; RETURN NEW; END $$`, newlyAsked, d.Seconds()))
	w.exec(t, `CREATE OR REPLACE TRIGGER slow_cancel BEFORE UPDATE ON runs FOR EACH ROW EXECUTE FUNCTION slow_cancel()`)
}

func (w *handWorld) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := w.raw.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

type started struct{ ids, resumed []uuid.UUID }

func (s *started) Enqueue(_ context.Context, id uuid.UUID) error {
	s.ids = append(s.ids, id)
	return nil
}

func (s *started) Resume(_ context.Context, id uuid.UUID, _ int32) error {
	s.resumed = append(s.resumed, id)
	return nil
}

// A tag in a group where the agent's bot is hands it over: a run of
// Ledger's starts in the same conversation, as its bot, in the chain one hop
// on, given the post; the text names Ledger as the channel writes it.
func TestATagInAGroupHandsTheWorkOver(t *testing.T) {
	w := newHandWorld(t, "group", true)

	h := w.post(t, w.run, 3, "Found 4. @ledger please send the reminders.", "ledger")
	if len(h.Outcomes) != 1 || h.Outcomes[0].State != gateway.OutcomePending || h.Outcomes[0].Hop != 1 || h.Outcomes[0].Limit != db.DefaultMaxHandovers {
		t.Fatalf("handed = %+v, want ledger handed over, hop 1 of %d", h.Outcomes, db.DefaultMaxHandovers)
	}
	if !strings.Contains(h.Text, "@acme_ledger_bot") {
		t.Errorf("text = %q, want Ledger written as its Telegram bot", h.Text)
	}

	ids := w.deliver(t)
	if len(ids) != 1 {
		t.Fatalf("runs started = %v, want one", ids)
	}
	var agent, input string
	var bot, chain *uuid.UUID
	var hop *int32
	var session uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `SELECT agent_name, input, bot_id, chain_id, chain_hop, session_id FROM runs WHERE id = $1`,
		ids[0]).Scan(&agent, &input, &bot, &chain, &hop, &session); err != nil {
		t.Fatal(err)
	}
	if agent != "ledger" || session != w.session || bot == nil || *bot != w.bot || hop == nil || *hop != 1 || chain == nil {
		t.Errorf("run = %s in %s via %v, chain %v hop %v; want ledger's, in this chat, through its bot, hop 1", agent, session, bot, chain, hop)
	}
	if !strings.HasPrefix(input, "scout handed this to you:") || !strings.Contains(input, "send the reminders") {
		t.Errorf("input = %q, want the post, said to be Scout's", input)
	}

	// The same post handed again (a write retried) is one hand-over.
	w.post(t, w.run, 3, "Found 4. @ledger please send the reminders.", "ledger")
	if again := w.deliver(t); len(again) != 0 {
		t.Errorf("a post handed twice started %v more", again)
	}
}

// mentionOnly posts a tag of names from run and requires it be a mention
// whose reason holds want, starting nothing.
func (w *handWorld) mentionOnly(t *testing.T, run uuid.UUID, want string, names ...string) {
	t.Helper()
	h := w.post(t, run, 2, "@ledger take it", names...)
	if len(h.Outcomes) != 1 || h.Outcomes[0].State != gateway.OutcomeMentioned || !strings.Contains(h.Outcomes[0].Reason, want) {
		t.Fatalf("handed = %+v, want a mention saying %q", h.Outcomes, want)
	}
	if ids := w.deliver(t); len(ids) != 0 {
		t.Errorf("a mention started %v", ids)
	}
}

// A tag the channel or the team will not hand over is a mention with why,
// and starts nothing: a direct chat (one bot's alone), a group the agent's
// bot has had no message of, a name that is no agent, the agent itself, a
// team that turned hand-overs off, the built-in orchestrator (no agent could
// hand it back), and a delegate (it speaks under its parent's name).
func TestATagThatCannotBeHandedOverIsAMention(t *testing.T) {
	for _, c := range []struct {
		name, kind string
		inChat     bool
		setup      func(t *testing.T, w *handWorld) uuid.UUID
		to, want   string
	}{
		{name: "a direct chat", kind: "direct", inChat: true, to: "ledger", want: "direct chat"},
		{name: "a bot not in the chat", kind: "group", to: "ledger", want: "not in this chat"},
		{name: "no agent", kind: "group", inChat: true, to: "billing", want: `"billing" is not an agent`},
		{name: "itself", kind: "group", inChat: true, to: "scout", want: "does not hand work to itself"},
		{
			name: "hand-overs off", kind: "group", inChat: true, to: "ledger", want: "off for this team",
			setup: func(t *testing.T, w *handWorld) uuid.UUID {
				w.exec(t, `INSERT INTO team_settings (team_id, handovers) VALUES ($1, false)`, w.team)
				return w.run
			},
		},
		{
			name: "the orchestrator", kind: "group", inChat: true, to: "ledger", want: "you are no agent of this team: delegate",
			setup: func(t *testing.T, w *handWorld) uuid.UUID {
				w.exec(t, `UPDATE runs SET agent_id = NULL, agent_name = 'orchestrator', hub = true WHERE id = $1`, w.run)
				return w.run
			},
		},
		{
			name: "a delegate", kind: "group", inChat: true, to: "ledger", want: "only the agent answering",
			setup: func(t *testing.T, w *handWorld) uuid.UUID {
				child := uuid.New()
				w.exec(t, `
					INSERT INTO runs (id, team_id, session_id, root_run_id, parent_run_id, parent_tool_call, depth, agent_id,
					                  agent_name, input, hub, reply_to_channel, status)
					VALUES ($1, $2, $3, $4, $4, 'call-1', 1, $5, 'helper', 'x', false, false, 'queued')`,
					child, w.team, w.session, w.run, w.scout)
				return child
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newHandWorld(t, c.kind, c.inChat)
			run := w.run
			if c.setup != nil {
				run = c.setup(t, w)
			}
			w.mentionOnly(t, run, c.want, c.to)
		})
	}
}

// A chain keeps to the team's limit: past it the tag is a mention, and the
// chat is told once.
func TestAChainStopsAtItsLimit(t *testing.T) {
	w := newHandWorld(t, "group", true)
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO team_settings (team_id, max_handovers) VALUES ($1, 1)`, w.team); err != nil {
		t.Fatal(err)
	}
	if h := w.post(t, w.run, 2, "@ledger one", "ledger"); h.Outcomes[0].State != gateway.OutcomePending {
		t.Fatalf("the first = %+v, want handed over", h.Outcomes)
	}
	h := w.post(t, w.run, 3, "@ledger two", "ledger")
	if h.Outcomes[0].State != gateway.OutcomeMentioned || !strings.Contains(h.Outcomes[0].Reason, "its 1 hand-over") {
		t.Fatalf("past the limit = %+v, want a mention for the limit", h.Outcomes)
	}
	if !strings.HasPrefix(h.Stopped, "Stopped after 1 hand-over, so ledger was not asked.") {
		t.Errorf("stopped line = %q", h.Stopped)
	}
	// Said once a chain: a later post past the limit says nothing more.
	if again := w.post(t, w.run, 4, "@ledger three", "ledger"); again.Stopped != "" || again.Outcomes[0].State != gateway.OutcomeMentioned {
		t.Errorf("a second post past the limit = %+v, want a mention and no second line", again)
	}
	if n := w.count(t, "replies WHERE kind = 'chain'"); n != 1 {
		t.Errorf("%d chain lines, want 1", n)
	}
}

// A stop ends every run of the chain at work and refuses what it still had
// to hand over.
func TestStoppingAChainEndsItsRuns(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger take it", "ledger")
	stop, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
	chain, ended := stop.Chain, stop.Asked
	if err != nil {
		t.Fatalf("StopRunChain: %v", err)
	}
	if chain.StoppedAt == nil || len(ended) != 1 || ended[0] != w.run {
		t.Errorf("stopped %+v, ended %v; want the chain stopped and Scout's run ended", chain, ended)
	}
	var state string
	if err := w.raw.QueryRow(t.Context(), `SELECT state FROM handovers WHERE chain_id = $1`, chain.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "refused" {
		t.Errorf("the pending hand-over is %s, want refused", state)
	}
	if ids := w.deliver(t); len(ids) != 0 {
		t.Errorf("a stopped chain started %v", ids)
	}
	if _, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya"); !errors.Is(err, db.ErrChainIdle) {
		t.Errorf("stopping it again = %v, want nothing left running", err)
	}
	// A tag in the stopped chain is a mention.
	if h := w.post(t, w.run, 3, "@ledger again", "ledger"); h.Outcomes[0].State != gateway.OutcomeMentioned ||
		!strings.Contains(h.Outcomes[0].Reason, "was stopped") {
		t.Errorf("a tag in a stopped chain = %+v, want a mention", h.Outcomes)
	}
}

// Deciding a post's hand-overs, delivering one and stopping a chain each
// hold the conversation first, so none of them acts on a chain another is
// changing: each waits while the conversation is held, and goes on once it
// is let go. Held FOR NO KEY UPDATE, which a foreign key's check passes, so
// only the conversation's own lock (FOR UPDATE) waits on it.
func TestDecidingDeliveringAndStoppingHoldTheConversation(t *testing.T) {
	for _, c := range []struct {
		name  string
		act   func(t *testing.T, w *handWorld) error
		moved string // true once the act has written, read as it is held
	}{
		{"deciding", func(t *testing.T, w *handWorld) error {
			_, err := w.decider.DecideHandovers(t.Context(), w.run, 3, "@ledger two", []string{"ledger"})
			return err
		}, `SELECT EXISTS (SELECT 1 FROM handovers WHERE event_seq = 3)`},
		{"delivering", func(t *testing.T, w *handWorld) error {
			_, err := gateway.NewHandovers(handoverStore{w.store.Store}, &started{}, discardLogger()).Drain(t.Context())
			return err
		}, `SELECT EXISTS (SELECT 1 FROM handovers WHERE state <> 'pending')`},
		{"stopping", func(t *testing.T, w *handWorld) error {
			_, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
			return err
		}, `SELECT EXISTS (SELECT 1 FROM chains WHERE stopped_at IS NOT NULL)`},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newHandWorld(t, "group", true)
			w.post(t, w.run, 2, "@ledger one", "ledger")
			tx, err := w.raw.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
			if _, err := tx.Exec(t.Context(), `SELECT id FROM sessions WHERE id = $1 FOR NO KEY UPDATE`, w.session); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- c.act(t, w) }()
			select {
			case err := <-done:
				t.Fatalf("%s went on while the conversation was held (%v)", c.name, err)
			case <-time.After(500 * time.Millisecond):
			}
			var moved bool
			if err := tx.QueryRow(t.Context(), c.moved).Scan(&moved); err != nil {
				t.Fatal(err)
			}
			if moved {
				t.Errorf("%s wrote while the conversation was held", c.name)
			}
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("%s: %v", c.name, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("%s did not go on once the conversation was let go", c.name)
			}
		})
	}
}

// A hand-over written into a chain just after a stop (its post read the
// chain before the stop committed) is refused when delivered, not started.
func TestAHandoverLeftInAStoppedChainIsRefused(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	var chain uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `SELECT chain_id FROM handovers LIMIT 1`).Scan(&chain); err != nil {
		t.Fatal(err)
	}
	if _, err := w.raw.Exec(t.Context(), `UPDATE chains SET stopped_at = now() WHERE id = $1`, chain); err != nil {
		t.Fatal(err)
	}
	if ids := w.deliver(t); len(ids) != 0 {
		t.Errorf("a stopped chain's hand-over started %v", ids)
	}
	var state, reason string
	if err := w.raw.QueryRow(t.Context(), `SELECT state, coalesce(reason, '') FROM handovers WHERE chain_id = $1`, chain).Scan(&state, &reason); err != nil {
		t.Fatal(err)
	}
	if state != "refused" || reason != "the chain was stopped" {
		t.Errorf("the hand-over is %s (%q), want refused for the stop", state, reason)
	}
}

// A message from one of the channel's own bots is never stored: it is the
// brain's own post, come back through another bot's hook.
func TestAnEchoOfOurOwnBotIsNotStored(t *testing.T) {
	w := newHandWorld(t, "group", true)
	ours, err := w.store.IsChannelBot(t.Context(), db.IsChannelBotParams{ChannelID: w.channel.ID, Ref: "acme_scout_bot"})
	if err != nil || !ours {
		t.Fatalf("IsChannelBot(scout) = %v, %v; want ours", ours, err)
	}
	other, err := w.store.IsChannelBot(t.Context(), db.IsChannelBotParams{ChannelID: w.channel.ID, Ref: "someone_elses_bot"})
	if err != nil || other {
		t.Errorf("IsChannelBot(another) = %v, %v; want not ours", other, err)
	}
}

// A post hands to three agents at most, each once: the rest are mentioned
// and the agent is told why, a repeat is dropped, and each name is decided
// on its own.
func TestAPostsNamesAreEachDecidedThreeAtMost(t *testing.T) {
	w := newHandWorld(t, "group", true)
	h := w.post(t, w.run, 2, "over to you", "ledger", "billing", "@Scout", "fourth", "LEDGER", "  ")
	want := []struct{ to, state, why string }{
		{"ledger", gateway.OutcomePending, ""},
		{"billing", gateway.OutcomeMentioned, "not an agent"},
		{"scout", gateway.OutcomeMentioned, "itself"},
		{"fourth", gateway.OutcomeMentioned, "calls on 3 at most"},
		{"(no name)", gateway.OutcomeMentioned, "was empty"},
	}
	if len(h.Outcomes) != len(want) {
		t.Fatalf("outcomes = %+v, want %d", h.Outcomes, len(want))
	}
	for i, x := range want {
		got := h.Outcomes[i]
		if got.To != x.to || got.State != x.state || !strings.Contains(got.Reason, x.why) {
			t.Errorf("outcome %d = %+v, want %s %s (%q)", i, got, x.to, x.state, x.why)
		}
	}
}

// A chain shares its first run's budget: a run handed over starts with what
// is left, and a chain with nothing left hands nothing over.
func TestAChainsBudgetCarriesOverAndRunsOut(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `UPDATE runs SET token_budget = 1000, input_tokens = 300 WHERE id = $1`, w.run)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	ids := w.deliver(t)
	if len(ids) != 1 {
		t.Fatalf("started %v, want one run", ids)
	}
	var budget int64
	if err := w.raw.QueryRow(t.Context(), `SELECT token_budget FROM runs WHERE id = $1`, ids[0]).Scan(&budget); err != nil {
		t.Fatal(err)
	}
	if budget != 700 {
		t.Errorf("the handed run's budget = %d, want the 700 the chain has left", budget)
	}

	// Handed over while the chain had room, but spent by the time it is
	// delivered: refused, not started on nothing.
	w.post(t, w.run, 3, "@ledger two", "ledger")
	w.exec(t, `UPDATE runs SET input_tokens = 700 WHERE id = $1`, ids[0])
	if more := w.deliver(t); len(more) != 0 {
		t.Errorf("a spent chain started %v", more)
	}
	if state, reason := w.handover(t, w.run, 3); state != "refused" || !strings.Contains(reason, "budget is spent") {
		t.Errorf("the hand-over is %s (%q), want refused for the budget", state, reason)
	}
	// The tagger was told it handed over: the chat is told it did not.
	var told string
	if err := w.raw.QueryRow(t.Context(), `SELECT text FROM replies WHERE kind = 'chain' AND text LIKE '%not taken up%'`).Scan(&told); err != nil {
		t.Fatalf("the chat was not told the hand-over was refused: %v", err)
	}
	if !strings.HasPrefix(told, "scout's hand-over was not taken up: the chain's budget is spent.") {
		t.Errorf("the chat is told %q", told)
	}

	h := w.post(t, w.run, 4, "@ledger three", "ledger")
	if h.Outcomes[0].State != gateway.OutcomeMentioned || !strings.Contains(h.Outcomes[0].Reason, "budget is spent") {
		t.Errorf("a spent chain = %+v, want a mention for the budget", h.Outcomes)
	}
}

// In a team that set no limit, an agent hands parts to three others in one post
// and is handed each back: the last too, which starts or steers it.
func TestAnAgentIsHandedBackWhatItGaveThreeOthers(t *testing.T) {
	w := newHandWorld(t, "group", true)
	for _, name := range []string{"courier", "clerk"} {
		w.exec(t, `INSERT INTO session_bots (session_id, bot_id) SELECT $1, id FROM bots WHERE agent_id = $2`,
			w.session, w.addAgent(t, w.team, name, true))
	}
	w.post(t, w.run, 2, "@ledger @courier @clerk each a part, then back to me", "ledger", "courier", "clerk")
	helpers := w.deliver(t)
	if len(helpers) != 3 {
		t.Fatalf("started %v, want a run for each of three", helpers)
	}
	w.finish(t, w.run)

	for i, run := range helpers {
		back := w.post(t, run, 2, "@scout here is mine", "scout").Outcomes
		if len(back) != 1 || back[0].State != gateway.OutcomePending || back[0].Hop != int32(4+i) || back[0].Limit != db.DefaultMaxHandovers {
			t.Fatalf("handed back by the %d. = %+v, want hand-over %d of %d", i+1, back, 4+i, db.DefaultMaxHandovers)
		}
	}
	if again := w.deliver(t); len(again) != 1 {
		t.Errorf("handed back started %v, want one run of scout's", again)
	}
	for i, want := range []string{"started", "steered", "steered"} {
		if state, reason := w.handover(t, helpers[i], 2); state != want {
			t.Errorf("handed back by the %d. is %s (%s), want %s", i+1, state, reason, want)
		}
	}
}

// Two runs of one chain handing over at once never both take its last
// hand-over: each post holds the conversation while it decides.
func TestTwoRunsOfAChainNeverBothTakeItsLastHandover(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `INSERT INTO team_settings (team_id, max_handovers) VALUES ($1, 2)`, w.team)
	w.exec(t, `INSERT INTO session_bots (session_id, bot_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, w.session, w.scoutBot)
	for round := range 6 {
		scout := w.run
		if round > 0 {
			w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE session_id = $1 AND status <> 'succeeded'`, w.session)
			scout = w.scoutRun(t)
		}
		w.post(t, scout, 2, "@ledger one", "ledger")
		ids := w.deliver(t)
		if len(ids) != 1 {
			t.Fatalf("round %d: started %v, want ledger's run", round, ids)
		}
		ledger := ids[0]
		var wg sync.WaitGroup
		gate := make(chan struct{})
		errs := make([]error, 2)
		for i, tag := range []struct {
			run uuid.UUID
			to  string
		}{{scout, "ledger"}, {ledger, "scout"}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				_, errs[i] = w.decider.DecideHandovers(t.Context(), tag.run, 5, "@"+tag.to+" more", []string{tag.to})
			}()
		}
		close(gate)
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatalf("round %d: DecideHandovers: %v", round, err)
			}
		}
		var made int
		if err := w.raw.QueryRow(t.Context(), `
			SELECT count(*) FROM handovers h JOIN runs r ON r.id = $1
			WHERE h.chain_id = r.chain_id AND h.state <> 'refused'`, scout).Scan(&made); err != nil {
			t.Fatal(err)
		}
		if made != 2 {
			t.Fatalf("round %d: the chain made %d hand-overs, want its limit of 2", round, made)
		}
	}
}

// Handed to an agent already at work in the chat, the post steers its run;
// handed to one parked waiting on its delegates, it wakes it. Neither starts
// a second run.
func TestAHandoverToAnAgentAtWorkSteersOrWakesIt(t *testing.T) {
	for _, c := range []struct {
		name, status, state string
	}{
		{"at work", "queued", "steered"},
		{"parked", "waiting", "woken"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newHandWorld(t, "group", true)
			ledger := w.ledgerRun(t, c.status)
			w.post(t, w.run, 2, "@ledger take it", "ledger")
			got := w.drain(t)
			if len(got.ids) != 0 {
				t.Errorf("started %v, want ledger's run at work handed it", got.ids)
			}
			if state, _ := w.handover(t, w.run, 2); state != c.state {
				t.Errorf("the hand-over is %s, want %s", state, c.state)
			}
			if got := w.handed(t, w.chains(t)); len(got) != 1 || got[0].State != c.state || got[0].RunID == nil || *got[0].RunID != ledger {
				t.Errorf("read as %+v, want it to name the run it joined", got)
			}
			if n := w.count(t, "agent_steers"); n != 1 {
				t.Errorf("%d steers, want the post given to ledger's run", n)
			}
			// Both run on: only ledger's now reads another agent's words.
			for run, want := range map[uuid.UUID]bool{ledger: true, w.run: false} {
				if handed, err := w.store.RunWasHandedTo(t.Context(), run); err != nil || handed != want {
					t.Errorf("run %s was handed to: %t, %v; want %t", run, handed, err, want)
				}
			}
			if c.state == "woken" && (len(got.resumed) != 1 || got.resumed[0] != ledger) {
				t.Errorf("resumed %v, want ledger's parked run", got.resumed)
			}
		})
	}
}

// What is handed on for a guest joins no run that holds an admin's tools: it
// starts one of its own beside it. For the admin it joins theirs.
func TestAHandoverJoinsOnlyWorkForItsPersonsAccess(t *testing.T) {
	for role, joins := range map[string]bool{"guest": false, "admin": true} {
		t.Run(role, func(t *testing.T) {
			w := newHandWorld(t, "group", true)
			if err := w.store.LoadRBAC(t.Context()); err != nil {
				t.Fatal(err)
			}
			w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)
				ON CONFLICT (team_id, user_id) DO UPDATE SET role = EXCLUDED.role`, w.team, w.user, role)
			w.exec(t, `WITH s AS (INSERT INTO mcp_servers (team_id, name, url, used_by) VALUES ($1, 'mail', 'https://mail.example/mcp', 'admins') RETURNING id)
				INSERT INTO agent_mcp_servers (agent_id, team_id, mcp_server_id) SELECT $2, $1, id FROM s`, w.team, w.agent)
			w.ledgerRun(t, "queued") // on the full transcript
			w.post(t, w.run, 2, "@ledger take it", "ledger")
			ids := w.deliver(t)
			if joins {
				if state, _ := w.handover(t, w.run, 2); state != "steered" || len(ids) != 0 {
					t.Errorf("the hand-over is %s and started %v, want ledger's run steered", state, ids)
				}
				return
			}
			if n := w.count(t, "agent_steers"); n != 0 || len(ids) != 1 {
				t.Fatalf("%d steers and runs %v, want a run beside the admin's", n, ids)
			}
			if r, err := w.store.GetRun(t.Context(), ids[0]); err != nil || r.UserID == nil || *r.UserID != w.user || !strings.HasSuffix(*r.Transcript, ":for:everyone") {
				t.Errorf("the run is for %v on %v, %v; want the guest's own", r.UserID, r.Transcript, err)
			}
		})
	}
}

// A hand-over whose delivery keeps failing holds up nothing behind it, and
// is refused after five tries, one a drain.
func TestAHandoverThatKeepsFailingIsRefusedAndHoldsUpNothing(t *testing.T) {
	w := newHandWorld(t, "group", true)
	// The poisoned post fails however it is delivered: as a new run, or
	// as a steer of the run the healthy one started.
	for table, col := range map[string]string{"runs": "input", "agent_steers": "text"} {
		w.exec(t, `CREATE OR REPLACE FUNCTION refuse_poison_`+table+`() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				IF NEW.`+col+` LIKE '%poison%' THEN RAISE EXCEPTION 'poisoned'; END IF;
				RETURN NEW;
			END $$`)
		w.exec(t, `CREATE OR REPLACE TRIGGER refuse_poison BEFORE INSERT ON `+table+` FOR EACH ROW EXECUTE FUNCTION refuse_poison_`+table+`()`)
	}
	w.post(t, w.run, 2, "@ledger poison", "ledger")
	w.post(t, w.run, 3, "@ledger fine", "ledger")

	if ids := w.deliver(t); len(ids) != 1 {
		t.Fatalf("the first drain started %v, want the healthy hand-over behind the failing one", ids)
	}
	var tries int
	if err := w.raw.QueryRow(t.Context(), `SELECT attempts FROM handovers WHERE from_run_id = $1 AND event_seq = 2`, w.run).Scan(&tries); err != nil {
		t.Fatal(err)
	}
	if tries != 1 {
		t.Errorf("one drain tried the failing hand-over %d times, want once", tries)
	}
	for range 4 {
		w.deliver(t)
	}
	state, reason := w.handover(t, w.run, 2)
	if state != "refused" || !strings.Contains(reason, "kept failing") {
		t.Errorf("the failing hand-over is %s (%q), want refused after five tries", state, reason)
	}
}

// A stop when the tagging run has finished but its hand-over is still to be
// delivered stops the chain: the hand-over is refused, not started, and the
// chat is told, naming the stopper by their name, never their email.
func TestAStopWithOnlyAHandoverPendingStopsTheChain(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `UPDATE users SET name = 'Priya', email = 'priya@acme.example' WHERE id = $1`, w.user)
	w.post(t, w.run, 2, "@ledger take it", "ledger")
	w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE id = $1`, w.run)
	// A "stop" in the chat finds it at work too.
	if c, err := w.store.ActiveSessionChain(t.Context(), db.ActiveSessionChainParams{SessionID: w.session}); err != nil {
		t.Errorf("the chat's chain at work = %v, want the one with a hand-over on its way", err)
	} else if c.StoppedAt != nil {
		t.Errorf("the chat's chain at work is stopped already: %+v", c)
	}

	stop, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "")
	chain, ended := stop.Chain, stop.Asked
	if err != nil {
		t.Fatalf("StopRunChain: %v", err)
	}
	if chain.StoppedAt == nil || len(ended) != 0 {
		t.Errorf("stopped %+v, ended %v; want the chain stopped and nothing to end", chain, ended)
	}
	if state, _ := w.handover(t, w.run, 2); state != "refused" {
		t.Errorf("the pending hand-over is %s, want refused", state)
	}
	if ids := w.deliver(t); len(ids) != 0 {
		t.Errorf("a stopped chain started %v", ids)
	}
	var line string
	if err := w.raw.QueryRow(t.Context(), `SELECT text FROM replies WHERE kind = 'chain'`).Scan(&line); err != nil {
		t.Fatal(err)
	}
	if line != "Stopped by Priya: 1 hand-over on its way was called off; nothing more will be handed over." {
		t.Errorf("the chat is told %q, want Priya by name, no email, and the hand-over called off", line)
	}
}

// A run handed over answers where the run that handed it answers: a run on
// the conversation's stream alone hands over to one there too.
func TestAHandedRunAnswersWhereItsTaggerDoes(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `UPDATE runs SET reply_to_channel = false WHERE id = $1`, w.run)
	w.post(t, w.run, 2, "@ledger take it", "ledger")
	ids := w.deliver(t)
	if len(ids) != 1 {
		t.Fatalf("started %v", ids)
	}
	var replies bool
	if err := w.raw.QueryRow(t.Context(), `SELECT reply_to_channel FROM runs WHERE id = $1`, ids[0]).Scan(&replies); err != nil {
		t.Fatal(err)
	}
	if replies {
		t.Error("the handed run posts to the channel; its tagger answers on the stream alone")
	}
}

// Deleting a chain keeps its runs and their hops, its id nulled; a run
// naming a chain still needs its hop. The migration's keys and checks are
// proven and its index built.
func TestAChainsRunsOutliveItAndItsKeysAreProven(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger take it", "ledger")
	ids := w.deliver(t)
	if len(ids) != 1 {
		t.Fatalf("started %v", ids)
	}
	w.exec(t, `DELETE FROM chains`)
	var chain *uuid.UUID
	var hop *int32
	if err := w.raw.QueryRow(t.Context(), `SELECT chain_id, chain_hop FROM runs WHERE id = $1`, ids[0]).Scan(&chain, &hop); err != nil {
		t.Fatal(err)
	}
	if chain != nil || hop == nil || *hop != 1 {
		t.Errorf("the run's chain %v hop %v, want no chain and hop 1 kept", chain, hop)
	}
	if _, err := w.raw.Exec(t.Context(), `UPDATE runs SET chain_id = gen_random_uuid(), chain_hop = NULL WHERE id = $1`, ids[0]); err == nil {
		t.Error("a run named a chain without a hop")
	}
	for _, name := range []string{"runs_chain_id_fkey", "runs_chain_in_team", "runs_chain_hop_with_chain", "runs_chain_hop_range", "run_events_kind_known"} {
		var ok bool
		if err := w.raw.QueryRow(t.Context(), `SELECT convalidated FROM pg_constraint WHERE conname = $1`, name).Scan(&ok); err != nil || !ok {
			t.Errorf("%s validated = %v (%v), want proven", name, ok, err)
		}
	}
	var valid bool
	if err := w.raw.QueryRow(t.Context(), `SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname = 'runs_chain_idx'`).Scan(&valid); err != nil || !valid {
		t.Errorf("runs_chain_idx valid = %v (%v)", valid, err)
	}
}

// A stop does not wait on a hand-over a delivery holds: a delivery holds its
// row and then the conversation, a stop the conversation and then the rows,
// so waiting would be a deadlock. The delivery reads the chain stopped once
// the stop commits, and refuses it.
func TestAStopSkipsAHandoverBeingDelivered(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	tx, err := w.raw.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), `SELECT id FROM handovers FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("StopRunChain: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stop waited on the hand-over a delivery holds")
	}
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if ids := w.deliver(t); len(ids) != 0 {
		t.Errorf("the hand-over the stop skipped started %v", ids)
	}
	if state, reason := w.handover(t, w.run, 2); state != "refused" || reason != "the chain was stopped" {
		t.Errorf("the skipped hand-over is %s (%q), want refused for the stop", state, reason)
	}
}

// A hand-over is held to its own team in the schema too: one naming
// another team's agent is refused by the database, whatever the code does.
func TestAHandoverCannotNameAnotherTeamsAgent(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	_, err := w.raw.Exec(t.Context(), `
		INSERT INTO handovers (id, chain_id, team_id, session_id, from_run_id, event_seq, from_agent, to_agent_id, hop, text)
		SELECT gen_random_uuid(), chain_id, team_id, session_id, from_run_id, 9, from_agent, $1, 2, 'x' FROM handovers LIMIT 1`,
		w.otherAgent)
	if err == nil {
		t.Error("a hand-over named another team's agent")
	}
}

// A drain takes at most its share of the queue: the rest wait for the next,
// so one kick never holds a worker for the whole backlog.
func TestADrainTakesItsShareAndLeavesTheRest(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `INSERT INTO team_settings (team_id, max_handovers) VALUES ($1, 20)`, w.team)
	// 21 posts by 21 runs of Scout, each handing to Ledger, whose run is
	// steered after the first starts.
	for i := range 21 {
		run := w.run
		if i > 0 {
			// One run of an agent at work in a chat at a time: the last
			// ends before the next begins.
			w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE session_id = $1 AND status <> 'succeeded'`, w.session)
			run = w.scoutRun(t)
		}
		w.post(t, run, int32(2+i), "@ledger more", "ledger")
	}
	h := gateway.NewHandovers(handoverStore{w.store.Store}, &started{}, discardLogger())
	n, err := h.Drain(t.Context())
	if err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if n != 20 {
		t.Errorf("the drain settled %d, want its 20", n)
	}
	if left := w.count(t, "handovers WHERE state = 'pending'"); left != 1 {
		t.Errorf("%d left pending, want the one past the drain's share", left)
	}
}

// A refused hand-over gives back its hop wherever it was: after 1 taken up,
// 2 refused and 3 taken up, the next takes 2, and no two share a hop.
func TestARefusedHandoverGivesBackItsHop(t *testing.T) {
	w := newHandWorld(t, "group", true)
	for seq := int32(2); seq <= 4; seq++ {
		w.post(t, w.run, seq, "@ledger more", "ledger")
	}
	w.exec(t, `UPDATE handovers SET state = 'refused', reason = 'x', done_at = now() WHERE hop = 2`)
	h := w.post(t, w.run, 5, "@ledger again", "ledger")
	if h.Outcomes[0].Hop != 2 {
		t.Errorf("the next hand-over took hop %d, want the 2 given back", h.Outcomes[0].Hop)
	}
	if n := w.count(t, "(SELECT hop FROM handovers WHERE state <> 'refused' GROUP BY hop HAVING count(*) > 1) x"); n != 0 {
		t.Errorf("%d hops shared", n)
	}
}

// A refusal after its deliveries failed is kept though its chat line cannot
// be written: the line is told after, and its failing undoes nothing.
func TestAFailedRefusalLineKeepsTheRefusal(t *testing.T) {
	w := newHandWorld(t, "group", true)
	for _, sql := range []string{
		`CREATE OR REPLACE FUNCTION refuse_poison_runs() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN IF NEW.input LIKE '%poison%' THEN RAISE EXCEPTION 'poisoned'; END IF; RETURN NEW; END $$`,
		`CREATE OR REPLACE TRIGGER refuse_poison BEFORE INSERT ON runs FOR EACH ROW EXECUTE FUNCTION refuse_poison_runs()`,
		`CREATE OR REPLACE FUNCTION refuse_chain_lines() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN IF NEW.kind = 'chain' THEN RAISE EXCEPTION 'no lines'; END IF; RETURN NEW; END $$`,
		`CREATE OR REPLACE TRIGGER refuse_chain_lines BEFORE INSERT ON replies FOR EACH ROW EXECUTE FUNCTION refuse_chain_lines()`,
	} {
		w.exec(t, sql)
	}
	w.post(t, w.run, 2, "@ledger poison", "ledger")
	for range 5 {
		w.deliver(t)
	}
	var state string
	var attempts int
	if err := w.raw.QueryRow(t.Context(), `SELECT state, attempts FROM handovers`).Scan(&state, &attempts); err != nil {
		t.Fatal(err)
	}
	if state != "refused" || attempts != 5 {
		t.Errorf("the hand-over is %s after %d tries, want refused after 5", state, attempts)
	}
	if n := w.count(t, "replies WHERE kind = 'chain'"); n != 0 {
		t.Errorf("%d chain lines, want none written", n)
	}
}

// A refusal after its deliveries failed is told to the chat.
func TestAHandoverRefusedAfterFailingIsTold(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `CREATE OR REPLACE FUNCTION refuse_poison_runs() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.input LIKE '%poison%' THEN RAISE EXCEPTION 'poisoned'; END IF; RETURN NEW; END $$`)
	w.exec(t, `CREATE OR REPLACE TRIGGER refuse_poison BEFORE INSERT ON runs FOR EACH ROW EXECUTE FUNCTION refuse_poison_runs()`)
	w.post(t, w.run, 2, "@ledger poison", "ledger")
	for range 5 {
		w.deliver(t)
	}
	var line string
	if err := w.raw.QueryRow(t.Context(), `SELECT text FROM replies WHERE kind = 'chain'`).Scan(&line); err != nil {
		t.Fatalf("no chain line: %v", err)
	}
	if line != "scout's hand-over was not taken up: its delivery kept failing. Reply here to carry on." {
		t.Errorf("the chat is told %q", line)
	}
}

// A stop whose cancels failed part way leaves the chain stopped with a run
// never asked to stop: a stop sent again in the chat finds it still at work.
func TestAStopLeftPartWayCanBeSentAgain(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	w.exec(t, `UPDATE chains SET stopped_at = now()`)
	c, err := w.store.ActiveSessionChain(t.Context(), db.ActiveSessionChainParams{SessionID: w.session})
	if err != nil {
		t.Fatalf("a stopped chain with a run never asked to stop is not at work: %v", err)
	}
	if _, err := w.store.StopChainRuns(t.Context(), c.ID, &w.user, "Priya"); err != nil {
		t.Fatalf("the stop sent again: %v", err)
	}
	var asked bool
	if err := w.raw.QueryRow(t.Context(), `SELECT cancel_requested_at IS NOT NULL FROM runs WHERE id = $1`, w.run).Scan(&asked); err != nil || !asked {
		t.Errorf("the run was not asked to stop (%v)", err)
	}
	if _, err := w.store.ActiveSessionChain(t.Context(), db.ActiveSessionChainParams{SessionID: w.session}); err == nil {
		t.Error("the chain is still at work once every run was asked")
	}
}

// One post handing to two agents gives each its own hop.
func TestAPostHandingToTwoGivesEachItsHop(t *testing.T) {
	w := newHandWorld(t, "group", true)
	var billing uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `
		INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'billing', 'test/model', 1024, 'react', 5) RETURNING id`, w.team).Scan(&billing); err != nil {
		t.Fatal(err)
	}
	ref := "acme_billing_bot"
	bot, err := w.store.CreateBot(t.Context(), db.CreateBotParams{
		ID: uuid.New(), TeamID: w.team, ChannelID: w.channel.ID, AgentID: &billing, Name: "billing", BotRef: &ref,
	})
	if err != nil {
		t.Fatal(err)
	}
	w.exec(t, `INSERT INTO session_bots (session_id, bot_id) VALUES ($1, $2)`, w.session, bot.ID)

	h := w.post(t, w.run, 2, "@ledger @billing over to you", "ledger", "billing")
	if len(h.Outcomes) != 2 || h.Outcomes[0].Hop != 1 || h.Outcomes[1].Hop != 2 {
		t.Errorf("outcomes = %+v, want ledger hop 1 and billing hop 2", h.Outcomes)
	}
}

// A stop whose cancel of one run fails still asks the others and tells the
// chat what it did; the stop sent again asks the one left, and says only
// that.
func TestAStopAsksEveryRunItCanAndTellsTheChat(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	ids := w.deliver(t)
	if len(ids) != 1 {
		t.Fatalf("started %v", ids)
	}
	liftCancels := w.refuseCancels(t, w.run)

	stop, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
	if err == nil {
		t.Fatal("a stop that could not ask one of its runs said it did")
	}
	if len(stop.Asked) != 1 || stop.Asked[0] != ids[0] {
		t.Errorf("asked %v, want the handed run asked though Scout's failed", stop.Asked)
	}
	if !errors.Is(err, db.ErrStopPartWay) {
		t.Errorf("the stop = %v, want it part-way", err)
	}
	if n := w.count(t, "replies WHERE kind = 'chain' AND text LIKE '%1 run in this chain was asked%' AND text LIKE '%1 run could not be asked to stop (say stop again to retry)%'"); n != 1 {
		t.Errorf("%d lines saying one run asked and one not, want 1", n)
	}

	liftCancels()
	c, err := w.store.ActiveSessionChain(t.Context(), db.ActiveSessionChainParams{SessionID: w.session})
	if err != nil {
		t.Fatalf("the part-way stop left no chain at work: %v", err)
	}
	if stop, err = w.store.StopChainRuns(t.Context(), c.ID, &w.user, "Priya"); err != nil {
		t.Fatalf("the stop sent again: %v", err)
	}
	if len(stop.Asked) != 1 || stop.Asked[0] != w.run {
		t.Errorf("the stop sent again asked %v, want Scout's run", stop.Asked)
	}
	if n := w.count(t, "replies WHERE kind = 'chain'"); n != 2 {
		t.Errorf("%d chain lines after the stop sent again, want 2", n)
	}
	if n := w.count(t, "replies WHERE kind = 'chain' AND text LIKE '%1 run in this chain was asked to stop;%'"); n != 1 {
		t.Errorf("%d lines saying only the one run asked, want the second stop's", n)
	}
}

// The database keeps hops apart too: two hand-overs taken up in one chain
// never share one, though a refused one's may be taken again.
func TestTwoHandoversInAChainCannotShareAHop(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	dup := `INSERT INTO handovers (id, chain_id, team_id, session_id, from_run_id, event_seq, from_agent, to_agent_id, hop, text)
		SELECT gen_random_uuid(), chain_id, team_id, session_id, from_run_id, 9, from_agent, to_agent_id, hop, text FROM handovers`
	_, err := w.raw.Exec(t.Context(), dup)
	if pe := (*pgconn.PgError)(nil); !errors.As(err, &pe) || pe.Code != "23505" || pe.ConstraintName != "handovers_chain_hop_key" {
		t.Errorf("a second hand-over at a hop taken = %v, want handovers_chain_hop_key refusing it", err)
	}
	w.exec(t, `UPDATE handovers SET state = 'refused', reason = 'x', done_at = now()`)
	w.exec(t, dup)
}

// A reply written again is one hand-over, told the hop it took the first
// time, not the chain's count.
func TestAReplyWrittenAgainIsToldItsOwnHop(t *testing.T) {
	w := newHandWorld(t, "group", true)
	for seq := int32(2); seq <= 4; seq++ {
		w.post(t, w.run, seq, "@ledger more", "ledger")
	}
	w.exec(t, `UPDATE handovers SET state = 'refused', reason = 'x', done_at = now() WHERE hop = 1`)
	first := w.post(t, w.run, 5, "@ledger again", "ledger")
	again := w.post(t, w.run, 5, "@ledger again", "ledger")
	if first.Outcomes[0].Hop != 1 || again.Outcomes[0].Hop != 1 || again.Outcomes[0].ID != first.Outcomes[0].ID {
		t.Errorf("first %+v, again %+v; want hop 1 and the same hand-over both times", first.Outcomes, again.Outcomes)
	}
}

// A chain begun for a root that comes back naming none (the root's row
// left unchanged) is an error, never a hand-over written in no chain.
func TestAChainThatCouldNotBeBegunHandsNothingOver(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `CREATE OR REPLACE FUNCTION keep_chainless() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.chain_id IS DISTINCT FROM OLD.chain_id THEN RETURN NULL; END IF; RETURN NEW; END $$`)
	w.exec(t, `CREATE OR REPLACE TRIGGER keep_chainless BEFORE UPDATE ON runs FOR EACH ROW EXECUTE FUNCTION keep_chainless()`)
	_, err := w.decider.DecideHandovers(t.Context(), w.run, 2, "@ledger one", []string{"ledger"})
	if err == nil || !strings.Contains(err.Error(), "no chain was begun") {
		t.Fatalf("DecideHandovers = %v, want no chain begun", err)
	}
	if n := w.count(t, "handovers"); n != 0 {
		t.Errorf("%d hand-overs written with no chain", n)
	}
}

// A chain's path is its agents in the order their runs began: a hop given
// back may be taken by a later run, which still comes later.
func TestAChainsPathIsInTheOrderItsRunsBegan(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	ids := w.deliver(t)
	if len(ids) != 1 {
		t.Fatalf("started %v", ids)
	}
	// Ledger's run, begun after Scout's, holding the lower hop.
	w.exec(t, `UPDATE runs SET chain_hop = 2 WHERE id = $1`, w.run)
	var chain uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `SELECT chain_id FROM runs WHERE id = $1`, w.run).Scan(&chain); err != nil {
		t.Fatal(err)
	}
	view, err := w.store.GetChainView(t.Context(), chain)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(view.Path, []string{"scout", "ledger"}) {
		t.Errorf("path %v, want scout then ledger, as they began", view.Path)
	}
}

// A stop sent again does not ask again a run a stop of the chain already
// asked, which is winding down; a run asked by its own cancel before any
// stop is still the chain's at work.
func TestAStopDoesNotAskAFlaggedRunAgain(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	w.exec(t, `UPDATE runs SET status = 'running', worker = 'w-1', heartbeat_at = now(), cancel_requested_at = now() WHERE id = $1`, w.run)
	w.exec(t, `UPDATE handovers SET state = 'refused', reason = 'x', done_at = now()`)

	stop, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
	if err != nil {
		t.Fatalf("a first stop with only a run its own cancel asked: %v", err)
	}
	if len(stop.Asked) != 1 || stop.Asked[0] != w.run {
		t.Errorf("the first stop asked %v, want Scout's run", stop.Asked)
	}
	if _, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya"); !errors.Is(err, db.ErrChainIdle) {
		t.Errorf("a stop sent again with the run winding down = %v, want nothing left to stop", err)
	}
}

// A reply written again after its chain reached its limit, or after its
// hand-over was refused, is told what became of that hand-over: never a
// limit mention for the one it made, and no second limit line.
func TestAReplyWrittenAgainIsToldWhatBecameOfItsHandover(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `INSERT INTO team_settings (team_id, max_handovers) VALUES ($1, 1)`, w.team)
	first := w.post(t, w.run, 2, "@ledger one", "ledger")
	again := w.post(t, w.run, 2, "@ledger one", "ledger")
	if again.Outcomes[0].State != gateway.OutcomePending || again.Outcomes[0].Hop != 1 || again.Outcomes[0].Limit != 1 ||
		again.Outcomes[0].ID != first.Outcomes[0].ID || again.Stopped != "" {
		t.Errorf("again at the limit = %+v, want the same hand-over at hop 1 and no limit line", again)
	}
	w.exec(t, `UPDATE handovers SET state = 'refused', reason = 'the chain was stopped', done_at = now()`)
	refused := w.post(t, w.run, 2, "@ledger one", "ledger")
	if refused.Outcomes[0].State != gateway.OutcomeMentioned || !strings.Contains(refused.Outcomes[0].Reason, "the chain was stopped") {
		t.Errorf("again once refused = %+v, want a mention saying why", refused.Outcomes)
	}
	if n := w.count(t, "handovers"); n != 1 {
		t.Errorf("%d hand-overs, want the one", n)
	}
	if n := w.count(t, "replies WHERE kind = 'chain'"); n != 0 {
		t.Errorf("%d chain lines, want none", n)
	}
}

// A stop whose chat line cannot be written still stops the chain and asks
// its runs: it says the chat was not told, never that it stopped nothing.
func TestAStopWhoseLineFailsIsStillAStop(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	liftLines := w.refuseChainLines(t)
	stop, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
	if !errors.Is(err, db.ErrStopUntold) || errors.Is(err, db.ErrStopPartWay) {
		t.Fatalf("the stop = %v, want untold and not part-way", err)
	}
	if stop.Chain.StoppedAt == nil || len(stop.Asked) != 1 || stop.Refused != 1 {
		t.Errorf("stop %+v, want the chain stopped, Scout asked, the hand-over called off", stop)
	}
	liftLines()
	if _, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya"); !errors.Is(err, db.ErrChainIdle) {
		t.Errorf("the stop sent again = %v, want nothing left to stop", err)
	}
	if n := w.count(t, "replies WHERE kind = 'chain'"); n != 0 {
		t.Errorf("%d chain lines, want none: the chat stays untold", n)
	}
}

// A stop that could neither ask a run nor tell the chat is both part-way
// and untold.
func TestAStopPartWayAndUntoldIsBoth(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	w.refuseCancels(t)
	w.refuseChainLines(t)
	_, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
	if !errors.Is(err, db.ErrStopPartWay) || !errors.Is(err, db.ErrStopUntold) {
		t.Errorf("the stop = %v, want part-way and untold", err)
	}
}

// A stop goes on once committed though its caller has gone: every run is
// asked and the chat told.
func TestAStopOutlivesItsCaller(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	// Each run's ask takes seconds, and the caller goes while it is in
	// flight: once the stop has committed and its ask is seen asleep, so the
	// commit's reply has been read.
	w.slowCancels(t, 2*time.Second)
	// Its own connection: w.raw is one pgx.Conn, not safe beside the test's.
	watch, err := pgx.Connect(t.Context(), w.raw.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = watch.Close(context.WithoutCancel(t.Context())) }()
	ctx, cancel := context.WithCancel(t.Context())
	watched := make(chan struct{})
	var sawStopped atomic.Bool
	var watchErr error
	go func() {
		defer close(watched)
		// A deadline, not a count of polls: a slow runner's round trips do
		// not use the wait up before the ask is seen.
		for until := time.Now().Add(stopSeenWithin); time.Now().Before(until); {
			var stopped bool
			if watchErr = watch.QueryRow(t.Context(), `SELECT (SELECT stopped_at IS NOT NULL FROM chains)
				AND EXISTS (SELECT 1 FROM pg_stat_activity
				            WHERE datname = current_database() AND wait_event = 'PgSleep'
				              AND query LIKE '%cancel_requested_at%' AND pid <> pg_backend_pid())`).Scan(&stopped); watchErr != nil {
				return
			}
			if stopped {
				sawStopped.Store(true)
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	// Deferred after watch's Close, so it runs first: the poller is done
	// before its connection closes.
	defer func() { cancel(); <-watched }()
	if _, err := w.store.StopRunChain(ctx, w.run, &w.user, "Priya"); err != nil {
		t.Fatalf("a stop whose caller went after it committed: %v", err)
	}
	<-watched
	if watchErr != nil {
		t.Fatalf("watching for the stop: %v", watchErr)
	}
	if !sawStopped.Load() {
		t.Fatal("the caller never went once the stop committed: the test did not test a stop outliving it")
	}
	var asked bool
	if err := w.raw.QueryRow(t.Context(), `SELECT cancel_requested_at IS NOT NULL FROM runs WHERE id = $1`, w.run).Scan(&asked); err != nil || !asked {
		t.Errorf("the run was not asked (%v)", err)
	}
	if n := w.count(t, "replies WHERE kind = 'chain'"); n != 1 {
		t.Errorf("%d chain lines, want 1", n)
	}
}

// A stop's line goes as the newest run of the chain at work.
func TestAStopsLineGoesAsTheNewestRun(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	ids := w.deliver(t)
	if len(ids) != 1 {
		t.Fatalf("started %v", ids)
	}
	if _, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya"); err != nil {
		t.Fatal(err)
	}
	var on uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `SELECT run_id FROM replies WHERE kind = 'chain'`).Scan(&on); err != nil {
		t.Fatal(err)
	}
	if on != ids[0] {
		t.Errorf("the line went as run %s, want Ledger's, the newest (%s)", on, ids[0])
	}
}

// A reply written again in a chain that reads no limit of its own (the
// root's chain gone) is told the team's.
func TestAReplyWrittenAgainWithNoChainIsToldTheTeamsLimit(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.exec(t, `INSERT INTO team_settings (team_id, max_handovers) VALUES ($1, 7)`, w.team)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	w.exec(t, `UPDATE chains SET max_handovers = 3`)
	w.exec(t, `UPDATE runs SET chain_id = NULL, chain_hop = NULL WHERE id = $1`, w.run)
	again := w.post(t, w.run, 2, "@ledger one", "ledger")
	if again.Outcomes[0].State != gateway.OutcomePending || again.Outcomes[0].Limit != 7 {
		t.Errorf("again with no chain = %+v, want pending at the team's limit 7", again.Outcomes)
	}
}

// What a committed stop does after is bounded: asks that hang give up at
// the store's WithStopFinishWithin, leaving the stop part-way and untold,
// never held for good.
func TestAStopsFinishIsBounded(t *testing.T) {
	w := newHandWorld(t, "group", true, store.WithStopFinishWithin(300*time.Millisecond))
	w.post(t, w.run, 2, "@ledger one", "ledger")
	w.slowCancels(t, 5*time.Second)
	began := time.Now()
	_, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("the stop took %v, want it to give up near its bound", took)
	}
	if !errors.Is(err, db.ErrStopPartWay) || !errors.Is(err, db.ErrStopUntold) {
		t.Errorf("the stop = %v, want part-way and untold", err)
	}
}

// A store given a stop bound of zero finishes its stops within the
// default, not within a bound already over.
func TestAStopWithABoundOfZeroStillFinishes(t *testing.T) {
	w := newHandWorld(t, "group", true, store.WithStopFinishWithin(0))
	w.post(t, w.run, 2, "@ledger one", "ledger")
	stop, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
	if errors.Is(err, db.ErrStopPartWay) || errors.Is(err, db.ErrStopUntold) || err != nil {
		t.Fatalf("the stop = %v, want neither part-way nor untold, nothing wrong", err)
	}
	if len(stop.Asked) != 1 || stop.Asked[0] != w.run {
		t.Fatalf("the stop asked %v, want Scout's run (%s)", stop.Asked, w.run)
	}
	if n := w.count(t, "replies WHERE kind = 'chain'"); n != 1 {
		t.Errorf("%d chain lines, want 1", n)
	}
}

// A stop part-way and untold, sent again once the faults clear, asks the
// rest and tells the chat, once.
func TestAStopPartWayAndUntoldSentAgainFinishes(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	liftCancels, liftLines := w.refuseCancels(t), w.refuseChainLines(t)
	if _, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya"); !errors.Is(err, db.ErrStopPartWay) ||
		!errors.Is(err, db.ErrStopUntold) {
		t.Fatalf("the first stop = %v, want part-way and untold", err)
	}
	if n := w.count(t, "replies WHERE kind = 'chain'"); n != 0 {
		t.Fatalf("%d chain lines after the first stop, want none", n)
	}
	liftCancels()
	liftLines()
	stop, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
	if err != nil || len(stop.Asked) != 1 || stop.Asked[0] != w.run {
		t.Fatalf("sent again: asked %v, %v; want the run the first stop could not ask (%s)", stop.Asked, err, w.run)
	}
	var on uuid.UUID
	var text string
	if err := w.raw.QueryRow(t.Context(), `SELECT run_id, text FROM replies WHERE kind = 'chain'`).Scan(&on, &text); err != nil {
		t.Fatalf("the one chain line: %v", err)
	}
	if want := store.StoppedChainLine("Priya", 1, 0, 0); on != w.run || text != want {
		t.Errorf("the line went as %s saying %q, want as %s saying %q", on, text, w.run, want)
	}
}

// With no run at work, a stop's line goes as the chain's newest run; two
// begun at once, the lower id.
func TestAStopsLineWithNoneAtWorkGoesAsTheNewestRun(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	ids := w.deliver(t)
	if len(ids) != 1 {
		t.Fatalf("started %v", ids)
	}
	// All finished at one time, a hand-over still pending to stop; then two
	// more runs of the chain at that time, the lowest id written last, so a
	// scan in the order rows were written never picks it unless the id
	// breaks the tie.
	w.post(t, ids[0], 2, "@scout back", "scout")
	w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now(), created_at = '2026-01-01' WHERE chain_id IS NOT NULL`)
	w.cloneRuns(t, w.run, tieHigh, tieLow)
	if _, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya"); err != nil {
		t.Fatal(err)
	}
	var on uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `SELECT run_id FROM replies WHERE kind = 'chain'`).Scan(&on); err != nil {
		t.Fatal(err)
	}
	if on != tieLow {
		t.Errorf("the line went as %s, want the lower id %s", on, tieLow)
	}
}

// cloneRuns writes copies of run with the ids given, in that order, each
// its own root, with no message or transcript: a live copy sharing either
// would break runs_message_transcript_key or runs_one_writer. It copies
// every other column, so it holds while runs has no generated column and no
// other unique key a copy would break.
func (w *handWorld) cloneRuns(t *testing.T, run uuid.UUID, ids ...uuid.UUID) {
	t.Helper()
	for _, id := range ids {
		w.exec(t, `INSERT INTO runs SELECT (jsonb_populate_record(NULL::runs, to_jsonb(r) ||
			jsonb_build_object('id', $2::uuid, 'root_run_id', $2::uuid, 'message_id', NULL, 'transcript', NULL))).*
			FROM runs r WHERE r.id = $1`, run, id)
	}
}

// With runs at work begun at one time, a stop's line goes as the lower id.
func TestAStopsLineAmongRunsBegunAtOnceGoesAsTheLowerID(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	// Two more runs at work, the lowest id written last, all begun at one
	// time, so a scan in the order rows were written never picks it unless
	// the id breaks the tie.
	w.cloneRuns(t, w.run, tieHigh, tieLow)
	w.exec(t, `UPDATE runs SET created_at = '2026-01-01' WHERE chain_id IS NOT NULL`)
	stop, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
	if err != nil || len(stop.Asked) != 3 {
		t.Fatalf("the stop asked %v, %v; want the three at work", stop.Asked, err)
	}
	var on uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `SELECT run_id FROM replies WHERE kind = 'chain'`).Scan(&on); err != nil {
		t.Fatal(err)
	}
	if on != tieLow {
		t.Errorf("the line went as %s, want the lower id %s", on, tieLow)
	}
}

// chains reads the conversation's chains as the API does.
func (w *handWorld) chains(t *testing.T) []db.ListSessionChainsRow {
	t.Helper()
	rows, err := w.store.ListSessionChains(t.Context(), db.ListSessionChainsParams{SessionID: w.session, Newest: 50})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// handed reads the hand-overs of rows as the API does.
func (w *handWorld) handed(t *testing.T, rows []db.ListSessionChainsRow) []db.ListChainHandoversRow {
	t.Helper()
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	out, err := w.store.ListChainHandovers(t.Context(), ids)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A conversation's chain is read as it goes: on its way, begun, ended, and
// what became of its hand-over with the run it began.
func TestAConversationsChainIsReadAsItGoes(t *testing.T) {
	w := newHandWorld(t, "group", true)
	if rows := w.chains(t); len(rows) != 0 {
		t.Fatalf("chains before any hand-over: %+v", rows)
	}
	made := w.post(t, w.run, 2, "@ledger one", "ledger")
	w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now(), input_tokens = 100, output_tokens = 20 WHERE id = $1`, w.run)

	rows := w.chains(t)
	if len(rows) != 1 || !rows[0].AtWork || !rows[0].Stoppable || rows[0].NewestRunID == nil || *rows[0].NewestRunID != w.run {
		t.Fatalf("with a hand-over on its way: %+v, want it at work, its newest run Scout's", rows)
	}
	got := w.handed(t, rows)
	if len(got) != 1 || got[0].ID != made.Outcomes[0].ID || got[0].State != "pending" || got[0].RunID != nil || got[0].RunStatus != nil ||
		got[0].FromRunID == nil || *got[0].FromRunID != w.run || got[0].FromAgent != "scout" || got[0].ToAgent != "ledger" || got[0].Hop != 1 {
		t.Fatalf("the hand-over on its way: %+v", got)
	}

	ids := w.deliver(t)
	rows = w.chains(t)
	if got = w.handed(t, rows); len(ids) != 1 || got[0].State != "started" || got[0].RunID == nil || *got[0].RunID != ids[0] ||
		got[0].RunStatus == nil || *got[0].RunStatus != "queued" {
		t.Fatalf("the hand-over begun: %+v, want run %v queued", got, ids)
	}
	view, err := w.store.GetChainView(t.Context(), rows[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !rows[0].AtWork || *rows[0].NewestRunID != ids[0] || rows[0].Spent != view.Spent || view.Spent == 0 || !slices.Equal(rows[0].Path, view.Path) ||
		rows[0].MaxHandovers != view.MaxHandovers || rows[0].TokenBudget != view.TokenBudget {
		t.Errorf("the chain at work: %+v, want as a run's read has it %+v", rows[0], view)
	}

	w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE id = $1`, ids[0])
	if rows = w.chains(t); rows[0].AtWork || rows[0].Stoppable {
		t.Errorf("the chain over: %+v, want nothing at work", rows[0])
	}
}

// A stopped chain winds down: still at work while its run ends, with nothing
// left to stop; a run its stop could not ask can still be stopped.
func TestAStoppedChainIsReadWindingDown(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	w.exec(t, `UPDATE runs SET status = 'running', worker = 'w-1', heartbeat_at = now() WHERE id = $1`, w.run)
	lift := w.refuseCancels(t)
	if _, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya"); !errors.Is(err, db.ErrStopPartWay) {
		t.Fatalf("stop = %v, want part-way", err)
	}
	rows := w.chains(t)
	if !rows[0].AtWork || !rows[0].Stoppable || rows[0].StoppedAt == nil || rows[0].StoppedBy == nil || *rows[0].StoppedBy != w.user {
		t.Errorf("stopped part-way: %+v, want it stopped, at work and stoppable", rows[0])
	}
	if got := w.handed(t, rows); got[0].State != "refused" || got[0].Reason == nil || *got[0].Reason != db.ReasonChainStopped {
		t.Errorf("its hand-over: %+v, want refused with why", got)
	}
	lift()
	if _, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya"); err != nil {
		t.Fatal(err)
	}
	if rows = w.chains(t); !rows[0].AtWork || rows[0].Stoppable {
		t.Errorf("winding down: %+v, want it at work and nothing left to stop", rows[0])
	}
}

// Chains are a conversation's own, newest first, no more than asked for, and
// one whose runs were deleted is still read, with no run.
func TestAConversationsChainsAreItsOwnNewestFirst(t *testing.T) {
	w := newHandWorld(t, "group", true)
	var other uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `INSERT INTO sessions (team_id, channel_id, provider_ref, kind)
		VALUES ($1, $2, 'g-2', 'group') RETURNING id`, w.team, w.channel.ID).Scan(&other); err != nil {
		t.Fatal(err)
	}
	// Written oldest last, so only the order by when each began is right.
	newest, middle, oldest := uuid.New(), uuid.New(), uuid.New()
	for _, c := range []struct {
		id, session uuid.UUID
		minutes     int
	}{{middle, w.session, 2}, {newest, w.session, 1}, {uuid.New(), other, 0}, {oldest, w.session, 3}} {
		w.exec(t, `INSERT INTO chains (id, team_id, session_id, max_handovers, token_budget, created_at)
			VALUES ($1, $2, $3, 5, 1000, now() - make_interval(mins => $4))`, c.id, w.team, c.session, c.minutes)
	}
	rows, err := w.store.ListSessionChains(t.Context(), db.ListSessionChainsParams{SessionID: w.session, Newest: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != newest || rows[1].ID != middle {
		t.Fatalf("chains = %+v, want this conversation's newest two", rows)
	}
	if rows[0].NewestRunID != nil || rows[0].AtWork || rows[0].Stoppable || rows[0].Spent != 0 || len(rows[0].Path) != 0 {
		t.Errorf("a chain with no runs = %+v", rows[0])
	}
}

// An older chain past the newest asked for is read while it is at work, by a
// run or by a hand-over on its way, and not once it is over.
func TestAnOlderChainAtWorkIsStillRead(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	w.exec(t, `UPDATE chains SET created_at = now() - interval '1 day'`)
	w.exec(t, `INSERT INTO chains (id, team_id, session_id, max_handovers, token_budget) VALUES ($1, $2, $3, 5, 1000)`,
		uuid.New(), w.team, w.session)
	read := func() int {
		t.Helper()
		rows, err := w.store.ListSessionChains(t.Context(), db.ListSessionChainsParams{SessionID: w.session, Newest: 1})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now()`)
	if n := read(); n != 2 {
		t.Errorf("%d chains with an older one's hand-over on its way, want 2", n)
	}
	w.exec(t, `UPDATE handovers SET state = 'refused', reason = 'x', done_at = now()`)
	if n := read(); n != 1 {
		t.Errorf("%d chains with the older one over, want the newest alone", n)
	}
	for status, set := range map[string]string{
		"queued":  `UPDATE runs SET status = 'queued', finished_at = NULL WHERE id = $1`,
		"running": `UPDATE runs SET status = 'running', finished_at = NULL, started_at = now(), worker = 'w', heartbeat_at = now() WHERE id = $1`,
		"waiting": `UPDATE runs SET status = 'waiting', finished_at = NULL, waiting_since = now() WHERE id = $1`,
	} {
		w.exec(t, `UPDATE runs SET waiting_since = NULL, worker = NULL, heartbeat_at = NULL, status = 'succeeded', finished_at = now()`)
		w.exec(t, set, w.run)
		if n := read(); n != 2 {
			t.Errorf("%d chains with an older one's run %s, want 2", n, status)
		}
	}
}

// What the read offers to stop is what a stop finds: stoppable is false
// exactly where a stop is idle, whatever a chain has at work.
func TestAChainIsStoppableWhereAStopFindsSomething(t *testing.T) {
	const over = `UPDATE handovers SET state = 'refused', reason = 'x', done_at = now()`
	const ended = `UPDATE runs SET status = 'succeeded', finished_at = now()`
	for name, set := range map[string][]string{
		"a run and a hand-over":        nil,
		"a run alone":                  {over},
		"a hand-over alone":            {ended},
		"nothing":                      {over, ended},
		"a run its own cancel asked":   {over, `UPDATE runs SET cancel_requested_at = now()`},
		"stopped, its run not asked":   {over, `UPDATE chains SET stopped_at = now()`},
		"stopped, its run asked":       {over, `UPDATE chains SET stopped_at = now()`, `UPDATE runs SET cancel_requested_at = now()`},
		"stopped, and everything over": {over, ended, `UPDATE chains SET stopped_at = now()`},
	} {
		t.Run(name, func(t *testing.T) {
			w := newHandWorld(t, "group", true)
			w.post(t, w.run, 2, "@ledger one", "ledger")
			for _, sql := range set {
				w.exec(t, sql)
			}
			row := w.chains(t)[0]
			_, err := w.store.StopChainRuns(t.Context(), row.ID, &w.user, "Priya")
			if err != nil && !errors.Is(err, db.ErrChainIdle) {
				t.Fatal(err)
			}
			if found := err == nil; row.Stoppable != found {
				t.Errorf("stoppable %v, but a stop found something: %v", row.Stoppable, found)
			}
		})
	}
}

// A stopped chain whose hand-over a delivery still holds is at work with
// nothing for a person to stop again: the delivery refuses it by itself.
func TestAStoppedChainsHeldHandoverIsNotOffered(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.post(t, w.run, 2, "@ledger one", "ledger")
	w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now()`)
	w.exec(t, `UPDATE chains SET stopped_at = now()`)
	if row := w.chains(t)[0]; !row.AtWork || row.Stoppable {
		t.Errorf("read as %+v, want it at work and not stoppable", row)
	}
}
