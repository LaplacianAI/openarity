package runs

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

func scriptArgs(source string) string {
	args, _ := json.Marshal(map[string]string{"source": source})
	quoted, _ := json.Marshal(string(args))
	return string(quoted)
}

func cellOutput(cell string) string {
	quoted, _ := json.Marshal(cell)
	return string(quoted)
}

// A script's calls print indented under it, and its own result closes them
// without repeating its call.
func TestAScriptsCallsAreIndentedUnderIt(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("const a = await tools.crm__search({q: 'acme'})\nreturn a")+`}`) +
		frameOf("2", "tool_call", `{"id":"c1#1","name":"crm__search","arguments":"{\"q\":\"acme\"}","parent":"c1"}`) +
		frameOf("3", "tool_result", `{"id":"c1#1","name":"crm__search","output":"3 rows","duration_ms":120,"parent":"c1"}`) +
		frameOf("4", "tool_call", `{"id":"c1#2","name":"mail__send","arguments":"{}","parent":"c1"}`) +
		frameOf("5", "tool_result", `{"id":"c1#2","name":"mail__send","error":"I asked a person","duration_ms":40,"parent":"c1"}`) +
		frameOf("6", "tool_result", `{"id":"c1","name":"run_code","output":`+cellOutput(`{"status":"ok","value":"sent","calls":2,"logs":"looked up\nsent"}`)+`,"duration_ms":2100}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))

	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	want := "⏺ run_code(2 lines)\n" +
		"  ⏺ crm__search(q: \"acme\")\n" +
		"    ⎿  3 rows · 120ms\n" +
		"  ⏺ mail__send()\n" +
		"    ⎿  I asked a person · 40ms\n" +
		"  ⎿  ok · 2 calls · 2.1s\n" +
		"     returned:\n" +
		"     \"sent\"\n" +
		"     logged:\n" +
		"     looked up\n" +
		"     sent\n"
	if !strings.HasPrefix(out, want) {
		t.Errorf("a script =\n%s\nwant it to start\n%s", out, want)
	}
}

// Each way a script ends reads as itself, with what it threw.
func TestAScriptsEndingIsSaid(t *testing.T) {
	for _, tc := range []struct {
		name, outcome, want string
	}{
		{
			"failed", `{"status":"error","error":{"name":"TypeError","message":"x is undefined","frame":"line 3"},"calls":1}`,
			"  ⎿  failed · 1 call · 9ms\n     TypeError: x is undefined\n     at line 3\n",
		},
		{"ran out of time", `{"status":"timeout","calls":0}`, "  ⎿  ran out of time · 0 calls · 9ms\n"},
		{
			"hit a limit", `{"status":"limit","error":{"name":"LimitError","message":"a script makes 50 calls at most"},"calls":50}`,
			"  ⎿  hit a limit · 50 calls · 9ms\n     LimitError: a script makes 50 calls at most\n",
		},
		{
			"cut value", `{"status":"ok","value":"a very long value","clipped":true,"calls":3}`,
			"  ⎿  ok · 3 calls · 9ms\n     returned (cut):\n     \"a very long value\"\n",
		},
		{"nothing returned", `{"status":"ok","value":null,"calls":0}`, "  ⎿  ok · 0 calls · 9ms\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("return 1")+`}`) +
				frameOf("2", "tool_result", `{"id":"c1","name":"run_code","output":`+cellOutput(tc.outcome)+`,"duration_ms":9}`) +
				frameOf("", "end", `{"status":"succeeded"}`)
			clitest.Routes(t, eventsRoute(http.StatusOK, stream))
			out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
			if !strings.Contains(out, "⏺ run_code(1 line)\n"+tc.want) {
				t.Errorf("%s =\n%s\nwant\n%s", tc.outcome, out, tc.want)
			}
		})
	}
}

// A request printed after a script's call has its result (an order the brain
// can write when the script carries on past the refusal) leaves the script's
// result apart from its calls: it repeats its call line rather than read as
// the request's.
func TestAScriptsResultAfterARequestThatFollowsItsCallsResultRepeatsItsCall(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("return 1")+`}`) +
		frameOf("2", "tool_call", `{"id":"c1#1","name":"mail__send","arguments":"{}","parent":"c1"}`) +
		frameOf("3", "tool_result", `{"id":"c1#1","name":"mail__send","error":"I asked a person","duration_ms":1,"parent":"c1"}`) +
		frameOf("4", "approval_requested", `{"approval_id":"0b7c3e52-8a41-4f6d-9e2b-5c1a7d3f8e61","call_id":"c1#1","tool":"mail__send","class":"write","summary":"send a mail","code":"4F2K"}`) +
		frameOf("5", "tool_result", `{"id":"c1","name":"run_code","output":`+cellOutput(`{"status":"ok","calls":1}`)+`,"duration_ms":5}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	if !strings.Contains(out, "\n\n⏺ run_code(1 line)\n  ⎿  ok · 1 call · 5ms\n") {
		t.Errorf("the script's result after a request =\n%s", out)
	}
}

// A script's call line, indented, is clipped to the terminal with its
// indent counted.
func TestAScriptsCallsFitTheWidth(t *testing.T) {
	long := strings.Repeat("x", 300)
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("return 1")+`}`) +
		frameOf("2", "tool_call", `{"id":"c1#1","name":"crm__search","arguments":"{\"q\":\"`+long+`\",\"r\":\"`+long+`\",\"s\":\"`+long+`\"}","parent":"c1"}`) +
		frameOf("3", "tool_result", `{"id":"c1#1","name":"crm__search","output":"`+long+`","duration_ms":1,"parent":"c1"}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	for _, line := range strings.Split(out, "\n") {
		if w := lipgloss.Width(line); w > fallbackWidth {
			t.Errorf("a line is %d columns, wider than %d: %q", w, fallbackWidth, line)
		}
	}
}

// A script's result this oa does not know reads as any call's output.
func TestAnUnknownScriptStatusReadsAsOutput(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("return 1")+`}`) +
		frameOf("2", "tool_result", `{"id":"c1","name":"run_code","output":`+cellOutput(`{"status":"paused","calls":1}`)+`,"duration_ms":1}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	if !strings.Contains(out, "  ⎿  4 lines · 1ms\n") || strings.Contains(out, "failed") {
		t.Errorf("an unknown status =\n%s", out)
	}
}

// A script refused before it ran has no outcome of its own: its error reads
// as any call's.
func TestARefusedScriptReadsAsAFailedCall(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":"{\"source\":\"\"}"}`) +
		frameOf("2", "tool_result", `{"id":"c1","name":"run_code","error":"there is no script to run; write one in source","duration_ms":1}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	if !strings.Contains(out, "⏺ run_code()\n  ⎿  there is no script to run; write one in source · 1ms\n") {
		t.Errorf("a refused script =\n%s", out)
	}
}

// A call a script asked a person for is made after the wait, after the
// script ended: it prints under a line naming its script.
func TestAnApprovedScriptCallIsPrintedUnderItsScript(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("return 1")+`}`) +
		frameOf("2", "tool_call", `{"id":"c1#1","name":"mail__send","arguments":"{}","parent":"c1"}`) +
		frameOf("3", "tool_result", `{"id":"c1#1","name":"mail__send","error":"I asked a person","duration_ms":1,"parent":"c1"}`) +
		frameOf("4", "tool_result", `{"id":"c1","name":"run_code","output":`+cellOutput(`{"status":"ok","calls":1}`)+`,"duration_ms":5}`) +
		frameOf("5", "tool_call", `{"id":"c1#1","name":"mail__send","arguments":"{}","parent":"c1"}`) +
		frameOf("6", "tool_result", `{"id":"c1#1","name":"mail__send","output":"sent","duration_ms":7,"parent":"c1"}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	want := "  ⎿  ok · 1 call · 5ms\n\nin script c1:\n  ⏺ mail__send()\n    ⎿  sent · 7ms\n"
	if !strings.Contains(out, want) {
		t.Errorf("an approved call =\n%s\nwant\n%s", out, want)
	}
}

// Two of a script's calls at once keep each result with its own call.
func TestParallelScriptCallsKeepEachResultWithItsCall(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("return 1")+`}`) +
		frameOf("2", "tool_call", `{"id":"c1#1","name":"left","arguments":"{}","parent":"c1"}`) +
		frameOf("3", "tool_call", `{"id":"c1#2","name":"right","arguments":"{}","parent":"c1"}`) +
		frameOf("4", "tool_result", `{"id":"c1#1","name":"left","output":"L","duration_ms":1,"parent":"c1"}`) +
		frameOf("5", "tool_result", `{"id":"c1#2","name":"right","output":"R","duration_ms":2,"parent":"c1"}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	want := "⏺ run_code(1 line)\n  ⏺ left()\n  ⏺ right()\n\n  ⏺ left()\n    ⎿  L · 1ms\n\n  ⏺ right()\n    ⎿  R · 2ms\n"
	if !strings.HasPrefix(out, want) {
		t.Errorf("parallel script calls =\n%s\nwant\n%s", out, want)
	}
}

// --verbose shows the script itself under its call.
func TestVerboseShowsTheScript(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("const a = 1\nreturn a")+`}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID, "--verbose")
	if !strings.Contains(out, "⏺ run_code(2 lines)\n     const a = 1\n     return a\n") {
		t.Errorf("verbose =\n%s", out)
	}
}

// A script's logs, value and error are the script's: nothing in them reaches
// the terminal as a control, and a newline in its error cannot forge a line.
func TestAScriptCannotDriveTheTerminal(t *testing.T) {
	hostile := `{"status":"error","error":{"name":"E\u001b[2J","message":"bad\n⏺ forged()"},"value":"\u202eevil","calls":0,"logs":"\u009b31mred"}`
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("return 1")+`}`) +
		frameOf("2", "tool_result", `{"id":"c1","name":"run_code","output":`+cellOutput(hostile)+`,"duration_ms":1}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	if strings.ContainsAny(out, "\x1b\u009b\u202e") {
		t.Errorf("a control reached the terminal:\n%q", out)
	}
	if strings.Contains(out, "\n⏺ forged()") {
		t.Errorf("a script's error forged a call line:\n%s", out)
	}
}

// The brain records a script's call that asks in this order: the call, the
// request, then the call's result. The result, printed after the request,
// names its script and repeats its call. The script's own call line is then
// not above it, so the script's result repeats that line too.
func TestAScriptsCallResultAfterItsRequestNamesItsScript(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("return 1")+`}`) +
		frameOf("2", "tool_call", `{"id":"c1#1","name":"mail__send","arguments":"{}","parent":"c1"}`) +
		frameOf("3", "approval_requested", `{"approval_id":"0b7c3e52-8a41-4f6d-9e2b-5c1a7d3f8e61","call_id":"c1#1","tool":"mail__send","class":"write","summary":"send a mail","code":"4F2K"}`) +
		frameOf("4", "tool_result", `{"id":"c1#1","name":"mail__send","error":"Not made yet","duration_ms":1,"parent":"c1"}`) +
		frameOf("5", "tool_result", `{"id":"c1","name":"run_code","output":`+cellOutput(`{"status":"ok","calls":1}`)+`,"duration_ms":5}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	want := "\n\nin script c1:\n  ⏺ mail__send()\n    ⎿  Not made yet · 1ms\n\n⏺ run_code(1 line)\n  ⎿  ok · 1 call · 5ms\n"
	if !strings.Contains(out, want) {
		t.Errorf("a script's call result after its request =\n%s\nwant it to hold\n%s", out, want)
	}
}

// A script's calls printed under its own call line still close with its
// result, with no header and no repeat.
func TestAScriptsResultRightAfterItsCallsDoesNotRepeatIt(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("return 1")+`}`) +
		frameOf("2", "tool_call", `{"id":"c1#1","name":"crm__search","arguments":"{}","parent":"c1"}`) +
		frameOf("3", "tool_result", `{"id":"c1#1","name":"crm__search","output":"hit","duration_ms":1,"parent":"c1"}`) +
		frameOf("4", "tool_result", `{"id":"c1","name":"run_code","output":`+cellOutput(`{"status":"ok","calls":1}`)+`,"duration_ms":5}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	if strings.Count(out, "run_code(") != 1 || strings.Contains(out, "in script") {
		t.Errorf("a script's result right after its calls =\n%s", out)
	}
}

// What a script returned is shown as the person would read it: the escapes
// Go's encoder adds for HTML are read back, and nothing else changes.
func TestAScriptsValueReadsBackHTMLEscapes(t *testing.T) {
	value := `{"z":"\u003c/pre\u003e \u0026 \u003cb\u003e","a":"\\u003c stays","n":"\u00e9\n"}`
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("return 1")+`}`) +
		frameOf("2", "tool_result", `{"id":"c1","name":"run_code","output":`+cellOutput(`{"status":"ok","value":`+value+`,"calls":0}`)+`,"duration_ms":1}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	for _, want := range []string{
		`"z": "</pre> & <b>",`,
		`"a": "\\u003c stays",`,
		`"n": "\u00e9\n"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the value lacks %s:\n%s", want, out)
		}
	}
	if strings.Index(out, `"z"`) > strings.Index(out, `"a"`) {
		t.Errorf("the keys were reordered:\n%s", out)
	}
}

func TestUnescapedHTMLLeavesWhatItDoesNotKnow(t *testing.T) {
	for in, want := range map[string]string{
		`"\u003C"`:      `"<"`,
		`"\u005cu003c"`: `"\u005cu003c"`,
		`"cut \u00`:     `"cut \u00`,
		`"\u0022"`:      `"\u0022"`,
		`"\\u0026"`:     `"\\u0026"`,
		`"\\\u0026"`:    `"\\&"`,
		`"\u003"`:       `"\u003"`,
		`"ends with \"`: `"ends with \"`,
	} {
		if got := string(unescapedHTML([]byte(in))); got != want {
			t.Errorf("unescapedHTML(%s) = %s, want %s", in, got, want)
		}
	}
}

// A direct call's result after its request repeats the call, as it no
// longer sits under it.
func TestACallsResultAfterItsRequestRepeatsTheCall(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"mail__send","arguments":"{}"}`) +
		frameOf("2", "approval_requested", `{"approval_id":"0b7c3e52-8a41-4f6d-9e2b-5c1a7d3f8e61","call_id":"c1","tool":"mail__send","code":"4F2K"}`) +
		frameOf("3", "tool_result", `{"id":"c1","name":"mail__send","error":"Not made yet","duration_ms":1}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	if !strings.Contains(out, "4F2K in chat\n") || !strings.Contains(out, "\n\n⏺ mail__send()\n  ⎿  Not made yet · 1ms\n") {
		t.Errorf("a call's result after its request =\n%s", out)
	}
	if strings.Contains(out, "in script") {
		t.Errorf("a direct call is named as a script's:\n%s", out)
	}
}

// A script after one whose calls were named by a header closes its own
// calls as any script does.
func TestAScriptAfterAHeadedOneClosesItsCalls(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("return 1")+`}`) +
		frameOf("2", "tool_call", `{"id":"c1#1","name":"mail__send","arguments":"{}","parent":"c1"}`) +
		frameOf("3", "approval_requested", `{"approval_id":"0b7c3e52-8a41-4f6d-9e2b-5c1a7d3f8e61","call_id":"c1#1","tool":"mail__send","code":"4F2K"}`) +
		frameOf("4", "tool_result", `{"id":"c1#1","name":"mail__send","error":"Not made yet","duration_ms":1,"parent":"c1"}`) +
		frameOf("5", "tool_call", `{"id":"c2","name":"run_code","arguments":`+scriptArgs("return 2")+`}`) +
		frameOf("6", "tool_call", `{"id":"c2#1","name":"crm__search","arguments":"{}","parent":"c2"}`) +
		frameOf("7", "tool_result", `{"id":"c2#1","name":"crm__search","output":"hit","duration_ms":1,"parent":"c2"}`) +
		frameOf("8", "tool_result", `{"id":"c2","name":"run_code","output":`+cellOutput(`{"status":"ok","calls":1}`)+`,"duration_ms":5}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	want := "\n\n⏺ run_code(1 line)\n  ⏺ crm__search()\n    ⎿  hit · 1ms\n  ⎿  ok · 1 call · 5ms\n"
	if !strings.Contains(out, want) {
		t.Errorf("a script after a headed one =\n%s\nwant it to hold\n%s", out, want)
	}
}

// Two calls a script made at once, the second asking: both results come
// after the request, under one header, and the script's own result still
// repeats its call, as its line is not above them.
func TestParallelScriptCallsAfterARequestKeepTheirHeader(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"run_code","arguments":`+scriptArgs("return 1")+`}`) +
		frameOf("2", "tool_call", `{"id":"c1#1","name":"left","arguments":"{}","parent":"c1"}`) +
		frameOf("3", "tool_call", `{"id":"c1#2","name":"right","arguments":"{}","parent":"c1"}`) +
		frameOf("4", "approval_requested", `{"approval_id":"0b7c3e52-8a41-4f6d-9e2b-5c1a7d3f8e61","call_id":"c1#2","tool":"right","code":"4F2K"}`) +
		frameOf("5", "tool_result", `{"id":"c1#1","name":"left","output":"L","duration_ms":1,"parent":"c1"}`) +
		frameOf("6", "tool_result", `{"id":"c1#2","name":"right","output":"R","duration_ms":2,"parent":"c1"}`) +
		frameOf("7", "tool_result", `{"id":"c1","name":"run_code","output":`+cellOutput(`{"status":"ok","calls":2}`)+`,"duration_ms":5}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	want := "\n\nin script c1:\n  ⏺ left()\n    ⎿  L · 1ms\n\n  ⏺ right()\n    ⎿  R · 2ms\n\n⏺ run_code(1 line)\n  ⎿  ok · 2 calls · 5ms\n"
	if !strings.Contains(out, want) {
		t.Errorf("parallel script calls after a request =\n%s\nwant it to hold\n%s", out, want)
	}
}

// Anything printed between a call and its result, here what the agent told
// the person, makes the result repeat its call.
func TestACallsResultAfterSomethingElseRepeatsTheCall(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"lookup","arguments":"{}"}`) +
		frameOf("2", "said", `{"text":"one moment"}`) +
		frameOf("3", "tool_result", `{"id":"c1","name":"lookup","output":"found","duration_ms":1}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	if strings.Count(out, "⏺ lookup()") != 2 || !strings.Contains(out, "\n\n⏺ lookup()\n  ⎿  found · 1ms\n") {
		t.Errorf("a call's result after something else =\n%s", out)
	}
}

// A script's id in the header it is named by cannot drive the terminal.
func TestAScriptsHeaderCannotDriveTheTerminal(t *testing.T) {
	stream := frameOf("1", "tool_call", `{"id":"c1","name":"lookup","arguments":"{}"}`) +
		frameOf("2", "tool_call", `{"id":"x#1","name":"crm__search","arguments":"{}","parent":"x\u001b[2J\u202e"}`) +
		frameOf("", "end", `{"status":"succeeded"}`)
	clitest.Routes(t, eventsRoute(http.StatusOK, stream))
	out, _ := clitest.Execute(t, commands, "runs", "events", "platform", runID)
	if !strings.Contains(out, "in script x") || strings.ContainsAny(out, "\x1b\u202e") {
		t.Errorf("a hostile script id in its header =\n%q", out)
	}
}
