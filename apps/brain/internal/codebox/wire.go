package codebox

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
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
	Compute time.Duration `json:"compute,omitempty"` // nanoseconds on the wire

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

// The sizes the wire carries. Each side refuses to write a line past
// maxMessage, so a line past it read is a broken peer.
const (
	maxMessage = 8 << 20
	maxArgs    = 4 << 20 // a call's arguments, refused in the child
	maxValue   = 1 << 20 // a script's returned value
	maxLogs    = 64 << 10
	maxTool    = 256     // a tool's name, as a script gives it
	maxText    = 4 << 10 // an error's message
	maxName    = 256     // an error's name, and its frame
)

// writeWithin is how long one line may take to write: a peer that reads
// nothing for that long is wedged.
const writeWithin = 2 * time.Second

var errTooLong = errors.New("the message is too large to send")

// encode is m as one line, without the HTML escaping json.Marshal adds,
// which would make a call's 4 MiB of "<" into 24 MiB.
func encode(m message) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	if b.Len() > maxMessage {
		return nil, errTooLong
	}
	return b.Bytes(), nil // Encode ends it with the newline
}

// newScanner reads whole lines up to maxMessage.
func newScanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxMessage+1)
	sc.Split(wholeLines)
	return sc
}

// wholeLines is bufio.ScanLines without a last line that no newline ends:
// what a peer was writing as it died is no message, and does not break the
// wire.
func wholeLines(data []byte, atEOF bool) (int, []byte, error) {
	if atEOF && bytes.IndexByte(data, '\n') < 0 {
		return len(data), nil, nil
	}
	return bufio.ScanLines(data, atEOF)
}
