package runs

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

const (
	childInStream    = "7e1f0c2a-3b4d-4e5f-8a6b-9c0d1e2f3a4b"
	promptedInStream = "2a9b8c7d-6e5f-4a3b-9c1d-0e2f4a6b8c0d"
)

// A root that hands work to the background: its report read, a request its
// delegate puts to the person, and the root parked for its delegates.
func backgroundStream() string {
	return frameOf("1", "started", `{"agent":"lead","model":"m","pattern":"react","tools":["delegate"]}`) +
		frameOf("2", "approval_prompted", `{"approval_id":"`+promptedInStream+`","run":"`+childInStream+`","agent":"researcher","tool":"mail__send","code":"K7QM"}`) +
		frameOf("3", "waiting", `{"reason":"delegates","said":"The researcher is on it."}`) +
		frameOf("4", "reported", `{"run_id":"`+childInStream+`","agent":"researcher","call_id":"c1"}`) +
		frameOf("5", "finished", `{"status":"succeeded"}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
}

// A follower sees who asks from the background and how to answer, that the
// run waits for its delegates and not for them, and where each report was read.
func TestTheTranscriptShowsWorkInTheBackground(t *testing.T) {
	clitest.Routes(t, sampleRoutes(backgroundStream()))

	out, err := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	if err != nil {
		t.Fatalf("runs events: %v\n%s", err, out)
	}
	for _, want := range []string{
		"? researcher, in the background, needs approval · mail__send",
		"reply K7QM in chat",
		"`oa approvals approve platform " + promptedInStream + "`",
		"⏸ waiting for its delegates in the background",
		"The researcher is on it.",
		"↩ read researcher's report (call c1)",
		"`oa runs get platform " + childInStream + "`",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("transcript is missing %q:\n%s", want, out)
		}
	}
	for _, raw := range []string{"approval_prompted", "reported {", "waiting for a person"} {
		if strings.Contains(out, raw) {
			t.Errorf("the transcript says %q:\n%s", raw, out)
		}
	}
}

// Each wait says what it waits for.
func TestEveryWaitSaysWhatItWaitsFor(t *testing.T) {
	for reason, want := range map[string]string{
		"approval":  "⏸ waiting for a person to answer",
		"question":  "⏸ waiting for the person's answer",
		"sandbox":   "⏸ waiting for room in the sandbox",
		"delegates": "⏸ waiting for its delegates in the background",
	} {
		clitest.Routes(t, sampleRoutes(frameOf("1", "waiting", `{"reason":"`+reason+`"}`)+frameOf("", "end", `{"status":"succeeded"}`)))
		out, err := clitest.Execute(t, commands, "runs", "events", "platform", runID)
		if err != nil {
			t.Fatalf("runs events: %v\n%s", err, out)
		}
		if !strings.Contains(out, want) {
			t.Errorf("%s: transcript is missing %q:\n%s", reason, want, out)
		}
	}
}

// A delegate in the background says so, and a root parked for it says what
// it waits for, in a table and in JSON alike.
func TestARunSaysItIsInTheBackgroundAndWhatItWaitsFor(t *testing.T) {
	for _, c := range []struct {
		name, body, want string
		background       bool
		waiting          any
	}{
		{
			"delegate", runJSON(runID, "running", `,"parent_run_id":"`+parentID+`","depth":1,"background":true,"waiting_for":null`),
			"started in the background by its parent", true, nil,
		},
		{
			"root", runJSON(runID, "waiting", `,"background":false,"waiting_for":"delegates"`),
			"for its delegates in the background", false, "delegates",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			clitest.Routes(t, with("GET /teams/{id}/runs/{runID}", clitest.Reply{Status: http.StatusOK, Body: c.body}))
			out, err := clitest.Execute(t, commands, "runs", "get", "platform", runID)
			if err != nil {
				t.Fatalf("runs get: %v\n%s", err, out)
			}
			if !strings.Contains(out, c.want) {
				t.Errorf("the table does not say %q:\n%s", c.want, out)
			}

			out, err = clitest.Execute(t, commands, "runs", "get", "platform", runID, "-o", "json")
			if err != nil {
				t.Fatalf("runs get -o json: %v\n%s", err, out)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("not json: %v\n%s", err, out)
			}
			if got["background"] != c.background || got["waiting_for"] != c.waiting {
				t.Errorf("background %v, waiting_for %v; want %v and %v", got["background"], got["waiting_for"], c.background, c.waiting)
			}
		})
	}
}
