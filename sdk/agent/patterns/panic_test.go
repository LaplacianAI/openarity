package patterns

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// A tool that panics, alone or beside another call, ends its run with a
// *agent.PanicError whose stack is the tool's own, and the process carries on.
func TestAToolsPanicFailsItsRunWithTheToolsStack(t *testing.T) {
	t.Parallel()

	boom := concurrent("boom", func(context.Context) (string, error) { panic("tool broke") })
	other := concurrent("other", func(context.Context) (string, error) {
		time.Sleep(10 * time.Millisecond)
		return "ok", nil
	})
	for name, call := range map[string]agent.Message{
		"alone":  askedFor("boom"),
		"beside": askedFor("other", "boom"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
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
		})
	}
}

// A planned run whose acting turn panics leaves nothing of its own running:
// the goroutine that renumbers its events ends with it. Not parallel, so no
// other test's plan is running.
func TestAPlanThatPanicsLeavesNoGoroutineBehind(t *testing.T) {
	boom := concurrent("boom", func(context.Context) (string, error) { panic("tool broke") })
	model := &fakeModel{turns: []turn{answered(text("1. Break.")), answered(askedFor("boom"))}}
	events := make(chan agent.Event, 64)

	func() {
		defer func() {
			if recover() == nil {
				t.Error("the plan returned; want the tool's panic")
			}
		}()
		_, _ = Plan().Run(t.Context(), agent.Input{Spec: planSpec(boom), Messages: ask("go"), Model: model, Events: events})
	}()

	buf := make([]byte, 1<<20)
	if all := string(buf[:runtime.Stack(buf, true)]); strings.Contains(all, "patterns.renumber") {
		t.Errorf("a renumbering goroutine outlived the plan:\n%s", all)
	}
}
