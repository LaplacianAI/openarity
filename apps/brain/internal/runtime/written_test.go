package runtime

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// What an agent wrote in an older chat it writes again when it is shown it, and a step that is
// written may never arrive. So a request shows each where one is given now.
func TestStepsThatWereWrittenAreShownInTheirLook(t *testing.T) {
	t.Parallel()
	const mark = "q7w3>"
	turn := func(role agent.Role, text string, r *agent.Reasoning, args ...string) agent.Message {
		m := agent.Message{Role: role, Reasoning: r}
		if text != "" {
			m.Content = []agent.Content{textPart(text)}
		}
		for i, a := range args {
			name := LookToolName
			if strings.HasPrefix(a, "!") {
				name, a = "reply", a[1:]
			}
			m.ToolCalls = append(m.ToolCalls, agent.ToolCall{ID: fmt.Sprint("c", i), Name: name, Arguments: json.RawMessage(a)})
		}
		return m
	}
	own := &agent.Reasoning{Model: "m", Fields: map[string]json.RawMessage{"x": nil}}
	other := &agent.Reasoning{Model: "other", Fields: map[string]json.RawMessage{"x": nil}}
	const empty = `{"steps":[],"picture":true}`
	as := agent.RoleAssistant
	for name, c := range map[string]struct {
		msg   agent.Message
		words string
		args  string // of its last call
	}{
		"words and steps":              {turn(as, "Opening it.\n\n"+mark+" press \"Reply\"\n"+mark+" type 1 \"a \\\"b\\\"\"", nil, empty), "Opening it.", `{"picture":true,"steps":["press \"Reply\"","type 1 \"a \\\"b\\\"\""]}`},
		"steps alone":                  {turn(as, mark+" press 4", nil, empty), "", `{"picture":true,"steps":["press 4"]}`},
		"before those of the look":     {turn(as, mark+" press 4", nil, `{"steps":["enter 1"]}`), "", `{"steps":["press 4","enter 1"]}`},
		"with no arguments":            {turn(as, mark+" press 4", nil, ""), "", `{"steps":["press 4"]}`},
		"with null for arguments":      {turn(as, mark+" press 4", nil, "null"), "", `{"steps":["press 4"]}`},
		"beside another call":          {turn(as, mark+" press 4", nil, `!{"text":"hi"}`, empty), "", `{"picture":true,"steps":["press 4"]}`},
		"with another model's thought": {turn(as, mark+" press 4", other, empty), "", `{"picture":true,"steps":["press 4"]}`},
		"with a thought of its own":    {turn(as, mark+" press 4", own, empty), mark + " press 4", empty},
		"arguments that are no steps":  {turn(as, mark+" press 4", nil, `{"steps":"press"}`), mark + " press 4", `{"steps":"press"}`},
		"with no look":                 {turn(as, "Done.\n"+mark+" press 4", nil), "Done.", ""},
		"with another call alone":      {turn(as, "So.\n"+mark+" press 4", nil, `!{"text":"hi"}`), "So.", `{"text":"hi"}`},
		"words alone":                  {turn(as, "It is 4> 3.", nil, empty), "It is 4> 3.", empty},
		"what they said":               {turn(agent.RoleUser, "what is "+mark+" press 4?", nil), "what is " + mark + " press 4?", ""},
	} {
		msgs := []agent.Message{c.msg}
		before, _ := json.Marshal(msgs)
		got := stepsInLooks(mark, "m", msgs)
		args := ""
		if n := len(got[0].ToolCalls); n > 0 {
			args = string(got[0].ToolCalls[n-1].Arguments)
		}
		if got[0].Text() != c.words || args != c.args || c.words == "" && len(got[0].Content) != 0 {
			t.Errorf("%s: shown as %q with %s, want %q with %s", name, got[0].Text(), args, c.words, c.args)
		}
		if after, _ := json.Marshal(msgs); string(after) != string(before) {
			t.Errorf("%s: the transcript itself was changed", name)
		}
	}
}

// A provider may refuse thoughts of a model's own once anything before them is another. So a chat
// with a step beside such thoughts is shown whole as it was, also as it goes on.
func TestAChatWithThoughtsBesideAStepStaysAsItWas(t *testing.T) {
	t.Parallel()
	const mark = "q7w3>"
	turn := func(text, model string) agent.Message {
		m := agent.Message{Role: agent.RoleAssistant, Content: []agent.Content{textPart(text)}, ToolCalls: []agent.ToolCall{{ID: "c", Name: LookToolName, Arguments: json.RawMessage(`{"steps":[]}`)}}}
		if model != "" {
			m.Reasoning = &agent.Reasoning{Model: model, Fields: map[string]json.RawMessage{"x": nil}}
		}
		return m
	}
	bare, own, other, words := turn(mark+" press 1", ""), turn(mark+" press 2", "m"), turn(mark+" press 3", "other"), turn("I look.", "m")
	for name, c := range map[string]struct {
		msgs  []agent.Message
		stays bool
	}{
		"before them":             {[]agent.Message{bare, own}, true},
		"after them":              {[]agent.Message{own, bare}, true},
		"and as it goes on":       {[]agent.Message{bare, own, words, words}, true},
		"thoughts beside words":   {[]agent.Message{bare, words}, false},
		"another model's alone":   {[]agent.Message{bare, other}, false},
		"with no thoughts at all": {[]agent.Message{bare, bare}, false},
	} {
		was, _ := json.Marshal(c.msgs)
		is, _ := json.Marshal(stepsInLooks(mark, "m", c.msgs))
		if stays := string(was) == string(is); stays != c.stays || !stays && strings.Contains(string(is), "q7w3") {
			t.Errorf("%s: it stays as it was: %v, want %v: %s", name, stays, c.stays, is)
		}
	}
}

// Every request of a run is so, and a fast model's steps come with no mark either: the agent would
// take it for how steps are given.
func TestNoRequestShowsAMark(t *testing.T) {
	t.Parallel()
	session := uuid.New()
	mark := markOf(session)
	k := &keeps{}
	client, err := FastFirst(func(agent.Endpoint) (agent.ModelClient, error) { return k, nil })(agent.Endpoint{})
	if err != nil {
		t.Fatal(err)
	}
	look := []agent.ToolCall{{ID: fastBy + "1", Name: LookToolName, Arguments: json.RawMessage(`{"steps":[]}`)}}
	wrote := []agent.Content{textPart(mark + " press 4\n")}
	req := agent.Request{Messages: []agent.Message{
		{Role: agent.RoleUser, Content: []agent.Content{textPart("go")}},
		{Role: agent.RoleAssistant, Content: wrote, ToolCalls: look, Reasoning: &agent.Reasoning{Model: fastBy + "m"}},
		{Role: agent.RoleTool, ToolCallID: fastBy + "1", Content: []agent.Content{textPart("Done")}},
		{Role: agent.RoleAssistant, Content: wrote, ToolCalls: []agent.ToolCall{{ID: "c", Name: LookToolName, Arguments: json.RawMessage(`{"steps":[]}`)}}},
		{Role: agent.RoleTool, ToolCallID: "c", Content: []agent.Content{textPart("Done")}},
	}}
	ctx := withSession(t.Context(), session)
	_, _ = client.Complete(ctx, req)
	_, _ = client.Stream(ctx, req)
	for i, r := range k.asked {
		raw, _ := json.Marshal(r.Messages)
		if text := textOf(r.Messages); strings.Contains(text, mark) || !strings.Contains(text, "press 4") {
			t.Errorf("request %d says %q", i, text)
		}
		if !strings.Contains(string(raw), `"steps":["press 4"]`) {
			t.Errorf("request %d has the step in no look: %s", i, raw)
		}
	}
	if len(k.asked) != 2 || strings.Contains(computerRules+pointingRules+actNow, "%") {
		t.Errorf("it was asked %d times, or its rules are not filled in", len(k.asked))
	}
}
