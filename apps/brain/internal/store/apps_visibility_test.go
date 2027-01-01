package store

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// notOffered is every query that reads mcp_tools and offers no tool to a
// run, the model or a proposal for one, so need not leave out a tool only an
// app calls; each says why.
var notOffered = map[string]string{
	"UpsertMCPTool":        "discovery's write, which stores the visibility",
	"DeleteMCPToolsNotIn":  "discovery's delete",
	"GetMCPTool":           "one tool by id, for the API and a grant's check",
	"GetMCPToolByName":     "an app's call, which checks the visibility itself",
	"ListMCPToolsByServer": "the server's tools as an admin sees them, visibility included",
	"ListServersUsedBy":    "how many tools a server has, as an admin sees it",
	"ListToolsUsedBy":      "the tools set apart from their server, an app's too, as its call is asked for as well",
	"SetToolUsedBy":        "whether the tool set apart is one the server has",
	"ClearToolUsedBy":      "whether the tool put back is one the server has",
	"ListToolsKeptFrom":    "what is taken from a run's reach, never added to it",
	"ListGraphEntities":    "the graph's projection; what a run may reach is ListTeamReach's",
}

// modelOnly is the predicate that keeps a tool only an app calls from a run.
var modelOnly = regexp.MustCompile(`ui_visibility IS NULL OR 'model' = ANY\s*\(\w+\.ui_visibility\)`)

// Every query that offers a run its tools, or a proposal tools to grant,
// leaves out a tool only an app calls: a query added without it would offer
// one to the model.
func TestEveryQueryOfferingToolsLeavesOutAppOnlyTools(t *testing.T) {
	t.Parallel()

	files, err := filepath.Glob(filepath.Join("queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no queries: %v", err)
	}
	var checked []string
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for name, body := range queriesIn(string(raw)) {
			if !regexp.MustCompile(`\bmcp_tools\b`).MatchString(body) {
				continue
			}
			checked = append(checked, name)
			if _, ok := notOffered[name]; ok {
				continue
			}
			if !modelOnly.MatchString(body) {
				t.Errorf("%s reads mcp_tools and does not leave out tools only an app calls; add the predicate, or name it in notOffered with why", name)
			}
		}
	}
	for name := range notOffered {
		if !slices.Contains(checked, name) {
			t.Errorf("notOffered names %s, which reads no mcp_tools any more", name)
		}
	}
}

// queriesIn is each sqlc query in a file by its name, its SQL without
// comments.
func queriesIn(file string) map[string]string {
	out := map[string]string{}
	name := ""
	var body strings.Builder
	flush := func() {
		if name != "" {
			out[name] = body.String()
		}
		body.Reset()
	}
	for line := range strings.SplitSeq(file, "\n") {
		trimmed := strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(trimmed, "-- name:"); ok {
			flush()
			name = strings.Fields(rest)[0]
			continue
		}
		if code, _, _ := strings.Cut(line, "--"); strings.TrimSpace(code) != "" {
			body.WriteString(code + "\n")
		}
	}
	flush()
	return out
}
