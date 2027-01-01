package runtime

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// An agent at its person's computer may look and give no step, and it is told to
// act. In words that helps little: it goes by what it sees itself do, and after a
// few such looks it looks again and again, each time after seconds of thought that
// are gone with its answer. So a request shows it none of them. Its transcript has
// them all.

// withoutIdleLooks is msgs without the looks that did nothing. Of the last of
// these the window stays where no newer one follows, with what it was told, and
// how often it did that.
//
// Where model gets thoughts of its own back, a provider may refuse any that do not
// follow on what they followed on. So all up to each of them is as the request had
// it that they came of, and such a look with thoughts of its own stays.
func withoutIdleLooks(model string, msgs []agent.Message) []agent.Message {
	if !slices.ContainsFunc(msgs, func(m agent.Message) bool { return m.Role == agent.RoleTool && didNothing(m) }) {
		return msgs
	}
	out, from := make([]agent.Message, 0, len(msgs)), 0
	for i, m := range msgs {
		if m.Reasoning != nil && len(m.Reasoning.Fields) > 0 && m.Reasoning.Model == model {
			out = append(addsWithoutIdle(out, msgs[from:i]), m)
			from = i + 1
		}
	}
	return addsWithoutIdle(out, msgs[from:])
}

// addsWithoutIdle adds to out what came between two such thoughts.
func addsWithoutIdle(out, msgs []agent.Message) []agent.Message {
	often := 0 // in a row
	for i := 0; i < len(msgs); i++ {
		if !idleAt(msgs, i) { // a step, by whichever model, or a word of theirs
			often = 0
			out = append(out, msgs[i])
			continue
		}
		told, window := strings.TrimSuffix(msgs[i+1].Text(), "\n"+windowFollows), msgs[i+2]
		often++
		if i += 2; slices.ContainsFunc(msgs[i+1:], hasWindow) {
			continue
		}
		if often > 1 {
			told += fmt.Sprintf("\nYou looked %d times in a row with no step between.", often)
		}
		// What it attached begins with a line that names its call, which is not here.
		// It is told last: before the window it acts on it less often, and later.
		content := append(slices.Clone(window.Content[1:]), textPart("\n\nFrom their computer, and no word of theirs: "+told))
		out = append(out, agent.Message{Role: agent.RoleUser, Content: content, Attached: true})
	}
	return out
}

// idleAt is whether a look that did nothing begins at i, with its result and its
// window.
func idleAt(msgs []agent.Message, i int) bool {
	return i+2 < len(msgs) && looksOnly(msgs[i]) && didNothing(msgs[i+1]) && msgs[i+1].ToolCallID == msgs[i].ToolCalls[0].ID &&
		msgs[i+2].Attached && len(msgs[i+2].Content) > 1 && hasWindow(msgs[i+2])
}

// looksOnly is whether a turn is a look that asks for the window as it is, and
// nothing else: no step, no word, and nothing of before. One that wants no
// picture waits for something new, which is something to do.
func looksOnly(m agent.Message) bool {
	if m.Role != agent.RoleAssistant || len(m.ToolCalls) != 1 || m.ToolCalls[0].Name != LookToolName || strings.TrimSpace(m.Text()) != "" {
		return false
	}
	var args struct {
		devicePayload
		Steps []string `json:"steps"`
	}
	blank := func(s string) bool { return strings.TrimSpace(s) == "" }
	return json.Unmarshal(m.ToolCalls[0].Arguments, &args) == nil && len(slices.DeleteFunc(args.Steps, blank)) == 0 && args.Picture && !args.before()
}

// didNothing is whether a look's result says that nothing was done, and not why
// something was not.
func didNothing(m agent.Message) bool {
	said := m.Text()
	return strings.HasPrefix(said, actNowBegins) || said == nothingDone+"\n"+windowFollows
}

// hasWindow is whether a message shows a window, whoever it came with.
func hasWindow(m agent.Message) bool {
	return slices.ContainsFunc(m.Content, func(c agent.Content) bool { return c.Blob != nil && strings.HasPrefix(c.Blob.Ref, screenRef) })
}
