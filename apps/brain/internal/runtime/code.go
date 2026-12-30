package runtime

import (
	"errors"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// errNoCodeSandbox is a run of an agent in code mode on a worker that has no
// code sandbox: too little memory for one child, or none started.
var errNoCodeSandbox = errors.New("this agent is in code mode, and this worker cannot run code: it has too little memory for the code sandbox")

// codeDirect are the tools the model is given beside run_code, as well as
// the SDK's own (its skills and read_output). Most a script never reaches:
// they talk to the person, hand over or show a file (a script drops a call's
// files), read the conversation back, or start a run, which does not belong
// in a timed script, or ask to remember, which is said to a person. graph
// only reads, so the model searches with it as it does out of code mode; in
// a run that finds tools by search, a script still finds them with it too,
// as tools.search.
var codeDirect = []string{
	// Their computer answers a call it reads on the run's stream, and a
	// script's own calls are not there.
	LookToolName,
	// What it reads and stops are calls that the model made itself.
	BehindToolName,
	DelegateToolName, ReplyToolName, ShowToolName, AskToolName, SendFileToolName,
	HistoryToolName, AttachmentsToolName, ReadAttachmentToolName,
	PlanToolName, BrowserScreenshotToolName, GraphToolName, RememberToolName,
}

// codeLimits are code mode's caps, constants until a benchmark shows better
// ones. A script's memory is its child's, so the sandbox's cap is the one.
func codeLimits(memory int64) agent.CodeLimits {
	return agent.CodeLimits{
		Wall: 5 * time.Minute, Compute: 10 * time.Second, Memory: memory,
		Source: 32 << 10, Output: 16 << 10, Bridge: 1 << 20,
		CallsPerCell: 50, CallsPerRun: 500,
	}
}

// WithCode lets an agent in code mode run: its runner runs scripts in a
// sandbox whose children each hold memory bytes. Without it such a run
// fails at its start, saying why.
func (b *Builder) WithCode(memory int64) *Builder {
	b.codeMemory = memory
	return b
}

// codeFor is an agent's code mode: nil when it is off.
func (b *Builder) codeFor(a db.Agent) (*agent.CodeMode, error) {
	switch {
	case !a.Code:
		return nil, nil
	case b.codeMemory <= 0:
		return nil, errNoCodeSandbox
	}
	return &agent.CodeMode{Limits: codeLimits(b.codeMemory), Direct: codeDirect}, nil
}
