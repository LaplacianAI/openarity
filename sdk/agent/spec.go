package agent

import "fmt"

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

	// codeNames is set by code mode on the spec a pattern runs: how a script
	// calls each tool the model is not given, and the tool it finds tools
	// with, so a call to one says where it is (NoSuchTool). They are the
	// run's: a pattern that runs a step with fewer tools tells a tool it left
	// out as the run has it.
	codeNames *codeNames
}

type codeNames struct {
	access map[string]string // how a script calls each of its tools
	search string            // the tool that finds tools, empty when none
}

// NoSuchTool is what a pattern tells the model of a call to a tool it was
// not given in this step. In code mode most tools are a script's, so it
// says how a script calls the one named, or how it calls a tool found by
// search.
func (s Spec) NoSuchTool(name string) string {
	if s.codeNames == nil {
		return fmt.Sprintf("there is no tool named %q available in this step", name)
	}
	if access, ok := s.codeNames.access[name]; ok {
		return fmt.Sprintf("%s is not called directly here: call it from %s, in a script, as %s",
			name, RunCodeToolName, access)
	}
	if s.codeNames.search != "" {
		return fmt.Sprintf("there is no tool named %q among your tools. A tool found with %s is called from %s, "+
			"in a script, as tools.call(name, args)", name, s.codeNames.search, RunCodeToolName)
	}
	return fmt.Sprintf("there is no tool named %q among your tools or a script's", name)
}

func System(prompt string) []Content {
	return []Content{{Type: ContentText, Text: prompt, Cacheable: true}}
}
