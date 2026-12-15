package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/sdk/agent/tools/mcp"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// The two SDKs' limits, which neither module sees both of, held together
// here, where both are built in.

// appInput is the size of an app event's large input, and appPage its
// page's hash.
const appInput = 1 << 20

var appPage = strings.Repeat("a", 64)

// rawAnswer is a tool's answer as CallTool hands it back, its text n
// characters of c, exactly size bytes as JSON.
func rawAnswer(t *testing.T, c string, size int) json.RawMessage {
	t.Helper()
	const head, tail = `{"content":[{"type":"text","text":"`, `"}]}`
	out := head + strings.Repeat(c, size-len(head)-len(tail)) + tail
	if len(out) != size {
		t.Fatalf("the answer is %d bytes, want %d", len(out), size)
	}
	return json.RawMessage(out)
}

func appFrame(result json.RawMessage) (string, error) {
	return stream.Frame(stream.Envelope{Seq: 1, RunID: uuid.NewString(), At: time.Now(), Event: stream.App{
		ToolCallID: "c1", Agent: "ops", App: "r:1", Server: "board", Tool: "show", Page: appPage,
		CSP:    json.RawMessage(`{"connectDomains":["https://api.example.com"]}`),
		Input:  json.RawMessage(`{"q":"` + strings.Repeat("y", appInput) + `"}`),
		Result: result,
	}})
}

// An app event carrying the most of a tool's answer CallTool hands back,
// beside a large input and a CSP, is written as one frame a stream Reader
// takes, when its text encodes as written.
func TestAnAppEventAtTheRawCapFitsAFrame(t *testing.T) {
	result := rawAnswer(t, "x", mcp.MaxRawBytes)
	frame, err := appFrame(result)
	if err != nil {
		t.Fatal(err)
	}
	env, err := stream.NewReader(strings.NewReader(frame)).Next()
	if err != nil {
		t.Fatalf("a %d-byte frame: %v", len(frame), err)
	}
	app, ok := env.Event.(stream.App)
	if !ok {
		t.Fatalf("read %T, want the app event", env.Event)
	}
	if len(app.Result) != len(result) {
		t.Errorf("its result is %d bytes, want %d", len(app.Result), len(result))
	}
}

// An answer under the raw cap as written can pass the frame limit encoded,
// as JSON escapes < sixfold: Frame refuses it, so the writer leaves the
// answer out rather than send a frame no Reader takes. A fifth of a frame
// of < is under the raw cap and past a frame once escaped.
func TestAnAppEventEscapedPastAFrameIsRefused(t *testing.T) {
	size := stream.MaxFrame / 5
	if size > mcp.MaxRawBytes {
		t.Fatalf("%d bytes is past the raw cap; the case is CallTool's, not the frame's", size)
	}
	_, err := appFrame(rawAnswer(t, "<", size))
	if !errors.Is(err, stream.ErrFrameTooLong) {
		t.Errorf("err = %v, want stream.ErrFrameTooLong", err)
	}
}
