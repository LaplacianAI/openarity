package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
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
	handing  handing
}

func newHandWorld(t *testing.T, kind string, ledgerInChat bool) *handWorld {
	t.Helper()
	w := &handWorld{runWorld: newRunWorld(t)}
	reg, err := newRegistry()
	if err != nil {
		t.Fatal(err)
	}
	w.reg = reg
	w.handing = handing{store: w.store.Store, reg: reg}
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

// post hands text over to names from run's said event seq, as reply does.
func (w *handWorld) post(t *testing.T, run uuid.UUID, seq int32, text string, names ...string) gateway.Handing {
	t.Helper()
	h, err := w.handing.HandOff(t.Context(), run, seq, text, names)
	if err != nil {
		t.Fatalf("HandOff: %v", err)
	}
	return h
}

func (w *handWorld) deliver(t *testing.T) []uuid.UUID {
	t.Helper()
	runs := &started{}
	h := gateway.NewHandovers(handoverStore{w.store.Store}, runs, discardLogger())
	if _, err := h.Drain(t.Context()); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	return runs.ids
}

type started struct{ ids []uuid.UUID }

func (s *started) Enqueue(_ context.Context, id uuid.UUID) error {
	s.ids = append(s.ids, id)
	return nil
}
func (s *started) Resume(context.Context, uuid.UUID, int32) error { return nil }

// A tag in a group where the agent's bot is hands it over: a run of
// Ledger's starts in the same conversation, as its bot, in the chain one hop
// on, given the post; the text names Ledger as the channel writes it.
func TestATagInAGroupHandsTheWorkOver(t *testing.T) {
	w := newHandWorld(t, "group", true)

	h := w.post(t, w.run, 3, "Found 4. @ledger please send the reminders.", "ledger")
	if len(h.Handed) != 1 || h.Handed[0].State != gateway.HandedPending || h.Handed[0].Hop != 1 || h.Handed[0].Limit != 5 {
		t.Fatalf("handed = %+v, want ledger handed over, hop 1 of 5", h.Handed)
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
	if len(h.Handed) != 1 || h.Handed[0].State != gateway.HandedMentioned || !strings.Contains(h.Handed[0].Reason, want) {
		t.Fatalf("handed = %+v, want a mention saying %q", h.Handed, want)
	}
	if ids := w.deliver(t); len(ids) != 0 {
		t.Errorf("a mention started %v", ids)
	}
}

// In a direct chat only one bot is: the agent can only be mentioned.
func TestATagInADirectChatIsAMention(t *testing.T) {
	w := newHandWorld(t, "direct", true)
	w.mentionOnly(t, w.run, "direct chat", "ledger")
}

// A group the agent's bot has had no message of: it is taken as not there.
func TestATagOfABotNotInTheChatIsAMention(t *testing.T) {
	w := newHandWorld(t, "group", false)
	w.mentionOnly(t, w.run, "not in this chat", "ledger")
}

func TestATagOfNoAgentIsAMention(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.mentionOnly(t, w.run, `"billing" is not an agent`, "billing")
}

func TestATagOfItselfIsAMention(t *testing.T) {
	w := newHandWorld(t, "group", true)
	w.mentionOnly(t, w.run, "does not hand work to itself", "scout")
}

// A team that turned hand-overs off: every tag is a mention.
func TestATagWithHandOversOffIsAMention(t *testing.T) {
	w := newHandWorld(t, "group", true)
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO team_settings (team_id, handovers) VALUES ($1, false)`, w.team); err != nil {
		t.Fatal(err)
	}
	w.mentionOnly(t, w.run, "off for this team", "ledger")
}

// A delegate speaks under its parent's name, so its tag hands nothing over.
func TestADelegatesTagIsAMention(t *testing.T) {
	w := newHandWorld(t, "group", true)
	child := uuid.New()
	if _, err := w.raw.Exec(t.Context(), `
		INSERT INTO runs (id, team_id, session_id, root_run_id, parent_run_id, parent_tool_call, depth, agent_id,
		                  agent_name, input, hub, reply_to_channel, status)
		VALUES ($1, $2, $3, $4, $4, 'call-1', 1, $5, 'helper', 'x', false, false, 'queued')`,
		child, w.team, w.session, w.run, w.scout); err != nil {
		t.Fatal(err)
	}
	w.mentionOnly(t, child, "only the agent answering", "ledger")
}

// A chain keeps to the team's limit: past it the tag is a mention, and the
// chat is told once.
func TestAChainStopsAtItsLimit(t *testing.T) {
	w := newHandWorld(t, "group", true)
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO team_settings (team_id, max_handovers) VALUES ($1, 1)`, w.team); err != nil {
		t.Fatal(err)
	}
	if h := w.post(t, w.run, 2, "@ledger one", "ledger"); h.Handed[0].State != gateway.HandedPending {
		t.Fatalf("the first = %+v, want handed over", h.Handed)
	}
	h := w.post(t, w.run, 3, "@ledger two", "ledger")
	if h.Handed[0].State != gateway.HandedMentioned || !strings.Contains(h.Handed[0].Reason, "its 1 hand-overs") {
		t.Fatalf("past the limit = %+v, want a mention for the limit", h.Handed)
	}
	if !strings.HasPrefix(h.Stopped, "Stopped after 1 hand-overs, so ledger was not asked.") {
		t.Errorf("stopped line = %q", h.Stopped)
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
	chain, ended, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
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
	if _, _, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya"); !errors.Is(err, db.ErrChainIdle) {
		t.Errorf("stopping it again = %v, want nothing left running", err)
	}
}

// A hand-over written into a chain just after a stop (its post read the
// chain before the stop committed) is refused when delivered, not started.
func TestAHandOverLeftInAStoppedChainIsRefused(t *testing.T) {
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
