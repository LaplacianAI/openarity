// Command code runs one turn with code mode on: the model writes a script
// that lists the open issues, labels the two that are stale, and returns how
// many it labelled. Three tool calls, one model turn, and the model reads
// back a number instead of every issue.
//
//	go run ./examples/code
//
// The script runs in codetest.Runtime, which runs a Go function registered
// under the script's text: it shows the contract, not a sandbox. Against a
// real gateway the model writes its own JavaScript, which only a JavaScript
// engine (the brain's) can run.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/codetest"
	"github.com/LaplacianAI/openarity/sdk/agent/examples/gateway"
	"github.com/LaplacianAI/openarity/sdk/agent/models/openaicompat"
	"github.com/LaplacianAI/openarity/sdk/agent/patterns"
)

// script is what the stub model writes. The runtime below runs the Go
// function registered under exactly this text.
const script = `const issues = await tools.list_issues({repo: "openarity"})
const stale = issues.filter(i => i.days_open > 14)
for (const i of stale) await tools.add_label({number: i.number, label: "stale"})
return stale.length`

func main() {
	if err := attempt(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func attempt() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	source, _ := json.Marshal(map[string]string{"source": script})
	endpoint, shutdown := gateway.Resolve(
		gateway.ToolCall(agent.RunCodeToolName, string(source)).Thinking("Several calls; one script does them."),
		gateway.Answer("I labelled the 2 stale issues."),
	)
	defer shutdown()

	fmt.Printf("gateway  %s\nmodel    %s\n\n", endpoint.BaseURL, gateway.Model())

	engine := &codetest.Runtime{Scripts: map[string]codetest.Script{script: labelStale}}
	runner, err := agent.New(openaicompat.Factory(), patterns.ReActStreaming())
	if err != nil {
		return err
	}
	runner = runner.WithCode(engine)

	spec := agent.Spec{
		Model:    agent.ModelRef{Name: gateway.Model(), MaxTokens: 1024},
		Pattern:  agent.PatternReAct,
		System:   agent.System("You are a terse assistant who looks after a repository."),
		Tools:    []agent.Tool{listIssues(), addLabel()},
		MaxSteps: 5,
		// Any pattern runs with code mode; the limits have no defaults.
		Code: &agent.CodeMode{Limits: agent.CodeLimits{
			Wall: time.Minute, Compute: 10 * time.Second, Memory: 64 << 20,
			Source: 32 << 10, Output: 16 << 10, Bridge: 1 << 20,
			CallsPerCell: 50, CallsPerRun: 500,
		}},
	}
	msgs := []agent.Message{{
		Role:    agent.RoleUser,
		Content: []agent.Content{{Type: agent.ContentText, Text: "Label the issues open more than two weeks as stale."}},
	}}

	events := make(chan agent.Event, 64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = gateway.Report(events)
	}()
	result, err := runner.Run(ctx, spec, msgs, endpoint, events)
	close(events)
	<-done
	if err != nil {
		return err
	}
	gateway.Summary(result)
	return nil
}

// labelStale is the script above, in Go.
func labelStale(_ context.Context, g codetest.Guest) (any, error) {
	v, err := g.Call("list_issues", map[string]any{"repo": "openarity"})
	if err != nil {
		return nil, err
	}
	issues, _ := v.([]any)
	n := 0
	for _, i := range issues {
		issue, _ := i.(map[string]any)
		if days, _ := issue["days_open"].(float64); days > 14 {
			if _, err := g.Call("add_label", map[string]any{"number": issue["number"], "label": "stale"}); err != nil {
				return nil, err
			}
			n++
		}
	}
	return n, nil
}

func listIssues() agent.Tool {
	return agent.Tool{
		Name:        "list_issues",
		Description: "List a repository's open issues, with how many days each has been open.",
		Schema:      json.RawMessage(`{"type":"object","properties":{"repo":{"type":"string"}},"required":["repo"]}`),
		Invoke: func(context.Context, json.RawMessage) (string, error) {
			return `[{"number":71,"days_open":3},{"number":72,"days_open":20},{"number":75,"days_open":31}]`, nil
		},
	}
}

func addLabel() agent.Tool {
	return agent.Tool{
		Name:        "add_label",
		Description: "Add a label to an issue.",
		Schema: json.RawMessage(`{"type":"object","properties":{"number":{"type":"integer"},"label":{"type":"string"}},` +
			`"required":["number","label"]}`),
		Invoke: func(_ context.Context, args json.RawMessage) (string, error) {
			return "labelled " + string(args), nil
		},
	}
}
