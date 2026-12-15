package agent

import (
	"fmt"
	"slices"
)

type PatternName string

const (
	PatternReAct      PatternName = "react"
	PatternPlan       PatternName = "plan"
	PatternReWOO      PatternName = "rewoo"
	PatternReflection PatternName = "reflection"
	PatternCustom     PatternName = "custom"
)

type ModelRef struct {
	Name        string
	MaxTokens   int
	Temperature *float64
}

type Spec struct {
	Model              ModelRef
	Pattern            PatternName
	System             []Content
	Tools              []Tool
	Skills             []Skill
	MaxSteps           int
	SteerContinuations int
	OutputSchema       *OutputSchema
	Parser             bool
	ParserModel        ModelRef
	Session            Session
	// SaveCalls saves the transcript again once a response asks for tools,
	// before they run, so a run that dies during a call resumes knowing it
	// made it. The transcript then ends in calls without results: the caller
	// that resumes it closes them first, as a provider refuses a call left
	// unanswered. Off, a run that dies mid-step resumes from the step before.
	SaveCalls bool
	// Compaction keeps a long run's context small; nil leaves it off.
	Compaction *Compaction
	// Discovery holds tools found by search rather than sent up front; nil
	// sends every tool.
	Discovery *Discovery
	// Code puts the tools behind run_code, for scripts to call; nil leaves
	// it off. Any pattern runs with it.
	Code *CodeMode

	// codeNames is set by code mode on the spec a pattern runs: the tools
	// the model is not given, and the tool it finds tools with, so that a
	// direct call to one runs it (ScriptTool) or says where it is
	// (NoSuchTool). They are the run's: a pattern that runs a step with fewer
	// tools tells a tool it left out as the run has it.
	codeNames *codeNames
}

type codeNames struct {
	scripts map[string]scriptTool // each of a script's tools, by name
	search  string                // the tool that finds tools, empty when none
}

// scriptTool is one of a script's tools as the model may meet it: how a
// script calls it, and how a direct call runs it (directTool), nil for one
// that only a script calls.
type scriptTool struct {
	access string
	direct *Tool
}

// NoSuchTool is what a pattern tells the model of a call to a tool it was
// not given in this step, and could not run as ScriptTool. In code mode most
// tools are a script's, so it says how a script calls the one named, or how
// it calls a tool found by search.
func (s Spec) NoSuchTool(name string) string {
	if s.codeNames == nil {
		return fmt.Sprintf("there is no tool named %q available in this step", name)
	}
	if st, ok := s.codeNames.scripts[name]; ok {
		return fmt.Sprintf("%s is not called directly here: call it from %s, in a script, as %s",
			name, RunCodeToolName, st.access)
	}
	if s.codeNames.search != "" {
		return fmt.Sprintf("there is no tool named %q among your tools. A tool found with %s is called from %s, "+
			"in a script, as tools.call(name, args)", name, s.codeNames.search, RunCodeToolName)
	}
	return fmt.Sprintf("there is no tool named %q among your tools or a script's", name)
}

// ScriptTool is, in code mode, the tool a script reaches by name, for a
// pattern to run a call the model made to it directly rather than refuse
// it: models call tools they know by name, such as Bash and Read, whatever
// the prompt says. It is the tool as the run wrapped it, so the client's
// grants and approvals hold as they do for a script's call; a script's own
// limits (its calls, its time, the bridge's size) do not, as the call is not
// a script's. Its result, and its failure, end with a line that says how a
// script calls it. It is false outside code mode, for a name no script has,
// in a run that finds tools by search for describe_tools and call_tool (a
// found tool is a script's to call), and in a step whose tools leave out
// run_code, where no script runs either. A name it is false for is told with
// NoSuchTool.
func (s Spec) ScriptTool(name string) (Tool, bool) {
	if s.codeNames == nil || !slices.ContainsFunc(s.Tools, func(t Tool) bool { return t.Name == RunCodeToolName }) {
		return Tool{}, false
	}
	st, ok := s.codeNames.scripts[name]
	if !ok || st.direct == nil {
		return Tool{}, false
	}
	return *st.direct, true
}

func System(prompt string) []Content {
	return []Content{{Type: ContentText, Text: prompt, Cacheable: true}}
}
