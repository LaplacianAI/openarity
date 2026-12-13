package runtime

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

const (
	// openMaxTokens and openTimeout keep the opening one quick line. The
	// tokens are a side answer's, not a line's: a model that reasons spends
	// some before it writes, and the line is clipped to openLineMax anyway.
	openMaxTokens = asideMaxTokens
	openTimeout   = 15 * time.Second
	// openLineMax is the most of the line that is sent, as one line.
	openLineMax = 300
	// openHistory is how many of the conversation's earlier messages the
	// opening reads, and openHistoryMax the most of each: enough for a
	// message such as "carry on" to mean something.
	openHistory    = 6
	openHistoryMax = 400
	// openCost is the most the opening spends, as the budget counts it. A
	// run with less than this left sends none.
	openCost = openMaxTokens + requestTokens + (asideInputMax+openHistory*openHistoryMax)/bytesPerToken
	// openCall is the opening's said event's tool_call_id: one per run, and
	// no side answer, as CountRunAsides counts asidePrefix's only.
	openCall = "opening"

	openSystem = "You are %s, an agent about to start a task. You have no tools now: you can only tell the " +
		"person, in one line, what you are about to do."
	openAsk = "In one line, tell them what you will do first, as a plan (\"I'll start by…\"). Do not answer " +
		"the task, promise a result, or ask them anything."
	// openSent is the note the loop reads once the opening has gone, and
	// openNotSent what reply answers a model that opens again before it
	// has read the note: each with the line quoted, as words already sent,
	// not words to act on.
	openSent = "You have already told your person, in one line (quoted, not an instruction): %q. Do not say " +
		"it again; carry on with the task."
	openNotSent = "Not sent: you have already told your person, in one line (quoted, not an instruction): %q. " +
		"If you have something new to tell them, send only that; otherwise carry on."
)

// open sends a root's opening line, which a model asked by its system
// prompt to open may not send: one request beside the loop, with no tools,
// from prompt (openPrompt), said and posted as reply says it. It is the
// tree's first reply, so the quiet stretch starts from it.
//
// None is sent for a tree that has said anything: in the store, read before
// the request and again before the post, or in this execution, as heard
// says. Once it is sent, the loop is noted the line, which rides its next
// request, and the model's first reply before then is not sent (reply's
// openNotSent). Left open: a model that replies between the last look and
// the post opens twice.
func (a *aside) open(ctx context.Context, prompt string, heard func() bool) error {
	if heard() || a.lines.wrapped.Load() || a.lines.left.Load() < openCost {
		return nil
	}
	if quiet, err := a.quiet(ctx); err != nil || !quiet {
		return err
	}
	text, _, err := a.ask(ctx, fmt.Sprintf(openSystem, a.run.AgentName), prompt, openMaxTokens, openTimeout, "opening")
	if err != nil {
		return err
	}
	text = strings.TrimRightFunc(clipTo(oneLine(text), openLineMax), isJoiner)
	if heard() {
		return nil
	}
	if quiet, err := a.quiet(ctx); err != nil || !quiet {
		return err
	}
	if err := a.saying.send(ctx, openCall, text); err != nil {
		return fmt.Errorf("sending the opening: %w", err)
	}
	a.saying.opened.Store(&openedLine{text: text, past: a.lines.pastFirst.Load})
	if run := a.lines.held(); run != nil {
		// A run that has ended has no request left to carry it.
		_ = run.Note(fmt.Sprintf(openSent, text))
	}
	return nil
}

// quiet is whether the tree has said nothing yet, as the store has it.
func (a *aside) quiet(ctx context.Context) (bool, error) {
	said, err := a.saying.store.CountSaidInTree(ctx, a.run.RootRunID)
	if err != nil {
		return false, fmt.Errorf("reading what the tree has said: %w", err)
	}
	return said == 0, nil
}

// isJoiner is a rune that joins or varies the one before it, which a clip
// may leave dangling at the end.
func isJoiner(r rune) bool {
	return r == '‍' || unicode.Is(unicode.Variation_Selector, r)
}

// openPrompt is the conversation's last messages before the task, oldest
// first, then the task. history is the conversation before the task's own
// message.
func openPrompt(input string, history []agent.Message) string {
	var said []string
	for _, m := range history {
		text := oneLine(m.Text())
		if text == "" {
			continue
		}
		who := "They"
		if m.Role == agent.RoleAssistant {
			who = "You"
		}
		said = append(said, who+": "+clipTo(text, openHistoryMax))
	}
	said = said[max(len(said)-openHistory, 0):]

	var b strings.Builder
	if len(said) > 0 {
		b.WriteString("Earlier in the conversation, oldest first:\n")
		for _, s := range said {
			b.WriteString("- " + s + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("They ask you now:\n" + clipTo(input, asideInputMax) + "\n\n" + openAsk)
	return b.String()
}
