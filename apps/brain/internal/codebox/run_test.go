package codebox

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/patterns"
)

// turns is a model that answers with the next turn each time it is asked.
type turns struct {
	mu   sync.Mutex
	next []agent.Message
	seen []agent.Request
}

func (m *turns) Complete(_ context.Context, req agent.Request) (agent.Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seen = append(m.seen, req)
	if len(m.next) == 0 {
		return agent.Response{}, errors.New("no more turns")
	}
	t := m.next[0]
	m.next = m.next[1:]
	return agent.Response{Message: t, Finish: agent.FinishStop}, nil
}

func (m *turns) Stream(context.Context, agent.Request) (agent.Stream, error) {
	return nil, errors.New("this model does not stream")
}

func script(id, source string) agent.Message {
	args, _ := json.Marshal(map[string]string{"source": source})
	return agent.Message{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{{ID: id, Name: agent.RunCodeToolName, Arguments: args}}}
}

// runScripts runs scripts through a runner with code mode on and the pool,
// then ends; it returns each run_code result the model read and the events.
func runScripts(t *testing.T, tools []agent.Tool, sources ...string) ([]map[string]any, []agent.Event) {
	t.Helper()
	p := newPool(t, Config{})
	model := &turns{}
	for i, s := range sources {
		model.next = append(model.next, script("call_"+string(rune('a'+i)), s))
	}
	model.next = append(model.next, agent.Message{Role: agent.RoleAssistant, Content: []agent.Content{{Type: agent.ContentText, Text: "done"}}})
	r, err := agent.New(func(agent.Endpoint) (agent.ModelClient, error) { return model, nil }, patterns.ReAct())
	if err != nil {
		t.Fatal(err)
	}
	limits := agent.CodeLimits{
		Wall: 30 * time.Second, Compute: 5 * time.Second, Memory: p.Memory(),
		Source: 32 << 10, Output: 16 << 10, Bridge: 1 << 20, CallsPerCell: 50, CallsPerRun: 500,
	}
	spec := agent.Spec{Model: agent.ModelRef{Name: "m"}, Pattern: agent.PatternReAct, MaxSteps: 10, Tools: tools, Code: &agent.CodeMode{Limits: limits}}
	events := make(chan agent.Event, 1024)
	msgs := []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: "go"}}}}
	res, err := r.WithCode(p).Run(t.Context(), spec, msgs, agent.Endpoint{BaseURL: "http://model"}, events)
	close(events)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var out []map[string]any
	for _, m := range res.Messages {
		if m.Role == agent.RoleTool {
			var v map[string]any
			if err := json.Unmarshal([]byte(m.Text()), &v); err != nil {
				t.Fatalf("a run_code result is not JSON: %q", m.Text())
			}
			out = append(out, v)
		}
	}
	var evs []agent.Event
	for e := range events {
		evs = append(evs, e)
	}
	return out, evs
}

func TestARunCallsItsToolsFromAScript(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var sent []string
	tools := []agent.Tool{
		{
			Name: "issues", Description: "Lists a repo's open issues.", Schema: json.RawMessage(`{"type":"object","properties":{"repo":{"type":"string"}}}`),
			Invoke: func(context.Context, json.RawMessage) (string, error) {
				return `[{"n":1,"title":"crash"},{"n":2,"title":"typo"},{"n":3,"title":"crash again"}]`, nil
			},
		},
		{
			Name: "label", Description: "Labels an issue.", Schema: json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}}}`),
			Invoke: func(_ context.Context, args json.RawMessage) (string, error) {
				mu.Lock()
				defer mu.Unlock()
				sent = append(sent, string(args))
				return "ok", nil
			},
		},
	}
	results, events := runScripts(t, tools, `
const open = await tools.issues({repo: "a/b"});
const crashes = open.filter(i => i.title.includes("crash"));
for (const i of crashes) await tools.label({n: i.n, label: "bug"});
console.log("labelled", crashes.length);
return crashes.map(i => i.n);`)

	value, _ := results[0]["value"].([]any)
	if len(results) != 1 || results[0]["status"] != "ok" || !slices.Equal(value, []any{1.0, 3.0}) || results[0]["logs"] != "labelled 2\n" {
		t.Fatalf("the cell = %v", results)
	}
	if !slices.Equal(sent, []string{`{"n":1,"label":"bug"}`, `{"n":3,"label":"bug"}`}) {
		t.Errorf("labels sent = %v", sent)
	}
	var nested []string
	for _, e := range events {
		if c, ok := e.(agent.ToolCallEvent); ok && c.ParentID == "call_a" {
			nested = append(nested, c.ID+" "+c.Name)
		}
	}
	if !slices.Equal(nested, []string{"call_a#1 issues", "call_a#2 label", "call_a#3 label"}) {
		t.Errorf("nested calls = %v", nested)
	}
}

// What a script sees is JavaScript's own and the SDK's guest API, nothing
// of the brain's.
func TestAScriptSeesOnlyTheBridge(t *testing.T) {
	t.Parallel()

	results, _ := runScripts(t, nil, `return Object.getOwnPropertyNames(globalThis).sort()`)
	got, _ := results[0]["value"].([]any)
	var names []string
	for _, n := range got {
		s, _ := n.(string)
		names = append(names, s)
	}
	ours := []string{"__call", "console", "print"}
	builtins := strings.Split("AggregateError,Array,ArrayBuffer,BigInt,BigInt64Array,BigUint64Array,Boolean,DataView,Date,Error,EvalError,Float16Array,Float32Array,Float64Array,Function,GoError,Infinity,Int16Array,Int32Array,Int8Array,Iterator,JSON,Map,Math,NaN,Number,Object,Promise,Proxy,RangeError,ReferenceError,Reflect,RegExp,Set,String,Symbol,SyntaxError,TypeError,URIError,Uint16Array,Uint32Array,Uint8Array,Uint8ClampedArray,WeakMap,WeakSet,decodeURI,decodeURIComponent,encodeURI,encodeURIComponent,escape,eval,globalThis,isFinite,isNaN,parseFloat,parseInt,undefined,unescape", ",")
	want := append(slices.Clone(builtins), ours...)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("globalThis has %v\nwant %v", names, want)
	}
}
