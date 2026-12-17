package patterns

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

func Plan() agent.Pattern { return plan{} }

func PlanStreaming() agent.Pattern { return plan{stream: true} }

type plan struct{ stream bool }

func (plan) Name() agent.PatternName { return agent.PatternPlan }

var ErrPlanCalledATool = errors.New("the planning turn called a tool, but the planning request offered none")

var planning = agent.Content{
	Type: agent.ContentText,
	Text: "First, write a short numbered plan for what you will do. Do not do it yet.",
}

func (l plan) Run(ctx context.Context, in agent.Input) (agent.Result, error) {
	if in.Model == nil {
		return agent.Result{}, errors.New("no ModelClient was given, so there is nothing to call")
	}
	if in.Spec.MaxSteps < 2 {
		return agent.Result{}, fmt.Errorf("%w: this pattern plans before it acts, so it needs at least two", agent.ErrNoMaxSteps)
	}

	// Resumed after a tool suspended it: the plan is already in the
	// transcript, and the turn it stopped in is ReAct's to finish.
	if _, ok := openTurn(in.Messages); ok {
		spec := in.Spec
		spec.MaxSteps--
		return react{stream: l.stream}.Run(ctx, agent.Input{
			Spec: spec, Messages: in.Messages, Model: in.Model, Events: in.Events,
		})
	}

	in.Emit(ctx, agent.StepEvent{Step: 1})

	ask := in
	ask.Spec.System = append(slices.Clone(in.Spec.System), planning)
	ask.Spec.Tools = nil

	resp, err := react{stream: l.stream, aside: true}.call(ctx, ask, in.Messages)
	if err != nil {
		return agent.Result{}, fmt.Errorf("planning: %w", err)
	}
	in.Emit(ctx, agent.UsageEvent{Model: in.Spec.Model.Name, Usage: resp.Usage})

	c, err := carryOn(ctx, ask, in.Messages, resp, react{stream: l.stream, aside: true}.call)
	if err != nil {
		return agent.Result{
			Messages: append(slices.Clone(in.Messages), c.msgs...),
			Output:   c.text,
			Usage:    resp.Usage,
			Steps:    1,
		}, fmt.Errorf("planning: %w", err)
	}
	if len(c.last.Message.ToolCalls) > 0 {
		return agent.Result{Steps: 1, Usage: resp.Usage}, ErrPlanCalledATool
	}

	msgs := append(slices.Clone(in.Messages), c.msgs...)

	spec := in.Spec
	spec.MaxSteps--

	result, err := l.act(ctx, in, spec, msgs)
	result.Steps++

	return result, err
}

// act runs the plan's ReAct turn, its events renumbered past the planning
// step. The renumbering ends however the turn does, a panic included.
func (l plan) act(ctx context.Context, in agent.Input, spec agent.Spec, msgs []agent.Message) (agent.Result, error) {
	events, drain := renumber(ctx, in.Events, 1)
	ended := false
	defer func() {
		if ended {
			drain()
			return
		}
		// The turn is panicking: its panic is the one raised, and one
		// forwarding an event, which drain would raise, would replace it.
		defer func() { _ = recover() }()
		drain()
	}()
	result, err := react{stream: l.stream}.Run(ctx, agent.Input{
		Spec:     spec,
		Messages: msgs,
		Model:    in.Model,
		Events:   events,
	})
	ended = true
	return result, err
}

func renumber(ctx context.Context, out chan<- agent.Event, offset int) (chan agent.Event, func()) {
	if out == nil {
		return nil, func() {}
	}

	in := make(chan agent.Event, 64)
	done := make(chan struct{})
	// A panic forwarding an event, a send on a closed channel, is raised
	// again on the caller's goroutine by drain, where the run recovers it;
	// meanwhile what the turn still sends is read and dropped, so it never
	// blocks.
	var raised *agent.PanicError

	go func() {
		defer close(done)
		defer func() {
			if p := recover(); p != nil {
				raised = agent.NewPanicError(p)
				for range in {
				}
			}
		}()
		for e := range in {
			if s, ok := e.(agent.StepEvent); ok {
				e = agent.StepEvent{Step: s.Step + offset}
			}

			select {
			case out <- e:
			case <-ctx.Done():
				return
			}
		}
	}()

	return in, func() {
		close(in)
		<-done
		if raised != nil {
			panic(raised)
		}
	}
}
