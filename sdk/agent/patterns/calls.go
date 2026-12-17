package patterns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// CallTools makes one turn's calls as the shipped patterns do, for a pattern
// of your own: Concurrent calls next to each other together, CallsAtOnce at
// most, and any other call alone, in its place. It returns a tool message for
// each call answered, in call order, then one user message with the files
// they attached, if any.
//
// The error is a cancel, or a tool that suspended the run: the calls it left
// unanswered are the ones a resume makes. A cancelled turn returns no files
// message: what the calls it answered attached is not kept, and a resume,
// which makes only the rest, does not bring it back.
//
// Events are in call order as calls start, but a batch's results are said as
// its calls end, so a batch's call and result events interleave.
//
// A context already cancelled makes no call. A cancel that lands as a call
// starts may still let it start, on the cancelled context.
//
// A tool that panics panics here as an *agent.PanicError, alone or beside
// others, once the rest of its batch has ended: its Error says what the tool
// panicked with, its Stack where, and it unwraps to the tool's own panic when
// that was an error. Of several, the earliest call's is raised.
func CallTools(ctx context.Context, in agent.Input, calls []agent.ToolCall) ([]agent.Message, error) {
	return callTools(ctx, in, toolsOf(in.Spec), calls)
}

// callTools is CallTools with the spec's tools already found.
func callTools(ctx context.Context, in agent.Input, box toolbox, calls []agent.ToolCall,
) ([]agent.Message, error) {
	results, attached, err := dispatch(ctx, in, box, calls)
	// After every result: a provider wants each call answered before
	// anything else is said. A suspended turn keeps what its earlier calls
	// attached here too, and a resume puts the rest before it.
	if ctx.Err() == nil {
		if files, ok := agent.Attached(attached, calls); ok {
			results = append(results, files)
		}
	}
	return results, err
}

// toolbox is the tools a turn's calls are made with: the step's, by name,
// and in code mode a script's tool the model called directly
// (Spec.ScriptTool), unless the calls are a plan's.
type toolbox struct {
	spec   agent.Spec
	byName map[string]agent.Tool
	plan   bool
}

// toolsOf is the toolbox of a step that runs spec.
func toolsOf(spec agent.Spec) toolbox {
	byName := make(map[string]agent.Tool, len(spec.Tools))
	for _, t := range spec.Tools {
		byName[t.Name] = t
	}
	return toolbox{spec: spec, byName: byName}
}

// planned is the toolbox for a plan's calls, which run only the tools the
// plan was offered: a plan is not a direct call, so a script's tool it names
// is told where it is, and is not run.
func (b toolbox) planned() toolbox {
	b.plan = true
	return b
}

// find is the tool a call by name runs.
func (b toolbox) find(name string) (agent.Tool, bool) {
	if t, ok := b.byName[name]; ok {
		return t, true
	}
	if b.plan {
		return agent.Tool{}, false
	}
	return b.spec.ScriptTool(name)
}

// CallsAtOnce is how many of one batch's calls run at once; the rest start,
// in order, as others end. Four is the most delegates a turn has asked for at
// once. It holds per turn, not per run: a delegate whose own turn asks for
// four more runs them beside its siblings, so nested delegates multiply it.
// A caller that runs work of its own beside a turn's, as a resume taking
// back a run's delegates does, can hold itself to the same number.
const CallsAtOnce = 4

// dispatch makes one turn's calls, in batches, in the order the model asked:
// calls next to each other whose tools are Concurrent are one batch, and run
// at the same time; any other call is a batch of its own, so it keeps its
// place. Results are in call order whatever order the calls end in. A
// cancelled context ends the turn at its batch, without the results of the
// calls it interrupted. A call whose tool suspended the run gets no result,
// and leaves the batches after it unmade; the rest of its own batch still
// ran, and keeps its results. Either way the error says which.
func dispatch(ctx context.Context, in agent.Input, box toolbox, calls []agent.ToolCall,
) ([]agent.Message, map[string][]agent.Content, error) {
	var results []agent.Message
	attached := map[string][]agent.Content{}
	for start := 0; start < len(calls); {
		end := batchEnd(start, len(calls), func(i int) bool { return runsConcurrently(box, calls[i]) })
		batch := calls[start:end]
		start = end

		outcomes := runBatch(ctx, in, box, batch)
		var suspended error
		for i, call := range batch {
			o := outcomes[i]
			switch {
			case o.interrupted:
			case o.suspended != nil:
				if suspended == nil {
					suspended = o.suspended
				}
			default:
				attached[call.ID] = o.attach
				results = append(results, agent.Message{
					Role:       agent.RoleTool,
					ToolCallID: call.ID,
					Content:    []agent.Content{{Type: agent.ContentText, Text: o.out}},
				})
			}
		}
		if err := ctx.Err(); err != nil {
			return results, attached, err
		}
		if suspended != nil {
			return results, attached, suspended
		}
	}
	return results, attached, nil
}

// batchEnd is where the batch that starts at start ends, of n in all: past
// the items next to it that join it, or past it alone when it joins nothing.
// joins says whether item i may run beside the batch's items before it; for
// the first item, whether it may run beside any.
func batchEnd(start, n int, joins func(i int) bool) int {
	end := start + 1
	if !joins(start) {
		return end
	}
	for end < n && joins(end) {
		end++
	}
	return end
}

// runsConcurrently is whether call's tool lets it run beside others.
func runsConcurrently(box toolbox, call agent.ToolCall) bool {
	t, ok := box.find(call.Name)
	return ok && t.RunsConcurrently(call.Arguments)
}

// outcome is what one call came to: its result, or that a cancel interrupted
// it, or that its tool suspended the run.
type outcome struct {
	out         string
	attach      []agent.Content
	interrupted bool
	suspended   error
}

// runBatch makes a batch's calls and returns once every one has ended, their
// outcomes in call order. A context already cancelled makes no call. A batch
// of one is made here, on the caller's goroutine, exactly as a call made
// alone. A larger one starts its calls in call order, CallsAtOnce at most at
// a time, each once a slot is free; a cancel starts no more, and the calls
// not started are interrupted. A tool that panics on another goroutine panics
// here, once the rest have ended, as an *agent.PanicError with the tool's own
// stack; of several, the earliest call's. Whatever ends it, it returns only
// once every call it started has ended, so no tool runs on past its turn.
func runBatch(ctx context.Context, in agent.Input, box toolbox, batch []agent.ToolCall) []outcome {
	out := make([]outcome, len(batch))
	if ctx.Err() != nil {
		interrupt(out)
		return out
	}
	if len(batch) == 1 {
		shown := announce(ctx, in, batch[0])
		out[0] = answerOrRaise(ctx, in, box, batch[0], shown)
		return out
	}
	var (
		wg     sync.WaitGroup
		panics = make([]*agent.PanicError, len(batch))
		slots  = make(chan struct{}, CallsAtOnce)
	)
	// An event that cannot be sent panics in announce, here, with calls
	// still running: they end before the panic goes on, and that panic is
	// the one raised, not any of theirs.
	defer wg.Wait()
	for i, call := range batch {
		if !takeSlot(ctx, slots) {
			interrupt(out[i:])
			break
		}
		shown := announce(ctx, in, call)
		wg.Add(1)
		go func() {
			ended := false
			defer wg.Done()
			defer func() { <-slots }()
			defer func() {
				if p := recover(); p != nil {
					panics[i] = agent.NewPanicError(p)
				} else if !ended {
					// The tool's goroutine was ended under it, by
					// runtime.Goexit: it answered nothing, and says so.
					out[i] = stopped(ctx, in, call, shown)
				}
			}()
			out[i] = answer(ctx, in, box, call, shown)
			ended = true
		}()
	}
	wg.Wait()
	for _, p := range panics {
		if p != nil {
			panic(p)
		}
	}
	return out
}

// answerOrRaise is answer for a call made on the caller's goroutine: a tool
// that panics panics on as an *agent.PanicError, as one beside others does.
func answerOrRaise(ctx context.Context, in agent.Input, box toolbox, call, shown agent.ToolCall) outcome {
	defer func() {
		if p := recover(); p != nil {
			panic(agent.NewPanicError(p))
		}
	}()
	return answer(ctx, in, box, call, shown)
}

// interrupt marks outcomes as calls a cancel kept from starting.
func interrupt(outs []outcome) {
	for i := range outs {
		outs[i] = outcome{interrupted: true}
	}
}

// takeSlot waits for a free slot, and is false, holding none, once ctx is
// done. It looks at ctx before and after: a select with a free slot and a
// done ctx picks either at random, and a cancel can land after the first look
// as a slot frees. A cancel that lands after the second look, as the call
// starts, may still let it start, on the cancelled context: no look closes
// that window.
func takeSlot(ctx context.Context, slots chan struct{}) bool {
	if ctx.Err() != nil {
		return false
	}
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	if ctx.Err() != nil {
		<-slots
		return false
	}
	return true
}

// announce says a call is starting, naming the tool the model meant, not the
// call_tool it went through, and returns the call as it was said.
func announce(ctx context.Context, in agent.Input, call agent.ToolCall) agent.ToolCall {
	shown := agent.Inner(call)
	in.Emit(ctx, agent.ToolCallEvent{ID: call.ID, Name: shown.Name, Arguments: shown.Arguments})
	return shown
}

// answer makes a call that was announced, and says so as it ends.
func answer(ctx context.Context, in agent.Input, box toolbox, call, shown agent.ToolCall) outcome {
	started := time.Now()
	out, failure, attach, suspended := invoke(ctx, box, call)
	if ctx.Err() != nil {
		return outcome{interrupted: true}
	}
	if suspended != nil {
		return outcome{suspended: suspended}
	}

	in.Emit(ctx, agent.ToolResultEvent{
		ID: call.ID, Name: shown.Name, Output: out,
		Err: failure, Duration: time.Since(started),
	})
	return outcome{out: out, attach: attach}
}

// stoppedWithoutAnswer is the result of a call whose tool ended its own
// goroutine rather than return.
const stoppedWithoutAnswer = "the tool stopped without answering"

// stopped is the outcome of a call whose tool ended its goroutine.
func stopped(ctx context.Context, in agent.Input, call, shown agent.ToolCall) outcome {
	if ctx.Err() != nil {
		return outcome{interrupted: true}
	}
	in.Emit(ctx, agent.ToolResultEvent{ID: call.ID, Name: shown.Name, Output: stoppedWithoutAnswer, Err: stoppedWithoutAnswer})
	return outcome{out: stoppedWithoutAnswer}
}

// invoke makes one call. A tool's failure is text the model reads; a
// suspension is not a failure, and comes back as an error of its own so that
// no pattern turns it into a result. In code mode a script's tool that the
// model called directly runs, rather than being refused. Any other tool the
// step lacks is told as the spec says.
func invoke(ctx context.Context, box toolbox, call agent.ToolCall,
) (out, failure string, attach []agent.Content, suspended error) {
	t, ok := box.find(call.Name)
	if !ok {
		return box.spec.NoSuchTool(call.Name), "unknown tool", nil, nil
	}
	if !json.Valid(call.Arguments) {
		return "the arguments were not valid JSON; call the tool again with corrected arguments", "invalid arguments", nil, nil
	}

	result, callable, err := t.Call(agent.WithToolCallID(ctx, call.ID), call.Arguments)
	if !callable {
		return fmt.Sprintf("the tool %q cannot be called here", call.Name), "tool has no implementation", nil, nil
	}
	if errors.Is(err, agent.ErrSuspended) {
		return "", "", nil, err
	}
	if failure := agent.FailureText(err); failure != "" {
		return failure, failure, nil, nil
	}
	return result.Output, "", result.Attach, nil
}
