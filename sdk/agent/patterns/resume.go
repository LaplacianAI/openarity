package patterns

import (
	"cmp"
	"context"
	"slices"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// An open turn is the end of a transcript a tool suspended: the model's
// calls, the results of those before the one that suspended, and the files
// they attached, if any.
type open struct {
	// results is where the turn's results end and the next goes.
	results int
	// files is the turn's files message, or -1.
	files int
	// calls are the ones left to make; asked, every call of the turn.
	calls, asked []agent.ToolCall
	// first is where the turn's results start.
	first int
}

// openTurn is the turn msgs ends in when some of its calls have no result.
// A turn whose every call is answered is not open: the model is next.
func openTurn(msgs []agent.Message) (open, bool) {
	i, files := len(msgs)-1, -1
	if i >= 0 && msgs[i].Role == agent.RoleUser && msgs[i].Attached {
		files = i
		i--
	}
	answered := map[string]bool{}
	for i >= 0 && msgs[i].Role == agent.RoleTool {
		answered[msgs[i].ToolCallID] = true
		i--
	}
	if i < 0 || msgs[i].Role != agent.RoleAssistant || len(msgs[i].ToolCalls) == 0 {
		return open{}, false
	}

	var calls []agent.ToolCall
	for _, call := range msgs[i].ToolCalls {
		if !answered[call.ID] {
			calls = append(calls, call)
		}
	}
	if len(calls) == 0 {
		return open{}, false
	}
	results := len(msgs)
	if files >= 0 {
		results = files
	}
	return open{results: results, files: files, calls: calls, asked: msgs[i].ToolCalls, first: i + 1}, true
}

// finishTurn makes an open turn's remaining calls, in order, and keeps the
// turn in the shape a provider takes: every result, in the order of the
// calls, then one message with everything the turn's tools attached. That
// message is the files attached before the suspension, then those after it,
// each named by its call; a provider takes them in any order.
func finishTurn(ctx context.Context, in agent.Input, byName map[string]agent.Tool,
	msgs []agent.Message, o open,
) ([]agent.Message, error) {
	results, attached, err := dispatch(ctx, in, byName, o.calls)

	out := slices.Concat(msgs[:o.results], results)
	inCallOrder(out[o.first:], o.asked)
	var parts []agent.Content
	if o.files >= 0 {
		parts = slices.Clone(msgs[o.files].Content)
	}
	if ctx.Err() == nil {
		if more, ok := agent.Attached(attached, o.calls); ok {
			parts = append(parts, more.Content...)
		}
	}
	if len(parts) > 0 {
		out = append(out, agent.Message{Role: agent.RoleUser, Content: parts, Attached: true})
	}
	return out, err
}

// inCallOrder sorts a turn's results into the order of its calls: those the
// turn made before it was suspended and those its resume made are mixed. A
// result for no call of the turn goes after the rest, in its order.
func inCallOrder(results []agent.Message, calls []agent.ToolCall) {
	at := make(map[string]int, len(calls))
	for i, c := range calls {
		at[c.ID] = i
	}
	rank := func(m agent.Message) int {
		if i, ok := at[m.ToolCallID]; ok {
			return i
		}
		return len(calls)
	}
	slices.SortStableFunc(results, func(a, b agent.Message) int { return cmp.Compare(rank(a), rank(b)) })
}
