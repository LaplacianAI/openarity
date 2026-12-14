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
// result names the agent its call went to, and only that call's result does.
func TestADelegatesResultNamesItsAgent(t *testing.T) {
	t.Parallel()

	ev := func(kind, payload string) db.RunEvent { return db.RunEvent{Kind: kind, Payload: []byte(payload)} }
	handed := func(call, agent string) db.RunEvent {
		return ev("delegated", `{"call_id":"`+call+`","agent":"`+agent+`","run_id":"`+uuid.NewString()+`"}`)
	}
	for _, c := range []struct {
		name   string
		events []db.RunEvent
		want   []string
		absent []string
	}{
		{
			name: "two at once, ending out of order",
			events: []db.RunEvent{
				ev("tool_call", `{"id":"c1","name":"delegate","arguments":"{}"}`),
				ev("tool_call", `{"id":"c2","name":"delegate","arguments":"{}"}`),
				handed("c1", "billing"), handed("c2", "support"),
				ev("tool_result", `{"id":"c2","name":"delegate","output":"ticket closed"}`),
				ev("tool_result", `{"id":"c1","name":"delegate","output":"refunded"}`),
			},
			want: []string{"  delegate to support returned: ticket closed", "  delegate to billing returned: refunded"},
		},
		{
			name: "an id a later turn reuses",
			events: []db.RunEvent{
				handed("c1", "billing"),
				ev("tool_result", `{"id":"c1","name":"delegate","output":"refunded"}`),
				ev("tool_result", `{"id":"c1","name":"Bash","output":"ok"}`),
			},
			want:   []string{"  delegate to billing returned: refunded", "  Bash returned: ok"},
			absent: []string{"  Bash to billing returned: ok"},
		},
		{
			name: "no id, or no child started",
			events: []db.RunEvent{
				handed("", "billing"),
				ev("tool_result", `{"name":"delegate","output":"no id"}`),
				ev("tool_result", `{"id":"c9","name":"delegate","error":"no agent in this team is named \"x\""}`),
			},
			want: []string{"  delegate returned: no id", `  delegate failed: no agent in this team is named "x"`},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			lines, _, err := traceOf(t.Context(), eventful{events: c.events}, db.ListTreeRunsRow{ID: uuid.New(), AgentName: "lead"})
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range c.want {
				if !slices.Contains(lines, want) {
					t.Errorf("the trace lacks %q: %q", want, lines)
				}
			}
			for _, bad := range c.absent {
				if slices.Contains(lines, bad) {
					t.Errorf("the trace has %q", bad)
				}
			}
		})
	}
}
