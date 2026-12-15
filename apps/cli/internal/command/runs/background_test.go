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
		"approval":  "⏸ waiting for a person's approval",
		"":          "⏸ waiting for a person to answer",
		"later":     "⏸ waiting for a person to answer",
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

// A stream that ends on a waiting run says what it waits for, there and in
// the exit status, and points at what shows it: the requests for a wait a
// person answers, the run for one none does. A reason this oa does not know,
// or none, is a person's, as every wait once was.
func TestAStreamEndingOnAWaitSaysWhatItWaitsFor(t *testing.T) {
	approvals := "`oa approvals list platform --run " + runID + "`"
	run := "`oa runs get platform " + runID + "`"
	for _, c := range []struct{ name, reason, words, how string }{
		{"approval", "approval", "for a person's approval", approvals},
		{"question", "question", "for the person's answer", run},
		{"sandbox", "sandbox", "for room in the sandbox", run},
		{"delegates", "delegates", "for its delegates in the background", run},
		{"unknown with an escape", "later\u001b[31m", "for a person to answer", approvals},
	} {
		t.Run(c.name, func(t *testing.T) {
			stream := frameOf("1", "waiting", `{"reason":"`+c.reason+`"}`) + frameOf("", "end", `{"status":"waiting"}`)
			routes := eventsRoute(http.StatusOK, stream)
			routes["GET /teams/{id}/runs/{runID}"] = clitest.Reply{Status: http.StatusOK, Body: runJSON(runID, "waiting", "")}
			clitest.Routes(t, routes)

			out, err := clitest.Execute(t, commands, "runs", "events", "platform", runID)
			if err == nil || err.Error() != "the run is waiting "+c.words+" — "+c.how+" shows what" {
				t.Errorf("err = %v; want it waiting %s, %s", err, c.words, c.how)
			}
			if !strings.Contains(out, "⏸ the run is waiting "+c.words) {
				t.Errorf("the transcript does not end waiting %s:\n%s", c.words, out)
			}
			if strings.Contains(out, "\x1b[31m") {
				t.Errorf("a reason's escape reached the screen:\n%q", out)
			}

			_, err = clitest.Execute(t, commands, "runs", "events", "platform", runID, "-o", "json")
			if err == nil || !strings.Contains(err.Error(), c.words) {
				t.Errorf("-o json: err = %v; want it waiting %s", err, c.words)
			}
		})
	}
}

// A request or a report from a brain that did not name the delegate, or the
// tool, still reads as a sentence.
func TestARequestOrReportWithoutItsNamesStillReads(t *testing.T) {
	clitest.Routes(t, sampleRoutes(
		frameOf("1", "approval_prompted", `{"approval_id":"`+promptedInStream+`","run":"`+childInStream+`"}`)+
			frameOf("2", "reported", `{"run_id":"`+childInStream+`"}`)+
			frameOf("3", "finished", `{"status":"succeeded"}`)+
			frameOf("", "end", `{"status":"succeeded"}`)))

	out, err := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	if err != nil {
		t.Fatalf("runs events: %v\n%s", err, out)
	}
	for _, want := range []string{
		"? a delegate, in the background, needs approval\n",
		"`oa approvals approve platform " + promptedInStream + "`",
		"↩ read a delegate's report\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("transcript is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "approval ·") || strings.Contains(out, "? ,") {
		t.Errorf("a missing name left a gap:\n%s", out)
	}
}

// A stream picked up after its wait was said, as with --after, reads what
// the run waits for off the run; and a run that waited twice ends on its
// last wait.
func TestAStreamEndingOnAWaitItDidNotSeeAsksTheRun(t *testing.T) {
	for _, c := range []struct{ name, stream, waitingFor, words, how string }{
		{
			"picked up after the wait", frameOf("", "end", `{"status":"waiting"}`), "delegates",
			"for its delegates in the background", "`oa runs get platform " + runID + "`",
		},
		{
			"waited twice",
			frameOf("6", "waiting", `{"reason":"approval"}`) + frameOf("7", "waiting", `{"reason":"sandbox"}`) +
				frameOf("", "end", `{"status":"waiting"}`),
			"sandbox", "for room in the sandbox", "`oa runs get platform " + runID + "`",
		},
		{
			"none said anywhere", frameOf("", "end", `{"status":"waiting"}`), "",
			"for a person to answer", "`oa approvals list platform --run " + runID + "`",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			routes := eventsRoute(http.StatusOK, c.stream)
			extra := ""
			if c.waitingFor != "" {
				extra = `,"waiting_for":"` + c.waitingFor + `"`
			}
			routes["GET /teams/{id}/runs/{runID}"] = clitest.Reply{Status: http.StatusOK, Body: runJSON(runID, "waiting", extra)}
			clitest.Routes(t, routes)

			out, err := clitest.Execute(t, commands, "runs", "events", "platform", runID, "--after", "5")
			if err == nil || err.Error() != "the run is waiting "+c.words+" — "+c.how+" shows what" {
				t.Errorf("err = %v; want it waiting %s, %s", err, c.words, c.how)
			}
			if !strings.Contains(out, "⏸ the run is waiting "+c.words) {
				t.Errorf("the transcript does not end waiting %s:\n%s", c.words, out)
			}
		})
	}
}

// oa runs get shows a reason a newer brain sends as sent, made safe, rather
// than guessing what it is.
func TestARunWaitingForAReasonThisOaDoesNotKnowSaysIt(t *testing.T) {
	clitest.Routes(t, with("GET /teams/{id}/runs/{runID}", clitest.Reply{
		Status: http.StatusOK, Body: runJSON(runID, "waiting", `,"waiting_for":"a lock\u001b[31m"`),
	}))
	out, err := clitest.Execute(t, commands, "runs", "get", "platform", runID)
	if err != nil {
		t.Fatalf("runs get: %v\n%s", err, out)
	}
	if !strings.Contains(out, `for "a lock`) || strings.Contains(out, "\x1b") || strings.Contains(out, "a person") {
		t.Errorf("the table does not show the reason as sent, made safe:\n%q", out)
	}
}
