package patterns

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// A tool that panics, alone or beside another call, ends its run with a
// *agent.PanicError whose stack is the tool's own, and the process carries on.
func TestAToolsPanicFailsItsRunWithTheToolsStack(t *testing.T) {
	t.Parallel()

	for name, call := range map[string]agent.Message{
		"alone":  askedFor("boom"),
		"beside": askedFor("other", "boom"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// The other call ends only once the tool has panicked, so the
			// panic reaching the run before it ended would be seen.
			booming := make(chan struct{})
			var otherEnded atomic.Bool
			boom := concurrent("boom", func(context.Context) (string, error) {
				close(booming)
				panic("tool broke")
			})
			other := concurrent("other", func(context.Context) (string, error) {
				<-booming
				otherEnded.Store(true)
				return "ok", nil
			})
			model := &fakeModel{turns: []turn{answered(call), answered(text("done"))}}
			r, err := agent.New(func(agent.Endpoint) (agent.ModelClient, error) { return model, nil }, ReAct())
			if err != nil {
				t.Fatal(err)
			}

			_, err = r.Run(t.Context(), spec(boom, other), ask("go"), agent.Endpoint{}, nil)

			var p *agent.PanicError
			if !errors.As(err, &p) || p.Value != "tool broke" {
				t.Fatalf("Run() = %v; want the tool's panic as a *agent.PanicError", err)
			}
			if !strings.Contains(string(p.Stack), "TestAToolsPanicFailsItsRunWithTheToolsStack") {
				t.Errorf("the stack is not the tool's own:\n%s", p.Stack)
			}
			if name == "beside" && !otherEnded.Load() {
				t.Error("the panic reached the run before the other call ended")
			}
		})
	}
}

// A planned run whose acting turn panics leaves nothing of its own running:
// the goroutine that renumbers its events ends with it. Not parallel, so no
// other test's goroutines come and go meanwhile.
func TestAPlanThatPanicsLeavesNoGoroutineBehind(t *testing.T) {
	boom := concurrent("boom", func(context.Context) (string, error) { panic("tool broke") })
	model := &fakeModel{turns: []turn{answered(text("1. Break.")), answered(askedFor("boom"))}}
	events := make(chan agent.Event, 64)
	before := runtime.NumGoroutine()

	func() {
		defer func() {
			if recover() == nil {
				t.Error("the plan returned; want the tool's panic")
			}
		}()
		_, _ = Plan().Run(t.Context(), agent.Input{Spec: planSpec(boom), Messages: ask("go"), Model: model, Events: events})
	}()

	// A goroutine that has ended may take a moment to leave the count.
	deadline := time.Now().Add(time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before {
		t.Errorf("%d goroutines outlived the plan", n-before)
	}
}

// An event that cannot be forwarded, a send on a closed channel, panics on the
// renumbering goroutine. It is raised again where the turn is drained, on the
// caller's goroutine, and the turn's later events never block meanwhile.
func TestAPanicForwardingAnEventIsRaisedWhereTheTurnIsDrained(t *testing.T) {
	t.Parallel()

	out := make(chan agent.Event)
	close(out)
	in, drain := renumber(t.Context(), out, 2)
	for range 100 { // more than the buffer holds
		in <- agent.StepEvent{Step: 1}
	}

	defer func() {
		raised := recover()
		if raised == nil {
			t.Error("drain returned; want the forwarding goroutine's panic")
			return
		}
		if p, ok := raised.(*agent.PanicError); !ok || !strings.Contains(fmt.Sprint(p.Value), "closed channel") {
			t.Errorf("drain raised %v; want the closed channel's panic as a *agent.PanicError", raised)
		}
	}()
	drain()
}

// A turn that panics while an event cannot be forwarded raises its own panic:
// the forwarding one, which comes second, does not replace it.
func TestAPlansTurnKeepsItsPanicOverAForwardingOne(t *testing.T) {
	t.Parallel()

	out := make(chan agent.Event)
	close(out)
	boom := concurrent("boom", func(context.Context) (string, error) { panic("tool broke") })
	model := &fakeModel{turns: []turn{answered(askedFor("boom"))}}

	defer func() {
		raised := recover()
		if raised == nil {
			t.Error("the turn returned; want the tool's panic")
			return
		}
		if p, ok := raised.(*agent.PanicError); !ok || p.Value != "tool broke" {
			t.Errorf("raised %v; want the tool's own panic, not the forwarding one", raised)
		}
	}()
	_, _ = plan{}.act(t.Context(), agent.Input{Events: out, Model: model}, spec(boom), ask("go"))
}

// CallTools raises a tool's panic as an *agent.PanicError with the tool's
// stack whether the tool ran alone or beside others, and it unwraps to the
// tool's own error.
func TestCallToolsRaisesAToolsPanicTheSameWayAloneOrBeside(t *testing.T) {
	t.Parallel()

	broke := errors.New("tool broke")
	boom := concurrent("boom", func(context.Context) (string, error) { panic(broke) })
	other := concurrent("other", func(context.Context) (string, error) { return "ok", nil })
	for name, calls := range map[string][]agent.ToolCall{
		"alone":  askedFor("boom").ToolCalls,
		"beside": askedFor("other", "boom").ToolCalls,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				p, ok := recover().(*agent.PanicError)
				if !ok || !errors.Is(p, broke) || !strings.Contains(string(p.Stack), "TestCallToolsRaisesAToolsPanicTheSameWayAloneOrBeside") {
					t.Errorf("raised %v; want the tool's panic as a *agent.PanicError with its stack", p)
				}
			}()
			_, _ = CallTools(t.Context(), agent.Input{Spec: spec(boom, other)}, calls)
		})
	}
}
