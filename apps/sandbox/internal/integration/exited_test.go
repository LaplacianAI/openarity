package integration

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type roomState struct {
	State       string `json:"state"`
	ExitCode    int    `json:"exit_code"`
	OutOfMemory bool   `json:"out_of_memory"`
	Output      string `json:"output"`
}

func (e *env) state(id string) roomState {
	e.t.Helper()
	status, b := e.api("GET", "/v1/rooms/"+id, nil)
	if status != 200 {
		e.t.Fatalf("state = %d %s", status, b)
	}
	var st roomState
	if err := json.Unmarshal(b, &st); err != nil {
		e.t.Fatalf("state %s: %v", b, err)
	}
	return st
}

// A server whose command exits as it starts ends the shim, and so the room:
// sandboxd says so, with what the server printed. Blanking the room's
// secrets is the brain's, so its output here still holds them.
func TestARoomWhoseServerExitsSaysHowWithItsOutput(t *testing.T) {
	e := setup(t, "")

	running, _ := e.room(nil)
	if st := e.state(running); st.State != "running" {
		t.Fatalf("a room that sleeps is %+v, want running", st)
	}

	id, _ := e.room(nil, "sandbox", "shim", "--", "sh", "-c",
		`echo "error: no such package mail-mcp-typo" >&2; echo "SECRET=$SECRET" >&2; exit 3`)
	var st roomState
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if st = e.state(id); st.State == "exited" {
			break
		}
	}
	if st.State != "exited" || st.ExitCode == 0 || st.OutOfMemory {
		t.Fatalf("the room is %+v, want exited with a failing code", st)
	}
	for _, want := range []string{"error: no such package mail-mcp-typo", "SECRET=s3", "initializing the MCP server"} {
		if !strings.Contains(st.Output, want) {
			t.Errorf("output %q lacks %q", st.Output, want)
		}
	}
}
