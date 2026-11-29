package codebox

import (
	"encoding/json"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// message is one line between the brain and a child. Cell is the pool's
// own number for the cell, never the run_code call's id, which two runs can
// share at once.
type message struct {
	Kind kind   `json:"k"`
	Cell uint64 `json:"i,omitempty"`

	// cell
	Source  string        `json:"src,omitempty"`
	Prelude string        `json:"pre,omitempty"`
	Start   int64         `json:"start,omitempty"` // Unix ms: the script's Date
	Seed    int64         `json:"seed,omitempty"`
	Compute time.Duration `json:"cpu,omitempty"`

	// call
	Tool string          `json:"t,omitempty"`
	Args json.RawMessage `json:"a,omitempty"`

	// result
	OK   bool   `json:"ok,omitempty"`
	Text string `json:"text,omitempty"`
	Err  string `json:"e,omitempty"`

	// done
	Status agent.CellStatus   `json:"st,omitempty"`
	Value  json.RawMessage    `json:"v,omitempty"`
	Logs   string             `json:"logs,omitempty"`
	Error  *agent.ScriptError `json:"err,omitempty"`
}

type kind string

const (
	kindReady  kind = "ready"  // child: it holds its limits and reads cells
	kindCell   kind = "cell"   // brain: run this script
	kindResult kind = "result" // brain: what a call returned
	kindStop   kind = "stop"   // brain: the cell's time or run is over
	kindCall   kind = "call"   // child: make this call
	kindDone   kind = "done"   // child: the script ended
)

// The sizes the wire carries. A line past maxMessage is a broken child; the
// child keeps what it sends under it.
const (
	maxMessage = 8 << 20
	maxArgs    = 4 << 20 // a call's arguments, refused in the child
	maxValue   = 1 << 20 // a script's returned value
	maxLogs    = 64 << 10
)
