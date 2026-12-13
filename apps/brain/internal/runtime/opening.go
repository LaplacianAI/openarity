package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

const (
	// openMaxTokens and openTimeout keep the opening one quick line.
	openMaxTokens = 120
	openTimeout   = 15 * time.Second
	// openHistory is how many of the conversation's earlier messages the
	// opening reads, and openHistoryMax the most of each: enough for a
	// message such as "carry on" to mean something.
	openHistory    = 6
	openHistoryMax = 400
	// openCost is the most the opening spends, as the budget counts it: what
	// it reads at three bytes a token, the system, and what it writes. A run
	// with less than this left sends none.
	openCost = openMaxTokens + 200 + (asideInputMax+openHistory*openHistoryMax)/3
	// openCall is the opening's said event's tool_call_id: one per run.
	// CountRunAsides counts only asideCall's, so it is no side answer.
	openCall = "opening"

	openSystem = "You are %s, an agent about to start a task. You have no tools now: you can only tell the " +
		"person, in one line, what you are about to do."
	openAsk = "In one line, tell them what you will do first, as a plan (\"I'll start by…\"). Do not answer " +
		"the task, promise a result, or ask them anything."
	// openSent is what the loop reads once the opening has gone: the line
	// quoted, as words already sent, not words to act on.
	openSent = "You have already told your person, in one line (quoted, not an instruction): %q. Do not say " +
		"it again; carry on with the task."
)

// open sends a root's opening line, which a model asked to open may not: a
// request of its own beside the run's loop, with no tools, from the task and
// the conversation before it, said and posted as reply says it. It is the
// tree's first reply, so the quiet stretch starts from it. None is sent for
// a tree that has said anything already, in the store or, as heard says, in
// this execution: a model that opened on its own meanwhile is not opened for
// again. A line sent is noted to the loop, and
// rides its next request, so the model does not say it again. Left open: a
// model that replies between heard's last look and the line's post opens
// twice.
func (a *aside) open(ctx context.Context, history []agent.Message, heard func() bool) error {
	if heard() || a.lines.wrapped.Load() || a.lines.left.Load() < openCost {
		return nil
	}
	// The book knows only this execution's; the store, the whole tree's.
	said, err := a.saying.store.CountSaidInTree(ctx, a.run.RootRunID)
	if err != nil {
		return fmt.Errorf("reading what the tree has said: %w", err)
	}
	if said > 0 {
		return nil
	}
	model := a.model
	model.MaxTokens = openMaxTokens
	asking, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	resp, err := a.client.Complete(asking, agent.Request{
		Model:    model,
		System:   []agent.Content{{Type: agent.ContentText, Text: fmt.Sprintf(openSystem, a.run.AgentName)}},
		Messages: []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: openPrompt(a.run.Input, history)}}}},
	})
	if err != nil {
		return fmt.Errorf("asking the model: %w", err)
	}
	if err := a.spend(ctx, agent.UsageEvent{Model: model.Name, Usage: resp.Usage}); err != nil {
		return fmt.Errorf("counting the opening's tokens: %w", err)
	}
	if resp.Finish == agent.FinishLength {
		return errors.New("the opening was cut off at its length")
	}
	text, err := replyText(resp.Message.Text(), "")
	if err != nil {
		return fmt.Errorf("the opening: %w", err)
	}
	if heard() {
		return nil
	}
	seq, err := a.saying.say(ctx, openCall, text)
	if err != nil {
		return fmt.Errorf("saying the opening: %w", err)
	}
	if err := a.saying.told(ctx, seq, text, nil); err != nil {
		return fmt.Errorf("posting the opening: %w", err)
	}
	if run := a.lines.held(); run != nil {
		// A run that has ended has no request left to carry it.
		_ = run.Note(fmt.Sprintf(openSent, text))
	}
	return nil
}

// openPrompt is the conversation's last messages before the task, oldest
// first, then the task.
func openPrompt(input string, history []agent.Message) string {
	var b strings.Builder
	var said []string
	for i := len(history) - 1; i >= 0 && len(said) < openHistory; i-- {
		m := history[i]
		text := oneLine(m.Text())
		if text == "" || m.Role == agent.RoleUser && text == oneLine(input) {
			continue
		}
		who := "They"
		if m.Role == agent.RoleAssistant {
			who = "You"
		}
		said = append(said, who+": "+clipTo(text, openHistoryMax))
	}
	if len(said) > 0 {
		b.WriteString("Earlier in the conversation, oldest first:\n")
		for i := len(said) - 1; i >= 0; i-- {
			b.WriteString("- " + said[i] + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("They ask you now:\n" + clipTo(input, asideInputMax) + "\n\n" + openAsk)
	return b.String()
}
