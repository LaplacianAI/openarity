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

// An agent goes by what it sees itself do, so a request shows it no look that did
// nothing. The newest window stays, and with it what the last of these was told.
// All else stays as it was, where it stood.
func TestALookThatDidNothingIsNotShownAgain(t *testing.T) {
	t.Parallel()
	said := func(text string) []agent.Message {
		return []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{textPart(text)}}}
	}
	n := 0
	look := func(wrote, args, told string) []agent.Message {
		n++
		id := fmt.Sprint("c", n)
		turn := agent.Message{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{{ID: id, Name: LookToolName, Arguments: json.RawMessage(args)}}}
		if wrote != "" {
			turn.Content = []agent.Content{textPart(wrote)}
		}
		return []agent.Message{
			turn,
			{Role: agent.RoleTool, ToolCallID: id, Content: []agent.Content{textPart(told)}},
			{Role: agent.RoleUser, Attached: true, Content: []agent.Content{
				textPart("Attached by look for call " + id),
				{Type: agent.ContentFile, Blob: &agent.Blob{Ref: screenRef + id}},
				{Type: agent.ContentImage, Blob: &agent.Blob{Ref: pictureRef + id}},
			}},
		}
	}
	thought := func(model string) []agent.Message {
		return []agent.Message{{Role: agent.RoleAssistant, Reasoning: &agent.Reasoning{Model: model, Fields: map[string]json.RawMessage{"x": nil}}, Content: []agent.Content{textPart("so")}}}
	}
	const empty = `{"steps":[],"picture":true}`
	act := fmt.Sprintf(actNow, "q7>") + "\n" + windowFollows
	none := nothingDone + "\n" + windowFollows
	did := func() []agent.Message {
		return look("", `{"steps":["press 4"],"picture":true}`, wasDone([]string{"Pressed “OK”"}, "")+"\n"+windowFollows)
	}
	for name, c := range map[string]struct {
		msgs [][]agent.Message
		want string // which are left: the calls by their number, w and t what the last one showed and was told, and s their words
	}{
		"none did nothing":            {[][]agent.Message{said("go"), did(), did()}, "s c1 c2"},
		"the last ones did":           {[][]agent.Message{said("go"), did(), look("", empty, none), look("", empty, act), look("", empty, act)}, "s c1 w4"},
		"and then it acted":           {[][]agent.Message{said("go"), look("", empty, none), look("", empty, act), did()}, "s c3"},
		"they spoke, with a window":   {[][]agent.Message{did(), look("", empty, act), {{Role: agent.RoleUser, Content: []agent.Content{textPart("and now?"), {Type: agent.ContentFile, Blob: &agent.Blob{Ref: screenRef + "theirs"}}}}}}, "c1 s"},
		"a step that is blank":        {[][]agent.Message{did(), look("", `{"steps":[" "],"picture":true}`, act)}, "c1 w2"},
		"and then they spoke":         {[][]agent.Message{did(), look("", empty, act), look("", empty, act), said("what is it at?")}, "c1 w3 s"},
		"it wrote its step":           {[][]agent.Message{look("q7> press 4", empty, wasDone([]string{"Pressed “OK”"}, "")+"\n"+windowFollows)}, "c1"},
		"it wrote words":              {[][]agent.Message{look("One moment.", empty, act)}, "c1"},
		"it waits for something new":  {[][]agent.Message{look("", `{"steps":[]}`, none)}, "c1"},
		"it looks back":               {[][]agent.Message{look("", `{"steps":[],"picture":true,"at":["22:08:21"]}`, none)}, "c1"},
		"its step was not done":       {[][]agent.Message{look("", empty, wasDone(nil, "they said no")+"\n"+windowFollows)}, "c1"},
		"there was no window to show": {[][]agent.Message{look("", empty, act)[:2], did()}, "c1 c2"},
		"it did two things": {[][]agent.Message{func() []agent.Message {
			m := look("", empty, act)
			m[0].ToolCalls = append(m[0].ToolCalls, agent.ToolCall{ID: "x", Name: "reply"})
			return m
		}()}, "c1"},
		"its thoughts have to come back": {[][]agent.Message{did(), look("", empty, act), thought("m"), look("", empty, act), did()}, "c1 w2 a c4"},
		"another model's do not":         {[][]agent.Message{did(), look("", empty, act), thought("other"), did()}, "c1 a c3"},
	} {
		msgs := slices.Concat(c.msgs...)
		first := 0 // the number of the first call of this case
		for _, m := range msgs {
			if len(m.ToolCalls) > 0 {
				_, _ = fmt.Sscanf(m.ToolCalls[0].ID, "c%d", &first)
				break
			}
		}
		before, _ := json.Marshal(msgs)
		var got []string
		out := withoutIdleLooks("m", msgs)
		for i, m := range out {
			num := func(id string) (k int) { _, _ = fmt.Sscanf(id, "c%d", &k); return k - first + 1 }
			switch {
			case m.Role == agent.RoleAssistant && len(m.ToolCalls) > 0:
				got = append(got, fmt.Sprint("c", num(m.ToolCalls[0].ID)))
			case m.Role == agent.RoleAssistant:
				got = append(got, "a")
			case m.Attached && strings.Contains(m.Text(), "no word of theirs"):
				if last := m.Content[len(m.Content)-1]; last.Blob != nil || strings.Contains(last.Text, windowFollows) {
					t.Errorf("%s: it ends with %+v, want what it is told", name, last)
				}
				if !strings.Contains(m.Text(), nothingDone) && !strings.Contains(m.Text(), actNowBegins) || strings.Contains(m.Text(), "Attached by") || len(m.Content) != 3 {
					t.Errorf("%s: the window comes with %q, in %d parts", name, m.Text(), len(m.Content))
				}
				got = append(got, fmt.Sprint("w", num(strings.TrimPrefix(m.Content[0].Blob.Ref, screenRef))))
			case m.Role == agent.RoleUser && !m.Attached:
				got = append(got, "s")
			case m.Role == agent.RoleTool && (i == 0 || len(out[i-1].ToolCalls) == 0):
				t.Errorf("%s: a result with no call before it", name)
			}
		}
		if is := strings.Join(got, " "); is != c.want {
			t.Errorf("%s: left are %q, want %q", name, is, c.want)
		}
		if after, _ := json.Marshal(msgs); string(after) != string(before) {
			t.Errorf("%s: the transcript itself was changed", name)
		}
	}
}

// What a request showed before the thoughts that came of it, the next one shows
// as well, word for word: a provider may refuse them else. And it is told how often
// it only looked, as it does not see that.
func TestThoughtsFollowOnWhatTheyFollowedOn(t *testing.T) {
	t.Parallel()
	turn := func(id, args string, r *agent.Reasoning) agent.Message {
		return agent.Message{Role: agent.RoleAssistant, Reasoning: r, ToolCalls: []agent.ToolCall{{ID: id, Name: LookToolName, Arguments: json.RawMessage(args)}}}
	}
	// What came of each look is as the tool itself says it.
	came := func(id, args string, pictured bool, row db.TakeLooksRow) []agent.Message {
		row.ID, row.Shows = uuid.New(), true
		c := aComputer(&sayings{state: func(time.Duration) (db.LookStateRow, error) { return db.LookStateRow{State: db.LookAnswered}, nil }, unread: []db.TakeLooksRow{row}})
		c.pictured, c.every = pictured, time.Millisecond
		got, err := c.tool(func(context.Context, devicePayload) error { return nil }).Result(t.Context(), json.RawMessage(args))
		if err != nil {
			t.Fatal(err)
		}
		return []agent.Message{
			{Role: agent.RoleTool, ToolCallID: id, Content: []agent.Content{textPart(got.Output)}},
			{Role: agent.RoleUser, Attached: true, Content: append([]agent.Content{textPart("Attached by look for call " + id)}, got.Attach...)},
		}
	}
	const empty, step = `{"steps":[],"picture":true}`, `{"steps":["press 4"],"picture":true}`
	thought := &agent.Reasoning{Model: "m", Fields: map[string]json.RawMessage{"x": nil}}
	msgs := []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{textPart("go")}}}
	for _, id := range []string{"a", "b", "c"} {
		msgs = append(append(msgs, turn(id, empty, nil)), came(id, empty, id != "a", db.TakeLooksRow{Pictured: true})...)
	}
	first := withoutIdleLooks("m", msgs)
	if len(first) != 2 || !strings.Contains(first[1].Text(), "You looked 3 times in a row") {
		t.Fatalf("it is shown %d messages, the last %q; want its window, and how often it looked", len(first), first[len(first)-1].Text())
	}
	msgs = append(append(msgs, turn("d", step, thought)), came("d", step, true, db.TakeLooksRow{Pictured: true, Done: []string{"Pressed “OK”"}})...)
	msgs = append(append(msgs, turn("e", empty, nil)), came("e", empty, true, db.TakeLooksRow{Pictured: true})...)
	second := withoutIdleLooks("m", msgs)
	was, _ := json.Marshal(first)
	is, _ := json.Marshal(second[:min(len(first), len(second))])
	if string(was) != string(is) || len(second) != len(first)+4 {
		t.Errorf("of %d messages %d are left, and before the thoughts there was\n%s\nand is\n%s", len(msgs), len(second), was, is)
	}
	if last := second[len(second)-1].Text(); strings.Contains(last, "in a row") {
		t.Errorf("after a step it is told %q", last)
	}
	third := withoutIdleLooks("another", msgs) // which gets no thoughts back, so all of it is one span
	if last := third[len(third)-1].Text(); !strings.Contains(last, actNowBegins) || strings.Contains(last, "in a row") {
		t.Errorf("after a step with no thoughts it is told %q", last)
	}
}

// Looks are in a row only where nothing came between them: the fast model's steps stand there as told, and no turn
// of the agent's own.
func TestLooksAroundSomethingElseAreNotInARow(t *testing.T) {
	t.Parallel()
	idle := func(id string) []agent.Message {
		return []agent.Message{
			{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{{ID: id, Name: LookToolName, Arguments: json.RawMessage(`{"steps":[],"picture":true}`)}}},
			{Role: agent.RoleTool, ToolCallID: id, Content: []agent.Content{textPart(actNowBegins)}},
			{Role: agent.RoleUser, Attached: true, Content: []agent.Content{textPart("Attached by look for call " + id), {Type: agent.ContentImage, Blob: &agent.Blob{Ref: screenRef + id}}}},
		}
	}
	told := agent.Message{Role: agent.RoleUser, Content: []agent.Content{textPart("Meanwhile a step was done: press 4")}}
	for name, c := range map[string]struct {
		msgs []agent.Message
		row  bool
	}{
		"one after the other":  {slices.Concat(idle("a"), idle("b")), true},
		"with a step that was": {slices.Concat(idle("a"), []agent.Message{told}, idle("b")), false},
	} {
		got := withoutIdleLooks("m", c.msgs)
		if last := got[len(got)-1].Text(); strings.Contains(last, "2 times in a row") != c.row || !strings.Contains(last, actNowBegins) {
			t.Errorf("%s: it is told %q", name, last)
		}
	}
}

// keeps is a model that keeps what it was asked.
type keeps struct {
	agent.ModelClient
	asked []agent.Request
}

func (k *keeps) Complete(_ context.Context, req agent.Request) (agent.Response, error) {
	k.asked = append(k.asked, req)
	return agent.Response{}, nil
}

func (k *keeps) Stream(_ context.Context, req agent.Request) (agent.Stream, error) {
	k.asked = append(k.asked, req)
	return nil, errors.New("it only listens")
}

// It is so in every request of a run, whether it streams or not.
func TestNoRequestShowsALookThatDidNothing(t *testing.T) {
	t.Parallel()
	k := &keeps{}
	client, err := FastFirst(func(agent.Endpoint) (agent.ModelClient, error) { return k, nil })(agent.Endpoint{})
	if err != nil {
		t.Fatal(err)
	}
	req := agent.Request{Messages: []agent.Message{
		{Role: agent.RoleUser, Content: []agent.Content{textPart("go")}},
		{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{{ID: "c", Name: LookToolName, Arguments: json.RawMessage(`{"steps":[],"picture":true}`)}}},
		{Role: agent.RoleTool, ToolCallID: "c", Content: []agent.Content{textPart(nothingDone + "\n" + windowFollows)}},
		{Role: agent.RoleUser, Attached: true, Content: []agent.Content{textPart("Attached by look"), {Type: agent.ContentFile, Blob: &agent.Blob{Ref: screenRef + "l"}}}},
	}}
	_, _ = client.Complete(t.Context(), req)
	_, _ = client.Stream(t.Context(), req)
	if len(k.asked) != 2 {
		t.Fatalf("it was asked %d times", len(k.asked))
	}
	for i, r := range k.asked {
		if len(r.Messages) != 2 || !r.Messages[1].Attached {
			t.Errorf("request %d shows %+v", i, r.Messages)
		}
	}
}
