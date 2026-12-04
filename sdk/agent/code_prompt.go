package agent

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

//go:embed code_prelude.js
var preludeBase string

// prelude is the JavaScript that defines a cell's tools: one binding a guest
// tool, and, when the run finds tools by search, the helpers that find,
// describe and call them. No SDK test runs it, as the SDK's runtime runs Go:
// the tests of a JavaScript engine's runtime do.
func prelude(guest []Tool, search string) string {
	var b strings.Builder
	b.WriteString(preludeBase)
	b.WriteString("const tools = Object.freeze({\n")
	for _, t := range guest {
		name, _ := json.Marshal(t.Name)
		fmt.Fprintf(&b, "  %s: __bind(%s),\n", name, name)
	}
	if search != "" {
		s, _ := json.Marshal(search)
		fmt.Fprintf(&b, "  search: __bind(%s),\n", s)
		fmt.Fprintf(&b, "  describe: (names) => __answer(%q, __call(%q, {names: Array.isArray(names) ? names : [names]})),\n",
			DescribeToolsName, DescribeToolsName)
		fmt.Fprintf(&b, "  call: (name, args) => __answer(name, __call(%q, {name: name, arguments: args === undefined ? {} : args})),\n",
			CallToolName)
	}
	b.WriteString("});\n")
	return b.String()
}

// codeListMax is the most of the prompt the list of a script's tools takes.
const codeListMax = 4096

// codeBlock is what the system prompt says about run_code: what a script is,
// and the tools it can call. searchDirect is a search tool the model is
// given as well.
func codeBlock(guest []Tool, search string, searchDirect bool, l CodeLimits) Content {
	var b strings.Builder
	b.WriteString("You can write scripts. run_code runs JavaScript: the body of an async function, whose return " +
		"value comes back to you with what it logged. Reach your tools from it, one call after another:\n")
	listed := 0
	var lines strings.Builder
	for _, t := range guest {
		line := "- " + jsAccess(t.Name) + "(" + argNames(t.Schema) + ")"
		if d := summaryOf(t.Description); d != "" {
			line += ": " + d
		}
		if lines.Len()+len(line)+1 > codeListMax {
			break
		}
		lines.WriteString(line + "\n")
		listed++
	}
	b.WriteString(lines.String())
	if rest := len(guest) - listed; rest > 0 {
		fmt.Fprintf(&b, "- and %d more", rest)
		if search != "" {
			b.WriteString(": tools.describe([name]) shows what one takes")
		}
		b.WriteString("\n")
	}
	switch {
	case search != "" && searchDirect:
		fmt.Fprintf(&b, "Call %s yourself to find tools, or from a script as tools.search(args). The %s and %s "+
			"named above are tools.describe(names) and tools.call(name, args) in a script, and a tool %s finds is "+
			"called from a script too.\n", search, DescribeToolsName, CallToolName, search)
	case search != "":
		fmt.Fprintf(&b, "The %s, %s and %s named above are tools.search(args), tools.describe(names) and "+
			"tools.call(name, args) in a script.\n", search, DescribeToolsName, CallToolName)
	}
	fmt.Fprintf(&b, "A result that is JSON comes back parsed, anything else as a string. A failed call throws a ToolError "+
		"you can catch. A script makes %d calls at most and runs for %s at most; the files a tool returns are not "+
		"passed on. Use run_code when a task takes several calls or a result is large and only part of it matters: "+
		"filter and combine in the script, and return only what you need.", l.CallsPerCell, l.Wall)
	return Content{Type: ContentText, Text: b.String()}
}

// jsAccess is how a script names a tool: tools.name, or tools["a-b"] for a
// name that is not an identifier.
func jsAccess(name string) string {
	if isIdentifier(name) {
		return "tools." + name
	}
	q, _ := json.Marshal(name)
	return "tools[" + string(q) + "]"
}

func isIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		letter := r == '_' || r == '$' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// argNames is a schema's properties as a call's argument, required first:
// {repo, state?}.
func argNames(schema json.RawMessage) string {
	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if json.Unmarshal(schema, &s) != nil || len(s.Properties) == 0 {
		return ""
	}
	names := make([]string, 0, len(s.Properties))
	for name := range s.Properties {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		ra, rb := slices.Contains(s.Required, a), slices.Contains(s.Required, b)
		switch {
		case ra && !rb:
			return -1
		case rb && !ra:
			return 1
		}
		return strings.Compare(a, b)
	})
	shown := make([]string, len(names))
	for i, n := range names {
		shown[i] = propName(n)
		if !slices.Contains(s.Required, n) {
			shown[i] += "?"
		}
	}
	return "{" + strings.Join(shown, ", ") + "}"
}

// propName is a property as the prompt names it. A schema is a server's
// words, so a name that is not an identifier is quoted, and a long one cut:
// nothing in it reads as a line of the prompt.
func propName(n string) string {
	n = clip(n, 64)
	if isIdentifier(n) {
		return n
	}
	q, _ := json.Marshal(n)
	return string(q)
}

// summaryOf is a description's first line, with no control character in it,
// as the prompt lists a tool.
func summaryOf(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return clip(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s), 160)
}
