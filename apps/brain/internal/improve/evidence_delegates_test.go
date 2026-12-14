package improve

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// eventful is a run's reads whose events are given.
type eventful struct {
	conversation
	events []db.RunEvent
}

func (e eventful) ListRunEvents(context.Context, db.ListRunEventsParams) ([]db.RunEvent, error) {
	return e.events, nil
}

// Delegates a turn asked for at once report in the order they end, so each
// result names the agent its call went to.
func TestADelegatesResultNamesItsAgent(t *testing.T) {
	t.Parallel()

	ev := func(kind, payload string) db.RunEvent { return db.RunEvent{Kind: kind, Payload: []byte(payload)} }
	r := eventful{events: []db.RunEvent{
		ev("tool_call", `{"id":"c1","name":"delegate","arguments":"{}"}`),
		ev("tool_call", `{"id":"c2","name":"delegate","arguments":"{}"}`),
		ev("delegated", `{"call_id":"c1","agent":"billing","run_id":"`+uuid.NewString()+`"}`),
		ev("delegated", `{"call_id":"c2","agent":"support","run_id":"`+uuid.NewString()+`"}`),
		ev("tool_result", `{"id":"c2","name":"delegate","output":"ticket closed"}`),
		ev("tool_result", `{"id":"c1","name":"delegate","output":"refunded"}`),
		ev("tool_result", `{"id":"c3","name":"Bash","output":"ok"}`),
	}}
	lines, _, err := traceOf(t.Context(), r, db.ListTreeRunsRow{ID: uuid.New(), AgentName: "lead"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  delegate to support returned: ticket closed",
		"  delegate to billing returned: refunded",
		"  Bash returned: ok",
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("the trace lacks %q: %q", want, lines)
		}
	}
}
