package gateway

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A bot's message is its agent's: that agent's run is looked up, and a run
// of another agent at work in the conversation is left alone, the message
// starting a run of its own rather than steering someone else's. The run is
// started with the bot, which names its agent.
func TestAChannelsMessageIsForItsAgentNotTheRunAtWork(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	agent, bot := uuid.New(), uuid.New()
	a.ch.AgentID, a.ch.BotID = &agent, &bot
	if err := a.deliver(t, delivery("m-1", "why did the export fail?")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := a.store.created[0].BotID; got == nil || *got != bot {
		t.Errorf("the run was started with bot %v; want the bot the message was sent to", got)
	}
	// Another agent's run is at work in the conversation now.
	session := a.store.created[0].SessionID
	other := uuid.New()
	a.store.active[session] = other
	a.store.named[other] = true

	if err := a.deliver(t, delivery("m-2", "and the nightly one?")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.steers[other]) != 0 {
		t.Errorf("another agent's run was steered: %q", a.store.steers[other])
	}
	if len(a.store.created) != 2 {
		t.Errorf("started %d runs, want a second one for the channel's agent", len(a.store.created))
	}
	if len(a.store.agentAsked) == 0 {
		t.Error("looked up no agent's run")
	}
	for _, asked := range a.store.agentAsked {
		if asked.AgentID == nil || *asked.AgentID != agent || asked.SessionID != session {
			t.Errorf("looked up %+v, want the channel's agent in its conversation", asked)
		}
	}
}

// The channel's agent's own run at work takes the message as a steer, and
// another agent's run at work in the same conversation (a sibling bot's in
// the chat) is left alone.
func TestAMessageSteersItsAgentsRun(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	agent := uuid.New()
	a.ch.AgentID = &agent
	if err := a.deliver(t, delivery("m-1", "render the episodes")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	session := a.store.created[0].SessionID
	mine, siblings := uuid.New(), uuid.New()
	a.store.agentActive = map[agentRun]uuid.UUID{{session, agent}: mine, {session, uuid.New()}: siblings}

	if err := a.deliver(t, delivery("m-2", "use the darker theme")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := a.store.steers[mine]; len(got) != 1 || got[0] != "Asha: use the darker theme" {
		t.Errorf("the agent's run was steered %q, want the message", got)
	}
	if got := a.store.steers[siblings]; len(got) != 0 {
		t.Errorf("another agent's run was steered %q, want left alone", got)
	}
	if len(a.store.created) != 1 {
		t.Errorf("started %d runs, want none beside the first", len(a.store.created))
	}
}

// A conversation started with an agent is that agent's whatever the
// channel's: the lookup names the conversation's agent.
func TestAConversationsAgentComesBeforeTheChannels(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	channelAgent, picked := uuid.New(), uuid.New()
	a.ch.AgentID = &channelAgent
	d := delivery("m-1", "draft the reply")
	d.Session.Agent = &picked
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := a.store.sessionCalls; len(got) != 1 || got[0].AgentID == nil || *got[0].AgentID != picked {
		t.Fatalf("EnsureSession %+v, want the picked agent", got)
	}
	if got := a.store.agentAsked; len(got) == 0 || got[0].AgentID == nil || *got[0].AgentID != picked {
		t.Errorf("looked up %+v, want the conversation's agent", got)
	}
}

// A question waits for the root of the agent the message is for: one asked
// by another agent's run is not this message's answer, and with no run at
// work for this agent none is looked up at all.
func TestAMessageAnswersOnlyItsAgentsQuestion(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	agent := uuid.New()
	a.ch.AgentID = &agent
	if err := a.deliver(t, delivery("m-1", "release it")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	session := a.store.created[0].SessionID
	// Another agent's run asked; this agent has none at work.
	theirs := uuid.New()
	a.store.active[session] = theirs
	a.store.named[theirs] = true
	a.store.sessionQuestion = &db.Question{ID: uuid.New(), RootRunID: theirs, Status: "pending"}

	if err := a.deliver(t, delivery("m-2", "v1.0.0")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.answered) != 0 || len(a.store.sessionAsked) != 0 {
		t.Errorf("answered %+v after asking %+v, want another agent's question left alone",
			a.store.answered, a.store.sessionAsked)
	}

	// This agent's run asked: the message answers it.
	mine := uuid.New()
	a.store.agentActive = map[agentRun]uuid.UUID{{session, agent}: mine}
	a.store.sessionQuestion = &db.Question{ID: uuid.New(), RootRunID: mine, Status: "pending"}
	if err := a.deliver(t, delivery("m-3", "v1.0.1")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := a.store.sessionAsked; len(got) != 1 || got[0].RootRunID != mine {
		t.Errorf("looked up %+v, want the agent's root", got)
	}
	if got := a.store.answered; len(got) != 1 || got[0].ID != a.store.sessionQuestion.ID {
		t.Errorf("answered %+v, want the agent's question", got)
	}
}

// An agent named for the channel runs on its own model: a team with no model
// set still answers there.
func TestAnAgentsChannelAnswersWithoutATeamModel(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.store.noModel = true
	agent := uuid.New()
	a.ch.AgentID = &agent
	if err := a.deliver(t, delivery("m-1", "why did the export fail?")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.created) != 1 {
		t.Errorf("started %d runs, want the agent's", len(a.store.created))
	}
}

// A builder's conversation has the builder alone: it keeps the
// conversation-wide lookup and asks for no agent's run.
func TestABuildersConversationKeepsItsOneRun(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	d := delivery("m-1", "make me an agent")
	d.Session.Builder = true
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	running := a.store.created[0].ID
	d2 := delivery("m-2", "call it triage")
	d2.Session.Builder = true
	if err := a.deliver(t, d2); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(a.store.agentAsked) != 0 {
		t.Errorf("looked up %+v, want no agent's run in a builder's conversation", a.store.agentAsked)
	}
	if got := a.store.steers[running]; len(got) != 1 {
		t.Errorf("steers = %q, want the builder's run steered", got)
	}
}

// A run that cannot start because CreateChannelRun inserts no row (the
// bot was deleted after the hook read it, or another check of the pick
// failed) starts nothing, and the message is stored, unanswered and not
// asking, rather than a failure the platform retries forever: a retry finds
// the same. Not asking, no later run takes it.
func TestARunThatCannotStartLeavesTheMessageUnanswered(t *testing.T) {
	t.Parallel()

	agent, bot := uuid.New(), uuid.New()
	for _, c := range []struct {
		name       string
		agent, bot *uuid.UUID
	}{
		{"its bot gone", &agent, &bot},
		{"a custom channel", &agent, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a := newAnswering()
			a.ch.AgentID, a.ch.BotID = c.agent, c.bot
			a.store.runErr = pgx.ErrNoRows
			if err := a.deliver(t, delivery("m-1", "why did the export fail?")); err != nil {
				t.Fatalf("Deliver: %v, want the message taken and left unanswered", err)
			}
			if len(a.store.created) != 0 || len(a.store.asked) != 0 {
				t.Errorf("started %d runs and marked %d asking, want none", len(a.store.created), len(a.store.asked))
			}
			if len(a.store.calls) != 1 || a.store.calls[0].ExternalID != "m-1" {
				t.Errorf("stored %+v; want the message kept", a.store.calls)
			}
			if !strings.Contains(a.log.String(), "no run could start") {
				t.Errorf("log %q; want why it is unanswered", a.log.String())
			}
		})
	}
}

// Who answers, in order: the builder in its conversation; the agent the
// conversation was started with; the bot's agent (a custom channel's
// default); else nobody, never the hub. The same table
// is TestWhoAnswersIsTheSameInTheDatabase's in internal/store, for
// CreateChannelRun's pick: the two must not drift.
func TestWhoAnswersIsInOrder(t *testing.T) {
	t.Parallel()

	conversation, bots := uuid.New(), uuid.New()
	for _, c := range []struct {
		name               string
		builder            bool
		conversationsAgent *uuid.UUID
		botsAgent          *uuid.UUID
		want               answerer
	}{
		{"the builder", true, &conversation, &bots, answerer{builder: true}},
		{"the conversation's agent", false, &conversation, &bots, answerer{agent: &conversation}},
		{"the bot's agent", false, nil, &bots, answerer{agent: &bots}},
		{"nobody", false, nil, nil, answerer{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := answererOf(Channel{AgentID: c.botsAgent}, db.Session{Builder: c.builder, AgentID: c.conversationsAgent})
			if got.builder != c.want.builder || idOf(got.agent) != idOf(c.want.agent) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// idOf is the id p points to, uuid.Nil for none.
func idOf(p *uuid.UUID) uuid.UUID {
	if p == nil {
		return uuid.Nil
	}
	return *p
}

// A conversation no agent answers (a dashboard one started before its pick
// was required, on a team with no agent to give it) starts nothing and says
// why: the hub answers no channel. A tap there is refused the same way, and
// its surface left open.
func TestAConversationNobodyAnswersIsNotAnswered(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.ch.AgentID = nil
	got := a.deliverOne(t, delivery("m-1", "hello"))
	if len(a.store.created) != 0 || len(a.store.asked) != 0 {
		t.Errorf("started %d runs, marked %d asking; want none", len(a.store.created), len(a.store.asked))
	}
	// The sender is told: what the dashboard shows them, and the log.
	if got.Message == uuid.Nil || !strings.Contains(got.Unanswered, "no agent answers this conversation") {
		t.Errorf("delivered %+v; want stored, unanswered with why", got)
	}
	if !strings.Contains(a.log.String(), "no agent answers this conversation") {
		t.Errorf("log %q; want why", a.log.String())
	}
}

// A tap on the dashboard in a conversation nobody answers (its agent deleted
// since it began) starts no run, and the person is told why.
func TestATapInAConversationNobodyAnswersSaysWhy(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.ch.AgentID = nil
	d := delivery("tap-1", "")
	_, ref := a.showStreamed(t, d)
	got := a.deliverOne(t, tapOn(d, ref, "", 1))
	if got.Run != uuid.Nil || len(a.store.created) != 0 {
		t.Errorf("run %s, %d created; want none", got.Run, len(a.store.created))
	}
	if !strings.Contains(got.Unanswered, "no agent answers this conversation") {
		t.Errorf("unanswered %q; want why", got.Unanswered)
	}
	// The surface stays open: the tap is not stored as its answer.
	if len(a.store.stored) != 0 || len(a.store.notices) != 0 {
		t.Errorf("stored %d, noticed %d; want the surface left open", len(a.store.stored), len(a.store.notices))
	}
}

// A conversation nobody answers answers no question either, not even one a
// run asked there before its agent was deleted: the message is told why, and
// the question is left as it was.
func TestAConversationNobodyAnswersAnswersNoQuestion(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.ch.AgentID = nil
	first := a.deliverOne(t, delivery("m-1", "release it"))
	asked := uuid.New()
	a.store.active[first.Session] = asked
	a.store.sessionQuestion = &db.Question{ID: uuid.New(), RootRunID: asked, Status: "pending"}

	got := a.deliverOne(t, delivery("m-2", "v1.0.0"))
	if len(a.store.answered) != 0 {
		t.Errorf("answered %+v; want the question left alone", a.store.answered)
	}
	if !strings.Contains(got.Unanswered, "no agent answers this conversation") {
		t.Errorf("unanswered %q; want why", got.Unanswered)
	}
}

// A message whose run cannot start because its bot was removed after the
// hook read it is kept and told so: stored, unanswered with why, and no run.
func TestAMessageWhoseBotIsGoneIsKeptAndToldWhy(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	a.store.runErr = pgx.ErrNoRows
	got := a.deliverOne(t, delivery("m-1", "still there?"))
	if got.Message == uuid.Nil {
		t.Error("the message was not stored")
	}
	if !strings.Contains(got.Unanswered, "its bot may have been removed") {
		t.Errorf("unanswered %q, want why no run started", got.Unanswered)
	}
	if got.Run != uuid.Nil || len(a.store.created) != 0 {
		t.Errorf("run %s, %d created; want none", got.Run, len(a.store.created))
	}
}
