package patterns

import (
	"context"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/codetest"
)

func toolNamed(tools []agent.Tool, name string) (agent.Tool, bool) {
	for _, tl := range tools {
		if tl.Name == name {
			return tl, true
		}
	}
	return agent.Tool{}, false
}

// discoveryCode is a code-mode run that finds tools with graph, which the
// caller keeps direct, holding one tool a script calls (lookup) and one
// found by search (refund).
func discoveryCode(c *counted) agent.Spec {
	s := codeSpec(agent.PatternReAct, c.tool("graph", `["refund"]`), c.tool("lookup", "found"))
	s.Discovery = &agent.Discovery{Search: "graph", Tools: []agent.Tool{big(c.tool("refund", "refunded"))}}
	s.Code.Direct = []string{"graph"}
	return s
}

// A search tool the caller keeps direct is the model's in code mode: it is
// given beside run_code, saying a tool it finds is a script's to call, and
// the call reaches it.
func TestTheModelSearchesItselfInCodeMode(t *testing.T) {
	t.Parallel()

	var c counted
	run := runCode(t, &codetest.Runtime{}, discoveryCode(&c), ask("refund"),
		answered(calling("graph", `{"query":"refund"}`)), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	tools := run.model.calls[0].Tools
	graph, ok := toolNamed(tools, "graph")
	if !ok {
		t.Fatalf("the model is not given graph: %v", tools)
	}
	if _, ok := toolNamed(tools, agent.RunCodeToolName); !ok {
		t.Fatal("the model is not given run_code")
	}
	if _, ok := toolNamed(tools, "lookup"); ok {
		t.Error("a script's tool is given to the model")
	}
	if !strings.Contains(graph.Description, "Call a tool it finds from run_code, in a script") {
		t.Errorf("graph's description does not say where a found tool is called: %q", graph.Description)
	}
	if got := toolText(run.result.Messages, "call_1"); got != `["refund"]` || c.n() != 1 {
		t.Errorf("graph answered %q after %d calls, want its result once", got, c.n())
	}
	if system := run.model.calls[0].System; !strings.Contains(system[len(system)-1].Text,
		"Call graph yourself to find tools, or from a script as tools.search(args)") {
		t.Error("the code block does not say the model searches itself")
	}
}

// Not named in Direct, the search tool is a script's alone: the SDK keeps
// nothing direct for its caller. A direct call to it runs it, and says how
// a script calls it.
func TestASearchToolNotKeptDirectIsAScriptsAlone(t *testing.T) {
	t.Parallel()

	var c counted
	s := discoveryCode(&c)
	s.Code.Direct = nil
	run := runCode(t, &codetest.Runtime{}, s, ask("refund"),
		answered(calling("graph", `{"query":"refund"}`)), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	if _, ok := toolNamed(run.model.calls[0].Tools, "graph"); ok {
		t.Error("the model is given a search tool its caller did not keep direct")
	}
	want := `["refund"]` + directNote("graph")
	if got := toolText(run.result.Messages, "call_1"); got != want || c.n() != 1 {
		t.Errorf("read %q after %d calls, want %q", got, c.n(), want)
	}
}

// A script still searches, as tools.search, through the same tool.
func TestAScriptStillSearchesWhenTheModelCanToo(t *testing.T) {
	t.Parallel()

	var c counted
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": func(_ context.Context, g codetest.Guest) (any, error) {
		return g.Call("graph", map[string]any{"query": "refund"})
	}}}
	run := runCode(t, rt, discoveryCode(&c), ask("refund"), answered(cell("c1", "go")), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	if got := cellResult(t, run.result.Messages, "c1"); got["value"] == nil || c.n() != 1 {
		t.Errorf("result = %v after %d calls, want graph's answer", got, c.n())
	}
	if prelude := rt.Cells()[0].Prelude; !strings.Contains(prelude, `search: __bind("graph")`) {
		t.Errorf("the prelude lacks tools.search:\n%s", prelude)
	}
}

// Without code mode the search tool's description is its own.
func TestTheSearchToolIsUnchangedWithoutCodeMode(t *testing.T) {
	t.Parallel()

	var c counted
	s := discoveryCode(&c)
	s.Code = nil
	run := runCode(t, &codetest.Runtime{}, s, ask("refund"), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	graph, ok := toolNamed(run.model.calls[0].Tools, "graph")
	if !ok || strings.Contains(graph.Description, "run_code") {
		t.Errorf("graph = %+v, want its own description", graph)
	}
}

// A tool found by search that the model calls directly is not run: it is
// told how a script calls a found one.
func TestADirectCallToAFoundToolSaysWhereItIs(t *testing.T) {
	t.Parallel()

	var c counted
	run := runCode(t, &codetest.Runtime{}, discoveryCode(&c), ask("refund"),
		answered(calling("refund", `{"repo":"x"}`)), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	want := `there is no tool named "refund" among your tools. A tool found with graph is called from run_code, in a script, as tools.call(name, args)`
	if got := toolText(run.result.Messages, "call_1"); got != want {
		t.Errorf("told %q, want %q", got, want)
	}
	if c.n() != 0 {
		t.Error("a found tool the model called directly was run")
	}
}

// Without code mode an unknown tool is told as it always was.
func TestAnUnknownToolWithoutCodeModeIsToldAsBefore(t *testing.T) {
	t.Parallel()

	var c counted
	run := runCode(t, &codetest.Runtime{}, spec(c.tool("lookup", "found")), ask("x"),
		answered(calling("nope", `{}`)), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	if got := toolText(run.result.Messages, "call_1"); got != `there is no tool named "nope" available in this step` {
		t.Errorf("told %q", got)
	}
}

// In a run that sends every tool, a search tool named in Direct is a direct
// tool like any other: no note, and no tools.search for a script.
func TestADirectSearchToolInARunThatSendsEveryToolIsPlain(t *testing.T) {
	t.Parallel()

	var c counted
	s := codeSpec(agent.PatternReAct, c.tool("graph", `[]`), c.tool("lookup", "found"))
	s.Code.Direct = []string{"graph"}
	rt := &codetest.Runtime{}
	run := runCode(t, rt, s, ask("x"), answered(calling("graph", `{"query":"x"}`)), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	graph, ok := toolNamed(run.model.calls[0].Tools, "graph")
	if !ok || strings.Contains(graph.Description, "run_code") {
		t.Fatalf("graph = %+v, want it given with its own description", graph)
	}
	if got := toolText(run.result.Messages, "call_1"); got != `[]` || c.n() != 1 {
		t.Errorf("graph answered %q after %d calls", got, c.n())
	}
}

// describe_tools and call_tool reach tools found by search, which only a
// script calls: called directly, they are told how a script calls them, and
// nothing is run.
func TestADirectCallToTheFindingHelpersIsRefused(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct{ tool, args, want string }{
		"call_tool":      {agent.CallToolName, `{"name":"refund","args":{"repo":"x"}}`, "call_tool is not called directly here: call it from run_code, in a script, as tools.call(name, args)"},
		"describe_tools": {agent.DescribeToolsName, `{"names":["refund"]}`, "describe_tools is not called directly here: call it from run_code, in a script, as tools.describe(names)"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var c counted
			s := discoveryCode(&c)
			s.Discovery.Search = "graph"
			run := runCode(t, &codetest.Runtime{}, s, ask("refund"),
				answered(calling(tc.tool, tc.args)), answered(text("done")))
			if run.err != nil {
				t.Fatalf("Run: %v", run.err)
			}
			if got := toolText(run.result.Messages, "call_1"); got != tc.want || c.n() != 0 {
				t.Errorf("read %q after %d calls, want %q", got, c.n(), tc.want)
			}
		})
	}
}
