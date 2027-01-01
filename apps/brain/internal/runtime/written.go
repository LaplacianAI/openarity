package runtime

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// An agent goes by what it sees itself do. In an older chat it wrote its steps in
// its answer, each with the chat's mark, and called look with none. Shown that, it
// does so again, where what it writes may be lost (computer.go). So a request shows
// each of these steps in the look that they were written beside, and none in words.

// stepsInLooks is msgs with the steps that were written in an answer where they
// are given now: in the steps of its look. An answer that called none, which ended
// its run, says what they were.
//
// A chat in which model wrote a step in a turn with thoughts of its own stays as it is,
// all of it: a provider may refuse thoughts once what they led to, or what they followed
// on, is another. No such turn comes to be in a chat that is shown this way, so what a
// chat is shown as does not change while it goes on.
func stepsInLooks(mark, model string, msgs []agent.Message) []agent.Message {
	if mark == "" || slices.ContainsFunc(msgs, func(m agent.Message) bool {
		return m.Reasoning != nil && len(m.Reasoning.Fields) > 0 && m.Reasoning.Model == model && strings.Contains(m.Text(), mark)
	}) {
		return msgs
	}
	out := slices.Clone(msgs)
	for i, m := range out {
		if m.Role != agent.RoleAssistant || !strings.Contains(m.Text(), mark) {
			continue
		}
		at := slices.IndexFunc(m.ToolCalls, func(c agent.ToolCall) bool { return c.Name == LookToolName })
		if at < 0 {
			words, _ := wordsOf(m.Text(), mark)
			out[i].Content = []agent.Content{textPart(words)}
			continue
		}
		words, steps := partedOf(m.Text(), mark)
		call, ok := withSteps(m.ToolCalls[at], steps)
		if !ok {
			continue
		}
		out[i].ToolCalls = slices.Clone(m.ToolCalls)
		out[i].ToolCalls[at] = call
		out[i].Content = nil
		if words != "" {
			out[i].Content = []agent.Content{textPart(words)}
		}
	}
	return out
}

// partedOf is an answer's words, and the steps in it.
func partedOf(answer, mark string) (words string, steps []string) {
	var said strings.Builder
	s := stepping{mark: mark}
	say, do := func(w string) { said.WriteString(w) }, func(step string) { steps = append(steps, step) }
	s.add(answer, say, do)
	s.end(say, do)
	return strings.TrimSpace(said.String()), steps
}

// withSteps is a look with steps before its own, as those of its answer were done
// first. It is not one whose arguments cannot be read.
func withSteps(call agent.ToolCall, steps []string) (agent.ToolCall, bool) {
	args := map[string]json.RawMessage{}
	if len(call.Arguments) > 0 && json.Unmarshal(call.Arguments, &args) != nil {
		return call, false
	}
	var own []string
	if raw, has := args["steps"]; has && json.Unmarshal(raw, &own) != nil {
		return call, false
	}
	all, err := json.Marshal(append(steps, own...))
	if err != nil {
		return call, false
	}
	if args == nil { // the arguments were null
		args = map[string]json.RawMessage{}
	}
	args["steps"] = all
	if call.Arguments, err = json.Marshal(args); err != nil {
		return call, false
	}
	return call, true
}
