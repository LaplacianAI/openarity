package agent

import "testing"

// Every way a tool the step lacks is told, in code mode and out of it.
func TestNoSuchToolSaysWhereATool(t *testing.T) {
	t.Parallel()

	scripts := func(search string, names ...string) map[string]scriptTool {
		m := make(map[string]scriptTool, len(names))
		for _, n := range names {
			m[n] = scriptTool{access: scriptCall(n, search)}
		}
		return m
	}
	withSearch := &codeNames{search: "graph", scripts: scripts("graph", "lookup", "a-b", DescribeToolsName, CallToolName)}
	noSearch := &codeNames{scripts: scripts("", "lookup")}
	for _, tc := range []struct {
		name  string
		names *codeNames
		tool  string
		want  string
	}{
		{"out of code mode", nil, "nope", `there is no tool named "nope" available in this step`},
		{"a script's tool", withSearch, "lookup", "lookup is not called directly here: call it from run_code, in a script, as tools.lookup(args)"},
		{"a name that is no identifier", withSearch, "a-b", `a-b is not called directly here: call it from run_code, in a script, as tools["a-b"](args)`},
		{"describe_tools", withSearch, DescribeToolsName, "describe_tools is not called directly here: call it from run_code, in a script, as tools.describe(names)"},
		{"call_tool", withSearch, CallToolName, "call_tool is not called directly here: call it from run_code, in a script, as tools.call(name, args)"},
		{"a found tool", withSearch, "refund", `there is no tool named "refund" among your tools. A tool found with graph is called from run_code, in a script, as tools.call(name, args)`},
		{"nothing, with no search", noSearch, "refund", `there is no tool named "refund" among your tools or a script's`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := (Spec{codeNames: tc.names}).NoSuchTool(tc.tool); got != tc.want {
				t.Errorf("NoSuchTool(%q) = %q, want %q", tc.tool, got, tc.want)
			}
		})
	}
}
