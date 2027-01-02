package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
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

// A run that looks and does nothing, or does again what changed nothing, is told so, and comes to an
// end: in one of them nothing happened for two minutes, until its person stopped it.
func TestARunThatGoesRoundComesToAnEnd(t *testing.T) {
	t.Parallel()
	const pic, scroll, press, wait = `{"steps":[],"picture":true}`, `{"steps":["scroll down"],"picture":true}`, `{"steps":["press 1"],"picture":true}`, `{"steps":[]}`
	still, moved := "Scrolled"+unchanged, "Scrolled"
	type turn struct{ args, done, problem string }
	nothing, same, other := turn{args: pic}, turn{scroll, still, ""}, turn{press, "Pressed “A”" + unchanged, ""}
	grey, gone := turn{scroll, "", "“A” is greyed out"}, turn{scroll, "", "“A” is gone"}
	none := turn{wait, "Waited for something new, and " + nothingCame + ". Do a step, or tell the person what you see", ""}
	for name, c := range map[string]struct {
		turns []turn
		ends  int  // at which of them, 0 for none
		again int  // how many of them are told that it did the same before
		blind bool // whether no picture ever comes
	}{
		"only looks":               {[]turn{nothing, nothing, nothing, nothing, nothing}, 4, 0, false},
		"does the same":            {[]turn{same, same, same, same, same}, 5, 3, false},
		"both":                     {[]turn{nothing, nothing, same, nothing, nothing, same, same}, 7, 1, false},
		"something else":           {[]turn{same, other, same, other, same, other}, 0, 0, false},
		"it changes something":     {[]turn{{scroll, moved, ""}, {scroll, moved, ""}, {scroll, moved, ""}, {scroll, moved, ""}, {scroll, moved, ""}}, 0, 0, false},
		"then changes something":   {[]turn{same, same, same, {scroll, moved, ""}, same, same, same}, 0, 4, false},
		"it waits between":         {[]turn{nothing, nothing, {args: wait}, nothing, nothing, nothing}, 0, 0, false},
		"they spoke between":       {[]turn{nothing, nothing, {pic, "", "They said something"}, nothing, nothing, nothing}, 0, 0, false},
		"it is stopped every time": {[]turn{grey, grey, grey, grey, grey}, 5, 3, false},
		"stopped, each time anew":  {[]turn{grey, gone, grey, gone, grey, gone}, 0, 0, false},
		"nothing only later":       {[]turn{{scroll, moved, ""}, same, same, same, same}, 0, 3, false},
		"it waits for a reply":     {[]turn{same, none, same, none, same, none, same, none, same}, 9, 3, false},
		"and one comes":            {[]turn{same, none, same, {wait, "Waited, and something is new", ""}, same, same, same}, 0, 3, false},
		"no picture ever comes":    {[]turn{nothing, nothing, nothing, nothing, nothing, nothing}, 5, 0, true},
		"it comes to do something": {[]turn{nothing, nothing, {press, "Pressed “A”", ""}, nothing, nothing, nothing}, 0, 0, true},
	} {
		says := &sayings{state: func(time.Duration) (db.LookStateRow, error) { return db.LookStateRow{State: db.LookAnswered}, nil }}
		c2 := aComputer(says)
		c2.pictured, c2.every = !c.blind, time.Millisecond
		ends, again, asks := 0, 0, 0
		for i, turn := range c.turns {
			c2.end = func(text string) bool {
				if asks++; ends == 0 {
					ends = i + 1
				}
				if !strings.Contains(text, "Stop calling tools and answer now") || strings.Contains(text, "%") {
					t.Errorf("%s: it is asked to end with %q", name, text)
				}
				return asks == 1
			}
			row := db.TakeLooksRow{ID: uuid.New(), Shows: true, Pictured: !c.blind, Problem: turn.problem}
			if turn.done != "" {
				row.Done = []string{turn.done}
			}
			says.unread = []db.TakeLooksRow{row}
			got, err := c2.tool(func(context.Context, devicePayload) error { return nil }).Result(t.Context(), json.RawMessage(turn.args))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(got.Output, sameAgain) {
				again++
			}
			if !strings.HasSuffix(got.Output, windowFollows) {
				t.Errorf("%s: it is told %q, and the window comes after that", name, got.Output)
			}
		}
		if ends != c.ends || again != c.again {
			t.Errorf("%s: it ends at %d and is told %d times, want %d and %d", name, ends, again, c.ends, c.again)
		}
	}
	// One that cannot be asked to end is told all the same.
	c := aComputer(&sayings{})
	for range roundsEnd + 1 {
		c.round(true, nil, "")
	}
	if c.rounds != roundsEnd+1 {
		t.Errorf("after %d rounds it counts %d", roundsEnd+1, c.rounds)
	}
}

// A run that waits comes to an end: where nothing comes, and where a clock on the screen changes it all the
// time. In four days of real runs two waited 24 and 25 times in a row.
func TestARunThatWaitsComesToAnEnd(t *testing.T) {
	t.Parallel()
	type turn struct {
		args string
		done []string
		but  string // the problem
		fast bool   // whether it is a fast model's
	}
	const wait = `{"steps":[]}`
	nothing := "Waited for something new, and " + nothingCame + ". Do a step, or tell the person what you see"
	none, news := turn{args: wait, done: []string{nothing}}, turn{args: wait}
	step, stopped := turn{args: `{"steps":["press 1"]}`, done: []string{"Pressed “A”"}}, turn{args: wait, but: "They still talk"}
	wrote := turn{args: wait, done: []string{"Pressed “A”"}} // the step stood in its words
	seen, back := turn{args: `{"steps":[],"picture":true}`}, turn{args: `{"steps":[],"at":["22:08:21.4"]}`}
	// seven is as long as it may wait while something changes, before and after a turn.
	seven := func(between turn) []turn {
		some := slices.Repeat([]turn{news}, waitsMost-1)
		return slices.Concat(some, []turn{between}, some)
	}
	for name, c := range map[string]struct {
		turns []turn
		ends  int  // at which of them it is asked to end, 0 for none
		told  int  // how many of them are answered by it
		over  bool // whether it was asked to end before, for another reason
		words bool // whether they said something that it has next
		mute  error
	}{
		"nothing comes":                 {turns: []turn{none, none, none, none, none}, ends: 3, told: 2},
		"two looks of it in one answer": {turns: []turn{none, none, {args: wait, done: []string{nothing, nothing}}}, ends: 3},
		"a clock on the screen":         {turns: slices.Repeat([]turn{news}, waitsMost+1), ends: 8, told: 1},
		"now and then":                  {turns: []turn{none, none, news, none, none, news, none, none, news}, ends: 8, told: 1},
		"it comes in time":              {turns: []turn{none, none, news, step}},
		"a step between":                {turns: seven(step)},
		"a step in its words":           {turns: seven(wrote)},
		"they talked between":           {turns: seven(stopped)},
		"a picture between":             {turns: seven(seen)[:waitsMost+1], ends: 9},
		"it looked back between":        {turns: seven(back)[:waitsMost+1], ends: 9},
		"a fast model looks":            {turns: slices.Repeat([]turn{{args: wait, fast: true}}, 2*waitsMost)},
		"it was to end already":         {turns: []turn{none, none, none, none}, ends: 3, told: 2, over: true},
		"they said something":           {turns: []turn{none, none, none, none, none, none}, words: true},
		"nobody knows if they did":      {turns: []turn{none, none, none, none, none, none}, mute: errors.New("gone")},
	} {
		says := &sayings{words: c.words, mute: c.mute, state: func(time.Duration) (db.LookStateRow, error) { return db.LookStateRow{State: db.LookAnswered}, nil }}
		c2 := aComputer(says)
		c2.every = time.Millisecond
		ends, told, asks := 0, 0, 0
		for i, turn := range c.turns {
			c2.end = func(text string) bool {
				if asks++; ends == 0 {
					ends = i + 1
				}
				if text != waitEnds || strings.Contains(text, "%") {
					t.Errorf("%s: it is asked to end with %q", name, text)
				}
				return asks == 1 && !c.over
			}
			says.unread = []db.TakeLooksRow{{ID: uuid.New(), Shows: true, Done: turn.done, Problem: turn.but}}
			call := "c"
			if turn.fast {
				call = fastBy + "1"
			}
			got, err := c2.tool(func(context.Context, devicePayload) error { return nil }).Result(agent.WithToolCallID(t.Context(), call), json.RawMessage(turn.args))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(got.Output, waitEnds) {
				told++
			}
			if !strings.Contains(got.Output, windowFollows) {
				t.Errorf("%s: it is told %q, and the window comes after that", name, got.Output)
			}
		}
		if ends != c.ends || told != c.told {
			t.Errorf("%s: it ends at %d and is told %d times, want %d and %d", name, ends, told, c.ends, c.told)
		}
	}
}

// What a run reads before its next request begins the count of its waits anew where its person said it, and
// not where their app told of something new by itself.
func TestTheirWordsBeginTheWaitsAnew(t *testing.T) {
	t.Parallel()
	theirs, own := db.TakeSteersUnlessCancelledRow{Text: "and the second one"}, db.TakeSteersUnlessCancelledRow{Text: "something is new", Passing: true}
	for name, c := range map[string]struct {
		taken []db.TakeSteersUnlessCancelledRow
		anew  bool
	}{"none": {}, "the app's own": {taken: []db.TakeSteersUnlessCancelledRow{own}}, "theirs": {[]db.TakeSteersUnlessCancelledRow{theirs}, true}, "both": {[]db.TakeSteersUnlessCancelledRow{theirs, own}, true}} {
		c2 := aComputer(&sayings{})
		c2.waits = waits{all: 5, empty: 2}
		texts := c2.told(c.taken)
		if (c2.waits == waits{}) != c.anew || len(texts) != len(c.taken) {
			t.Errorf("%s: it counts %+v, and is told %q", name, c2.waits, texts)
		}
	}
	// A run with no computer reads them all the same.
	if got := (*computer)(nil).told([]db.TakeSteersUnlessCancelledRow{theirs, own}); !slices.Equal(got, []string{theirs.Text, own.Text}) {
		t.Errorf("with no computer it is told %q", got)
	}
}
