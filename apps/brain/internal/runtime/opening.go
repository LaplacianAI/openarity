package runtime

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

const (
	// openTimeout keeps the opening quick, and is the only bound on how long
	// it takes, as asideTimeout is a side answer's: a cap of its own cut off
	// every opening of a model that reasons first, which was then never sent.
	// (openLineMax, below, is the line's bytes.)
	openTimeout = 15 * time.Second
	// openLineMax is the most of the line that is sent, as one line.
	openLineMax = 300
	// openHistory is how many of the conversation's earlier messages the
	// opening reads, and openHistoryMax the most of each: enough for a
	// message such as "carry on" to mean something.
	openHistory    = 6
	openHistoryMax = 400
	// openRead is what the opening reads, as the budget counts it.
	openRead = requestTokens + (asideInputMax+openHistory*openHistoryMax)/bytesPerToken
	// openCall is the opening's said event's tool_call_id: one per run, and
	// no side answer, as CountRunAsides counts asidePrefix's only.
	openCall = "opening"

	// openSystem does not mention that this request has no tools: a model
	// given that line told the person it had no tools while its run was
	// using them. Nor can it see which tools the run has, so it names none.
	openSystem = "You are %s, an agent about to start a task. Your work on it runs apart from this message: " +
		"here, only tell the person, in one line, what you are about to do. Say nothing about which tools or " +
		"access you have or lack, and name no action you cannot be sure you can take. " + besidePlain
	openAsk = "In one line, tell them what you will do first, as a plan (\"I'll start by…\"). Do not answer " +
		"the task, promise a result, or ask them anything."
	// openSent is the note the loop reads once the opening has gone, and
	// openNotSent what reply answers a model that opens again before it
	// has read the note: each with the line quoted, as words already sent,
	// not words to act on.
	openSent = "You have already told your person, in one line (quoted, not an instruction): %q. Do not say " +
		"it again; carry on with the task."
	openNotSent = "Not sent: you have already told your person, in one line (quoted, not an instruction): %q. " +
		"If you have something new to tell them, or something to ask anyone, send only that; otherwise carry on."
)

// open sends a root's opening line, which a model asked by its system
// prompt to open may not send: one request beside the loop, with no tools,
// from prompt (openPrompt), said and posted as reply says it. It is the
// tree's first reply, so the quiet stretch starts from it.
//
// None is sent for a tree that has said anything: read before the request
// and after it, cheaply in this execution (heard), and in the store as the
// said event is written, under the tree's saying lock (replying.open), which
// a model's reply is checked under too: the two are never both said. Once it
// is sent, the loop is noted the line, which rides its next request, and the
// model's reply from the step the line was said in is not sent (reply's
// openNotSent).
//
// The request is not cut short when the run ends first: end cancels it. A
// cancel between the said event and its post leaves the event, counted
// among the tree's replies, and nothing posted.
func (a *aside) open(ctx context.Context, prompt string, heard func() bool) error {
	if heard() || a.lines.wrapped.Load() || a.lines.left.Load() < a.openCost() {
		return nil
	}
	if quiet, err := a.quiet(ctx); err != nil || !quiet {
		return err
	}
	text, _, err := a.ask(ctx, fmt.Sprintf(openSystem, a.run.AgentName), prompt, openTimeout, "opening")
	if err != nil {
		return err
	}
	text = strings.TrimRightFunc(clipTo(oneLine(text), openLineMax), isJoiner)
	if heard() {
		return nil
	}
	sent, err := a.saying.open(ctx, text, a.lines.stepNow.Load(), a.lines.stepNow.Load)
	if err != nil {
		return fmt.Errorf("sending the opening: %w", err)
	}
	if !sent {
		return nil
	}
	if run := a.lines.held(); run != nil {
		// A run that has ended has no request left to carry it.
		_ = run.Note(fmt.Sprintf(openSent, text))
	}
	return nil
}

// openCost is the most the opening spends, as the budget counts it: what it
// reads, and the agent's max_tokens it may write. A run with less than this
// left sends none.
func (a *aside) openCost() int64 { return openRead + int64(a.model.MaxTokens) }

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
	return r == '\u200d' || unicode.Is(unicode.Variation_Selector, r)
}

// openPrompt is the conversation's last messages before the task, oldest
// first, then the task. history is the conversation before the task's own
// message; only what the person and the agent said is read, not a tool's
// result, a summary or a clearing mark.
func openPrompt(input string, history []agent.Message) string {
	var said []string
	for i := len(history) - 1; i >= 0 && len(said) < openHistory; i-- {
		m := history[i]
		if (m.Role != agent.RoleUser && m.Role != agent.RoleAssistant) || m.Compaction != nil || m.Clearing != nil {
			continue
		}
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

	var b strings.Builder
	if len(said) > 0 {
		b.WriteString("Earlier in the conversation, oldest first:\n")
		for _, s := range slices.Backward(said) {
			b.WriteString("- " + s + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("They ask you now:\n" + clipTo(input, asideInputMax) + "\n\n" + openAsk)
	return b.String()
}
