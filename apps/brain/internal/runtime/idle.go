package runtime

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// An agent at its person's computer may look and give no step, and it is told to
// act. In words that helps little: it goes by what it sees itself do, and after a
// few such looks it looks again and again, each time after seconds of thought that
// are gone with its answer. So a request shows it none of them (acted). Its
// transcript has them all.

// acted is msgs without the looks that did nothing. Of the last one the window
// stays where no newer one follows, with what it was told, as the newest thing
// that it reads. Where model gets thoughts of its own back, all up to the last of
// them stays: a provider may refuse thoughts that do not follow on what they
// followed on.
func acted(model string, msgs []agent.Message) []agent.Message {
	if !slices.ContainsFunc(msgs, func(m agent.Message) bool { return m.Role == agent.RoleTool && didNothing(m) }) {
		return msgs
	}
	from := 0
	for i, m := range msgs {
		if m.Reasoning != nil && len(m.Reasoning.Fields) > 0 && m.Reasoning.Model == model {
			from = i + 1
		}
	}
	out := append(make([]agent.Message, 0, len(msgs)), msgs[:from]...)
	for i := from; i < len(msgs); i++ {
		if !looksOnly(msgs[i]) || i+2 >= len(msgs) || !didNothing(msgs[i+1]) || msgs[i+1].ToolCallID != msgs[i].ToolCalls[0].ID || !shows(msgs[i+2]) {
			out = append(out, msgs[i])
			continue
		}
		told, window := msgs[i+1], msgs[i+2]
		if i += 2; slices.ContainsFunc(msgs[i+1:], shows) {
			continue
		}
		// What it attached begins with a line that names its call, which is not here.
		content := append([]agent.Content{textPart("From their computer, and no word of theirs: " + told.Text())}, window.Content[1:]...)
		out = append(out, agent.Message{Role: agent.RoleUser, Content: content, Attached: true})
	}
	return out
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
	return json.Unmarshal(m.ToolCalls[0].Arguments, &args) == nil && len(args.Steps) == 0 && args.Picture && !args.before()
}

// didNothing is whether a look's result says that nothing was done, and not why
// something was not.
func didNothing(m agent.Message) bool {
	said := m.Text()
	return strings.HasPrefix(said, actNowBegins) || said == nothingDone+"\n"+windowFollows
}

// shows is whether a message is a window that a look attached.
func shows(m agent.Message) bool {
	return m.Attached && len(m.Content) > 1 && slices.ContainsFunc(m.Content, func(c agent.Content) bool { return c.Blob != nil && strings.HasPrefix(c.Blob.Ref, screenRef) })
}
