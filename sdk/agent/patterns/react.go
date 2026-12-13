package patterns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

func ReAct() agent.Pattern { return react{} }

func ReActStreaming() agent.Pattern { return react{stream: true} }

// aside marks a call a pattern makes for itself, a plan or a critique: what
// the model writes there is reasoning, not said to the person waiting. must is
// the tool such a call asks the model to call.
type react struct {
	stream, aside bool
	must          string
}

func (react) Name() agent.PatternName { return agent.PatternReAct }

func (l react) Run(ctx context.Context, in agent.Input) (agent.Result, error) {
	if in.Model == nil {
		return agent.Result{}, errors.New("no ModelClient was given, so there is nothing to call")
	}
	if in.Spec.MaxSteps <= 0 {
		return agent.Result{}, agent.ErrNoMaxSteps
	}

	byName := make(map[string]agent.Tool, len(in.Spec.Tools))
	for _, t := range in.Spec.Tools {
		byName[t.Name] = t
	}

	msgs := slices.Clone(in.Messages)
	result := agent.Result{Messages: msgs}

	// A run resumed in the middle of a turn, after a tool suspended it,
	// finishes that turn before the model is asked anything: a provider
	// refuses a conversation with a call left unanswered.
	if open, ok := openTurn(msgs); ok {
		var err error
		msgs, err = finishTurn(ctx, in, byName, msgs, open)
		result.Messages = msgs
		if err != nil {
			return result, err
		}
	}

	for step := 1; step <= in.Spec.MaxSteps; step++ {
		in.Emit(ctx, agent.StepEvent{Step: step})

		resp, err := l.call(ctx, in, msgs)
		if err != nil {
			return result, fmt.Errorf("step %d: %w", step, err)
		}

		result.Steps = step
		in.Emit(ctx, agent.UsageEvent{Model: in.Spec.Model.Name, Usage: resp.Usage})

		c, err := carryOn(ctx, in, msgs, resp, l.call)
		msgs = append(msgs, c.msgs...)
		result.Messages = msgs
		result.Output = c.text
		if err != nil {
			return result, fmt.Errorf("step %d: %w", step, err)
		}
		resp = c.last

		// A call cut off part-way is never run: it is answered, and the model
		// tries again with less in it.
		if resp.Finish == agent.FinishLength {
			msgs = append(msgs, answerCut(&msgs[len(msgs)-1])...)
			result.Messages = msgs
			continue
		}
		if len(resp.Message.ToolCalls) == 0 {
			return result, nil
		}

		answers, err := callTools(ctx, in, byName, resp.Message.ToolCalls)
		msgs = append(msgs, answers...)
		result.Messages = msgs
		if err != nil {
			return result, err
		}
	}

	return result, agent.ErrMaxSteps
}

func (l react) call(ctx context.Context, in agent.Input, msgs []agent.Message) (agent.Response, error) {
	req := agent.Request{
		Model:    in.Spec.Model,
		System:   in.Spec.System,
		Messages: msgs,
		Tools:    in.Spec.Tools,
		MustCall: l.must,
	}

	if !l.stream {
		resp, err := in.Model.Complete(ctx, req)
		if err != nil {
			return agent.Response{}, err
		}
		if r := resp.Message.Reasoning; r != nil && r.Text != "" {
			in.Emit(ctx, agent.ReasoningEvent{Delta: r.Text})
		}
		l.say(ctx, in, resp.Message.Text())
		return resp, nil
	}

	s, err := in.Model.Stream(ctx, req)
	if err != nil {
		return agent.Response{}, err
	}
	defer s.Close()

	var final *agent.Response
	for s.Next() {
		ev := s.Event()
		if ev.Reasoning != "" {
			in.Emit(ctx, agent.ReasoningEvent{Delta: ev.Reasoning})
		}
		l.say(ctx, in, ev.Text)
		if ev.Final != nil {
			final = ev.Final
		}
	}
	if err := s.Err(); err != nil {
		return agent.Response{}, err
	}
	if final == nil {
		return agent.Response{}, agent.ErrIncompleteStream
	}
	return *final, nil
}

// say emits what the model wrote: as text, or as reasoning in a call aside.
func (l react) say(ctx context.Context, in agent.Input, text string) {
	switch {
	case text == "":
	case l.aside:
		in.Emit(ctx, agent.ReasoningEvent{Delta: text})
	default:
		in.Emit(ctx, agent.TextEvent{Delta: text})
	}
}

// CallTools makes one turn's calls as the shipped patterns do, for a pattern
// of your own: Concurrent calls next to each other together, four at most,
// and any other call alone, in its place. It returns a tool message for each
// call answered, in call order, then one user message with the files they
// attached, if any. The error is a cancel, or a tool that suspended the run:
// the calls it left unanswered are the ones a resume makes.
func CallTools(ctx context.Context, in agent.Input, calls []agent.ToolCall) ([]agent.Message, error) {
	byName := make(map[string]agent.Tool, len(in.Spec.Tools))
	for _, t := range in.Spec.Tools {
		byName[t.Name] = t
	}
	return callTools(ctx, in, byName, calls)
}

// callTools is CallTools with the spec's tools already by name.
func callTools(ctx context.Context, in agent.Input, byName map[string]agent.Tool, calls []agent.ToolCall,
) ([]agent.Message, error) {
	results, attached, err := dispatch(ctx, in, byName, calls)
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

// together is how many of one batch's calls run at once; the rest start as
// others end. Four is the most delegates a turn has asked for at once.
const together = 4

// dispatch makes one turn's calls, in batches, in the order the model asked:
// calls next to each other whose tools are Concurrent are one batch, and run
// at the same time; any other call is a batch of its own, so it keeps its
// place. Results are in call order whatever order the calls end in. A
// cancelled context ends the turn at its batch, without the results of the
// calls it interrupted. A call whose tool suspended the run gets no result,
// and leaves the batches after it unmade; the rest of its own batch still
// ran, and keeps its results. Either way the error says which.
func dispatch(ctx context.Context, in agent.Input, byName map[string]agent.Tool, calls []agent.ToolCall,
) ([]agent.Message, map[string][]agent.Content, error) {
	var results []agent.Message
	attached := map[string][]agent.Content{}
	for start := 0; start < len(calls); {
		end := batchEnd(byName, calls, start)
		batch := calls[start:end]
		start = end

		outcomes := makeBatch(ctx, in, byName, batch)
		var suspended error
		for i, call := range batch {
			m := outcomes[i]
			switch {
			case m.interrupted:
			case m.suspended != nil:
				if suspended == nil {
					suspended = m.suspended
				}
			default:
				attached[call.ID] = m.attach
				results = append(results, agent.Message{
					Role:       agent.RoleTool,
					ToolCallID: call.ID,
					Content:    []agent.Content{{Type: agent.ContentText, Text: m.out}},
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

// batchEnd is where the batch that starts at calls[start] ends: past the
// calls that may run concurrently next to it, or past it alone.
func batchEnd(byName map[string]agent.Tool, calls []agent.ToolCall, start int) int {
	end := start + 1
	if !runsConcurrently(byName, calls[start]) {
		return end
	}
	for end < len(calls) && runsConcurrently(byName, calls[end]) {
		end++
	}
	return end
}

// runsConcurrently is whether call's tool lets it run beside others.
func runsConcurrently(byName map[string]agent.Tool, call agent.ToolCall) bool {
	t, ok := byName[call.Name]
	return ok && t.RunsConcurrently(call.Arguments)
}

// made is what one call came to: its result, or that a cancel interrupted
// it, or that its tool suspended the run.
type made struct {
	out         string
	attach      []agent.Content
	interrupted bool
	suspended   error
}

// makeBatch makes a batch's calls, at most together at a time, and returns
// once every one has ended, its outcomes in call order. A batch of one is
// made here, on the caller's goroutine. A tool that panics on another
// goroutine panics here, once the rest have ended, as it would have alone.
func makeBatch(ctx context.Context, in agent.Input, byName map[string]agent.Tool, batch []agent.ToolCall) []made {
	out := make([]made, len(batch))
	if len(batch) == 1 {
		out[0] = makeCall(ctx, in, byName, batch[0])
		return out
	}
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		panicky any
		turns   = make(chan struct{}, together)
	)
	for i, call := range batch {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if p := recover(); p != nil {
					mu.Lock()
					if panicky == nil {
						panicky = p
					}
					mu.Unlock()
				}
			}()
			select {
			case turns <- struct{}{}:
				defer func() { <-turns }()
			case <-ctx.Done():
				out[i] = made{interrupted: true}
				return
			}
			out[i] = makeCall(ctx, in, byName, call)
		}()
	}
	wg.Wait()
	if panicky != nil {
		panic(panicky)
	}
	return out
}

// makeCall makes one call and says so as it starts and as it ends.
func makeCall(ctx context.Context, in agent.Input, byName map[string]agent.Tool, call agent.ToolCall) made {
	// Events name the tool the model meant, not the call_tool it went through.
	shown := agent.Inner(call)
	in.Emit(ctx, agent.ToolCallEvent{ID: call.ID, Name: shown.Name, Arguments: shown.Arguments})

	started := time.Now()
	out, failure, attach, suspended := invoke(ctx, in.Spec, byName, call)
	if ctx.Err() != nil {
		return made{interrupted: true}
	}
	if suspended != nil {
		return made{suspended: suspended}
	}

	in.Emit(ctx, agent.ToolResultEvent{
		ID: call.ID, Name: shown.Name, Output: out,
		Err: failure, Duration: time.Since(started),
	})
	return made{out: out, attach: attach}
}

// invoke makes one call. A tool's failure is text the model reads; a
// suspension is not a failure, and comes back as an error of its own so that
// no pattern turns it into a result. A tool the step lacks is told as the
// spec says, which in code mode is where a script reaches it.
func invoke(ctx context.Context, spec agent.Spec, byName map[string]agent.Tool, call agent.ToolCall,
) (out, failure string, attach []agent.Content, suspended error) {
	t, ok := byName[call.Name]
	if !ok {
		return spec.NoSuchTool(call.Name), "unknown tool", nil, nil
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
	if failure := failureOf(err); failure != "" {
		return failure, failure, nil, nil
	}
	return result.Output, "", result.Attach, nil
}

// failureOf is a tool's error as the model reads it; empty for none.
func failureOf(err error) string {
	if err == nil {
		return ""
	}
	if s := err.Error(); s != "" {
		return s
	}
	return "the tool failed and said nothing about it"
}
