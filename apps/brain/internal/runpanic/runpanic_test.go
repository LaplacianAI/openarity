package runpanic

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// errOwn stands in for an error the brain sorts a run by.
var errOwn = errors.New("nothing new to do")

// A panic is sealed the same way whatever it panicked with: the result says
// nothing of the value and unwraps to none of it, so it reads as no other
// error, and the log keeps the value and the stack.
func TestSealKeepsWhatARunPanickedWithInTheLogAlone(t *testing.T) {
	for name, value := range map[string]any{
		"text":        "SELECT secret FROM vault",
		"unreachable": &url.Error{Op: "Post", URL: "https://internal.example/v1", Err: errors.New("refused")},
		"model":       &agent.ModelError{Status: 401},
		"max steps":   agent.ErrMaxSteps,
		"own error":   errOwn,
	} {
		t.Run(name, func(t *testing.T) {
			var logged bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logged, nil))

			got := Seal(t.Context(), logger, "Run panicked", agent.NewPanicError(value), "run", "r1")

			if !errors.Is(got, ErrPanicked) {
				t.Fatalf("Seal() = %v; want ErrPanicked itself", got)
			}
			var unreachable *url.Error
			var model *agent.ModelError
			if errors.Is(got, agent.ErrMaxSteps) || errors.Is(got, errOwn) || errors.As(got, &unreachable) || errors.As(got, &model) {
				t.Errorf("the sealed error still reads as what it panicked with")
			}
			var line map[string]any
			if err := json.Unmarshal(logged.Bytes(), &line); err != nil {
				t.Fatalf("log line: %v\n%s", err, logged.String())
			}
			if line["msg"] != "Run panicked" || line["level"] != "ERROR" || line["run"] != "r1" ||
				line["panic"] != fmt.Sprint(value) || !strings.Contains(fmt.Sprint(line["stack"]), "runpanic_test.go") {
				t.Errorf("logged %v; want the panic, its stack and the caller's attributes", line)
			}
		})
	}
}

// An error that is no panic is handed back as it was, and nothing is logged.
func TestSealLeavesAnyOtherErrorAlone(t *testing.T) {
	var logged bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logged, nil))
	for _, err := range []error{nil, errOwn} {
		if got := Seal(t.Context(), logger, "Run panicked", err); !errors.Is(got, err) {
			t.Errorf("Seal(%v) = %v; want it as it was", err, got)
		}
	}
	if logged.Len() != 0 {
		t.Errorf("logged %s; want nothing", logged.String())
	}
}
