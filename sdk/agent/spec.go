package agent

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
	// Compaction keeps a long run's context small; nil leaves it off.
	Compaction *Compaction
	// Discovery holds tools found by search rather than sent up front; nil
	// sends every tool.
	Discovery *Discovery
	// Code puts the tools behind run_code, for scripts to call; nil leaves
	// it off. Any pattern runs with it.
	Code *CodeMode
}

func System(prompt string) []Content {
	return []Content{{Type: ContentText, Text: prompt, Cacheable: true}}
}
