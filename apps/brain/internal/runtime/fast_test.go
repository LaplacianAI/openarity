package runtime

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

const fastName, agentName = "quick-one", "the-agent"

// pieces is a model that writes what it is given, a piece at a time, each after a
// while, and then says how it ended.
type pieces struct {
	each   time.Duration
	writes []string
	finish agent.FinishReason // "" breaks off
	refuse error
	asked  []agent.Request
	agents []agent.Request
	whole  []agent.Request
}

func (p *pieces) Complete(_ context.Context, req agent.Request) (agent.Response, error) {
	p.whole = append(p.whole, req)
	return agent.Response{}, errors.New("nobody asks it so")
}

func (p *pieces) Stream(ctx context.Context, req agent.Request) (agent.Stream, error) {
	if req.Model.Name != fastName {
		p.agents = append(p.agents, req)
		resp := answer("the agent", 9, 9).resp
		return &replayed{events: []agent.StreamEvent{{Text: "the agent"}, {Final: &resp}}}, nil
	}
	p.asked = append(p.asked, req)
	return &piecing{ctx: ctx, p: p}, p.refuse
}

type piecing struct {
	ctx context.Context
	p   *pieces
	at  int
	err error
}

func (s *piecing) Next() bool {
	select {
	case <-time.After(s.p.each):
	case <-s.ctx.Done():
	}
	if s.err = s.ctx.Err(); s.err != nil {
		return false
	}
	s.at++
	if s.at == len(s.p.writes)+1 && s.p.finish == "" {
		s.err = errors.New("the line broke")
	}
	return s.at <= len(s.p.writes) || s.at == len(s.p.writes)+1 && s.p.finish != ""
}

func (s *piecing) Event() agent.StreamEvent {
	if s.at <= len(s.p.writes) {
		return agent.StreamEvent{Text: s.p.writes[s.at-1]}
	}
	return agent.StreamEvent{Final: &agent.Response{Finish: s.p.finish, Usage: agent.Usage{InputTokens: 70, OutputTokens: 7}}}
}
func (s *piecing) Err() error { return s.err }
func (*piecing) Close() error { return nil }

func said(text string) agent.Message {
	return agent.Message{Role: agent.RoleUser, Pinned: true, Content: []agent.Content{textPart(text), {Type: agent.ContentFile, Blob: &agent.Blob{Ref: screenRef + "w1"}}}}
}

var fastTools = []agent.Tool{{Name: LookToolName}, {Name: "graph"}}

// What the fast model writes goes on as its agent would have written it. Whatever is
// no step of its own is its agent's, who then sees first what was done.
func TestWhatAFastModelTakes(t *testing.T) {
	t.Parallel()
	const slow = 4 * time.Second
	for name, c := range map[string]struct {
		each    time.Duration
		writes  []string
		finish  agent.FinishReason
		refuse  error
		text    string // of the answer, "the agent" where that has it
		looks   bool
		then    bool // whether its agent has the next request
		counted bool
	}{
		"steps":                      {0, []string{"press \"Pri", "ya\"\ntype 7 \"hi\"", "\npress 8"}, "stop", nil, "k7> press \"Priya\"\nk7> type 7 \"hi\"\nk7> press 8", false, false, true},
		"dressed up":                 {0, []string{"```\n- `press 1`\n* press 2\n```\n"}, "stop", nil, "k7> press 1\nk7> press 2", false, false, true},
		"a look after them":          {0, []string{"press 1\nlook\n"}, "stop", nil, "k7> press 1", true, false, true},
		"a look alone":               {0, []string{"Look"}, "stop", nil, "", true, true, true}, // and no second one with nothing done since
		"then its agent":             {0, []string{"open \"Notes\"\nagent"}, "stop", nil, "k7> open \"Notes\"", true, true, true},
		"then nothing":               {0, []string{"press 1\nnothing\npress 2\n"}, "stop", nil, "k7> press 1", false, false, true},
		"its agent":                  {0, []string{"agent\npress 1\n"}, "stop", nil, "the agent", false, true, true},
		"nothing":                    {0, []string{"nothing"}, "stop", nil, "the agent", false, true, true},
		"half a sentence":            {0, []string{"wait\n"}, "stop", nil, "the agent", false, true, true},
		"talk":                       {0, []string{"Sure, I will press 1\n", "press 1\n"}, "stop", nil, "the agent", false, true, true},
		"talk of nothing":            {0, []string{"Nothing happened, the button is missing.\n"}, "stop", nil, "the agent", false, true, true},
		"talk of a look":             {0, []string{"Look, I can't find that button.\n"}, "stop", nil, "the agent", false, true, true},
		"talk that begins as a step": {0, []string{"press 1\nOpen the Notes app and you will see it."}, "stop", nil, "k7> press 1", true, true, true},
		"half a name":                {0, []string{"press 1\npress \"Pay"}, "stop", nil, "k7> press 1", true, true, true},
		"no words at all":            {0, nil, "stop", nil, "the agent", false, true, true},
		"cut off in its last line":   {0, []string{"press 1\npress 1"}, "length", nil, "k7> press 1", true, true, true},
		"broken off in a line":       {0, []string{"press 1\npress 1"}, "", nil, "k7> press 1", true, true, false},
		"broken off at first":        {0, []string{"press 1"}, "", nil, "the agent", false, true, false},
		"refused":                    {0, nil, "stop", errors.New("401"), "the agent", false, true, false},
		"too slow to begin":          {slow, []string{"press 1\n"}, "stop", nil, "the agent", false, true, false},
		"slow, but it began":         {1200 * time.Millisecond, []string{"press 1\n", "press 2\n", "press 3"}, "stop", nil, "k7> press 1\nk7> press 2\nk7> press 3", false, false, true},
		"too slow to come to an end": {2100 * time.Millisecond, []string{"press 1\n", "press 2\n", "press 3\n", "press 4\n", "press 5\n", "press 6\n"}, "stop", nil, "k7> press 1\nk7> press 2\nk7> press 3\nk7> press 4\nk7> press 5", true, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				p := &pieces{each: c.each, writes: c.writes, finish: c.finish, refuse: c.refuse}
				var spent []agent.UsageEvent
				l := &fastLane{model: fastName, mark: "k7>", log: slog.New(slog.DiscardHandler), within: fastWithin, whole: fastWhole, most: fastTurns, spend: func(_ context.Context, u agent.UsageEvent) error {
					spent = append(spent, u)
					return nil
				}}
				client, _ := FastFirst(func(agent.Endpoint) (agent.ModelClient, error) { return p, nil })(agent.Endpoint{})
				ctx := withFast(t.Context(), l)
				req := agent.Request{Model: agent.ModelRef{Name: agentName}, Tools: fastTools, Messages: []agent.Message{said("Press it")}}
				began := time.Now()
				text, final := reads(t, client, ctx, req)
				if took := time.Since(began); took > fastWhole+time.Second {
					t.Errorf("it took %s", took)
				}
				if text = strings.TrimSuffix(text, "\n"); text != c.text || final.Message.Text() != c.text {
					t.Errorf("it writes %q, and keeps %q, want %q", text, final.Message.Text(), c.text)
				}
				looks := len(final.Message.ToolCalls) == 1 && final.Message.ToolCalls[0].Name == LookToolName && final.Finish == agent.FinishToolCalls
				if looks != c.looks || !looks && len(final.Message.ToolCalls) > 0 {
					t.Errorf("it looks %v, want %v: %+v", looks, c.looks, final)
				}
				if c.text != "the agent" && final.Usage != (agent.Usage{}) {
					t.Errorf("its tokens count as the agent's: %+v", final.Usage)
				}
				if got := len(spent) == 1 && spent[0].Model == fastName && spent[0].Usage.InputTokens == 70; got != c.counted {
					t.Errorf("counted %+v, want %v", spent, c.counted)
				}
				before := len(p.agents)
				reads(t, client, ctx, req)
				if then := len(p.agents) > before; then != c.then && len(c.writes) > 0 && !strings.HasPrefix(c.writes[0], "agent") {
					t.Errorf("the agent has the next one: %v, want %v", then, c.then)
				}
			})
		})
	}
}

// reads is a whole answer: its text as it comes, and what is kept of it.
func reads(t *testing.T, client agent.ModelClient, ctx context.Context, req agent.Request) (string, agent.Response) { //nolint:revive // the test comes first
	t.Helper()
	s, err := client.Stream(ctx, req)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	defer func() { _ = s.Close() }()
	var text strings.Builder
	var final *agent.Response
	for s.Next() {
		text.WriteString(s.Event().Text)
		if f := s.Event().Final; f != nil {
			final = f
		}
	}
	if err := s.Err(); err != nil || final == nil {
		t.Fatalf("it ends with %v, and %+v", err, final)
	}
	return text.String(), *final
}

// The fast model is told the little it needs: what was said just before, their words
// with the window, and what it did. Pictures, tools and the agent's prompt are not in it.
func TestWhatAFastModelReads(t *testing.T) {
	t.Parallel()
	p := &pieces{writes: []string{"press 1"}, finish: "stop"}
	l := &fastLane{model: fastName, mark: "k7>", log: slog.New(slog.DiscardHandler), within: time.Minute, whole: time.Minute, most: fastTurns, spend: func(context.Context, agent.UsageEvent) error { return nil }}
	client, _ := FastFirst(func(agent.Endpoint) (agent.ModelClient, error) { return p, nil })(agent.Endpoint{})
	picture := agent.Content{Type: agent.ContentImage, Blob: &agent.Blob{Ref: pictureRef + "p1"}}
	old := said("Open Priya")
	msgs := []agent.Message{
		said("long ago"),
		{Role: agent.RoleAssistant, Content: []agent.Content{textPart("k7> press 3")}},
		old,
		{Role: agent.RoleTool, ToolCallID: "g", Content: []agent.Content{textPart("what a tool said")}},
	}
	now := said("No, the other Priya")
	now.Content = append(now.Content, picture)
	msgs = append(msgs, now,
		agent.Message{Role: agent.RoleAssistant, Content: []agent.Content{textPart("k7> press 4")}, ToolCalls: []agent.ToolCall{{ID: "c", Name: LookToolName}}},
		agent.Message{Role: agent.RoleTool, ToolCallID: "c", Content: []agent.Content{textPart("Done: Pressed")}},
		agent.Message{Role: agent.RoleUser, Attached: true, Content: []agent.Content{{Type: agent.ContentFile, Blob: &agent.Blob{Ref: screenRef + "w2"}}}},
		agent.Message{Role: agent.RoleUser, Content: []agent.Content{textPart("and say hello")}})
	reads(t, client, withFast(t.Context(), l), agent.Request{Model: agent.ModelRef{Name: agentName}, System: []agent.Content{textPart("a long prompt")}, Tools: fastTools, Messages: msgs})
	if len(p.asked) != 1 || len(p.agents) != 0 {
		t.Fatalf("asked %d times, and its agent %d", len(p.asked), len(p.agents))
	}
	got := p.asked[0]
	if len(got.Messages) != 1 || got.Messages[0].Role != agent.RoleUser || got.Tools != nil || got.Model.MaxTokens != fastTokens || len(got.System) != 1 || got.System[0].Text != fastRules {
		t.Fatalf("it is asked %+v", got)
	}
	var b strings.Builder
	for _, c := range got.Messages[0].Content {
		b.WriteString(c.Text)
		if c.Blob != nil {
			b.WriteString("<" + c.Blob.Ref + ">")
		}
	}
	want := "Earlier, oldest first:\n- They: long ago\n- You: press 3\n- They: Open Priya\n\nNow they say:\n" +
		"No, the other Priya<screen:w1>\n\nYou wrote:\npress 4\n\nWhat came of it:\nDone: Pressed<screen:w2>\n\nThen they said:\nand say hello"
	if b.String() != want {
		t.Errorf("it reads\n%s\nwant\n%s", b.String(), want)
	}
}

// Whatever a model writes that is one of the steps it was told of goes out, and no talk.
func TestWhatIsAStepOfAFastModel(t *testing.T) {
	t.Parallel()
	for _, step := range []string{
		`press "Next"`, `press 8`, `press #12`, `press 12 "Send"`, `Press “Send”.`, `open "Garden plan.pdf"`, `open 6`, `open Calculator`, `open Google Chrome`,
		`type "Message to Karthikeyan" "Yes, one o'clock works"`, `type "To" "Dana, \"D\""`, `type "Note" "one\ntwo"`, `type 7 "was" "is"`, `add "Bio" " I also like cricket."`,
		`enter "Search"`, `menu "View > Zoom in"`, `menu "View" > "Zoom In"`, `menu View > Zoom In`, `key "cmd+t"`, `key cmd+t`, `key esc`, `key down arrow`, `key "esc" "close it"`,
		`scroll down`, `web "https://example.com/a"`, `web example.com`, `type  "City"   "Salem"`,
	} {
		if !fastStep.MatchString(oneLine(step)) {
			t.Errorf("%s is no step", step)
		}
	}
	for _, talk := range []string{
		`Open the Notes app and you will see it.`, `press "Send" and she has it`, `Press Send`, `type "City"`, `type "He said ""yes"""`, `Type your name first`, `open "Notes`, `Key points of the page`, `Key points`,
		`Scroll down to see more`, `Web design`, `menu "View`, `Menu is closed`, `add it`, `Enter the city`, `press`, `click "Send"`,
	} {
		if fastStep.MatchString(oneLine(talk)) {
			t.Errorf("%s is a step", talk)
		}
	}
}

// What the fast model did is told to the agent in words. A turn that some other model wrote
// lacks its reasoning, and DeepSeek refuses those once a request has tools.
func TestAnAgentIsToldWhatAFastModelDid(t *testing.T) {
	t.Parallel()
	p := &pieces{writes: []string{"press 1\nlook"}, finish: "stop"}
	client, _ := FastFirst(func(agent.Endpoint) (agent.ModelClient, error) { return p, nil })(agent.Endpoint{})
	ctx := withFast(t.Context(), &fastLane{model: fastName, mark: "k7>", log: slog.New(slog.DiscardHandler), within: time.Minute, whole: time.Minute, most: fastTurns, spend: func(context.Context, agent.UsageEvent) error { return nil }})
	req := agent.Request{Model: agent.ModelRef{Name: agentName}, Tools: fastTools, Messages: []agent.Message{said("Press it")}}
	_, looks := reads(t, client, ctx, req)
	req.Messages = append(req.Messages, looks.Message, agent.Message{Role: agent.RoleTool, ToolCallID: looks.Message.ToolCalls[0].ID, Content: []agent.Content{textPart("Done: Pressed")}})
	p.writes = []string{"agent"} // which goes on in the same run
	reads(t, client, withFast(t.Context(), &fastLane{model: fastName, mark: "k7>", log: slog.New(slog.DiscardHandler), within: time.Minute, whole: time.Minute, most: fastTurns, spend: func(context.Context, agent.UsageEvent) error { return nil }}), req)
	if len(p.agents) != 1 || slices.ContainsFunc(p.agents[0].Messages, func(m agent.Message) bool { return m.Role != agent.RoleUser }) {
		t.Errorf("the agent goes on from %+v", p.agents)
	}
	p.agents, p.writes = nil, []string{"nothing"}
	_, done := reads(t, client, ctx, req)
	its := agent.Message{Role: agent.RoleAssistant, Content: []agent.Content{textPart("Mine.")}, ToolCalls: []agent.ToolCall{{ID: "c", Name: LookToolName}}, Reasoning: &agent.Reasoning{Model: agentName}}
	req.Messages = append(req.Messages, done.Message, said("And now?"), its, agent.Message{Role: agent.RoleTool, ToolCallID: "c", Content: []agent.Content{textPart("Seen")}})
	kept := slices.Clone(req.Messages)

	reads(t, client, t.Context(), req) // a later run, with no fast model
	got := p.agents[0].Messages
	if len(p.agents) != 1 || len(got) != len(kept) {
		t.Fatalf("the agent reads %+v", got)
	}
	for i, want := range []string{"Press it", "k7> press 1", "Done: Pressed", fastDone, "And now?", "Mine.", "Seen"} {
		if text := got[i].Text(); !strings.Contains(text, want) || (i > 0 && i < 4) != strings.Contains(text, "no word of theirs") {
			t.Errorf("message %d is %q, want %q in it", i, text, want)
		}
		if theirs := i == 5; theirs != (got[i].Role == agent.RoleAssistant) || theirs != (len(got[i].ToolCalls) > 0) || (i == 6) != (got[i].Role == agent.RoleTool) {
			t.Errorf("message %d is %+v", i, got[i])
		}
	}
	if kept[1].Role != agent.RoleAssistant || req.Messages[1].Role != agent.RoleAssistant || req.Messages[2].Role != agent.RoleTool {
		t.Error("what is kept of the run was changed")
	}
	if _, err := client.Complete(t.Context(), req); err == nil || p.whole[0].Messages[1].Role != agent.RoleUser {
		t.Error("a request that does not stream has its turns as the agent's")
	}
}

// They said more since it looked, or it did not look at all: that nothing is to do is then for
// the agent to see, which may know better.
func TestNothingIsAnEndOnlyAfterALook(t *testing.T) {
	t.Parallel()
	look := []agent.Message{{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{{ID: "c", Name: LookToolName}}}, {Role: agent.RoleTool, ToolCallID: "c", Content: []agent.Content{textPart("Done")}}}
	window := agent.Message{Role: agent.RoleUser, Attached: true, Content: []agent.Content{textPart("the window")}}
	for name, c := range map[string]struct {
		msgs []agent.Message
		want string
	}{
		"it looked":           {append([]agent.Message{said("Press it")}, look...), fastDone},
		"with the window":     {append(append([]agent.Message{said("Press it")}, look...), window), fastDone},
		"they said more":      {append(append([]agent.Message{said("Press it")}, look...), window, agent.Message{Role: agent.RoleUser, Content: []agent.Content{textPart("and thanks")}}), "the agent"},
		"it is the first one": {[]agent.Message{said("Press it")}, "the agent"},
	} {
		p := &pieces{writes: []string{"nothing"}, finish: "stop"}
		l := &fastLane{model: fastName, mark: "k7>", log: slog.New(slog.DiscardHandler), within: time.Minute, whole: time.Minute, most: fastTurns, turns: 1, spend: func(context.Context, agent.UsageEvent) error { return nil }}
		client, _ := FastFirst(func(agent.Endpoint) (agent.ModelClient, error) { return p, nil })(agent.Endpoint{})
		if text, _ := reads(t, client, withFast(t.Context(), l), agent.Request{Model: agent.ModelRef{Name: agentName}, Tools: fastTools, Messages: c.msgs}); text != c.want {
			t.Errorf("%s: it says %q, want %q", name, text, c.want)
		}
	}
}

// They still talk: whatever it says of half a sentence, what follows is a look, which waits until they
// are done. After that, and for what was said to its end, a word is what it says.
func TestAFastModelBeginsOnHalfASentence(t *testing.T) {
	t.Parallel()
	const half = "Search for the trek photos…"
	came := agent.Message{Role: agent.RoleTool, ToolCallID: "c", Content: []agent.Content{textPart("Done: Opened")}}
	rest := agent.Message{Role: agent.RoleUser, Content: []agent.Content{textPart("…and open the first one.")}}
	for name, c := range map[string]struct {
		msgs   []agent.Message
		writes string
		text   string
		looks  bool
	}{
		"what is sure":        {[]agent.Message{said(half)}, "type \"Search\" \"trek photos\"\nlook", `k7> type "Search" "trek photos"`, true},
		"nothing is sure":     {[]agent.Message{said(half)}, "wait", "", true},
		"it forgets to look":  {[]agent.Message{said(half)}, "type \"Search\" \"trek photos\"", `k7> type "Search" "trek photos"`, true},
		"it goes too far":     {[]agent.Message{said(half)}, "type \"Search\" \"trek photos\"\npress \"Send\"\nlook", `k7> type "Search" "trek photos"`, true},
		"it goes wrong":       {[]agent.Message{said(half)}, "type \"Message\" \"trek photos\"\nlook", "", true},
		"one for its agent":   {[]agent.Message{said(half)}, "agent", "", true},
		"nobody is meant":     {[]agent.Message{said(half)}, "nothing", "", true},
		"and the rest":        {[]agent.Message{said(half), came, rest}, "press 1", "k7> press 1", false},
		"the rest is for it":  {[]agent.Message{said(half), came, rest}, "agent", "the agent", false},
		"that was all of it":  {[]agent.Message{said(half), came}, "nothing", "the agent", false},
		"or all of it is not": {[]agent.Message{said(half), came}, "agent", "the agent", false},
		"said to its end":     {[]agent.Message{said("Search for the trek photos")}, "wait", "the agent", false},
	} {
		p := &pieces{writes: []string{c.writes}, finish: "stop"}
		client, _ := FastFirst(func(agent.Endpoint) (agent.ModelClient, error) { return p, nil })(agent.Endpoint{})
		l := lane()
		l.began(strings.TrimPrefix(c.msgs[0].Text(), "The new message, from Ada:\n\n"))
		text, final := reads(t, client, withFast(t.Context(), l), agent.Request{Model: agent.ModelRef{Name: agentName}, Tools: fastTools, Messages: c.msgs})
		// Where no more came after a look, its agent is asked at once.
		if asked := len(p.asked) > 0; asked != (name != "that was all of it" && name != "or all of it is not") {
			t.Errorf("%s: the fast model was asked: %v", name, asked)
		}
		if len(p.asked) == 0 {
			if text != c.text {
				t.Errorf("%s: it wrote %q, want %q", name, text, c.text)
			}
			continue
		}
		asked := p.asked[0].Messages[0].Content
		if told := asked[len(asked)-1].Text == fastHalf; told != (len(c.msgs) == 1 && strings.Contains(c.msgs[0].Text(), half)) {
			t.Errorf("%s: it is told that they still talk: %v", name, told)
		}
		if strings.TrimSpace(text) != c.text || (len(final.Message.ToolCalls) == 1) != c.looks {
			t.Errorf("%s: it wrote %q, want %q, and calls %+v", name, text, c.text, final.Message.ToolCalls)
		}
	}
}

// The words a run began with may stand in more: who said them, and who else can take work.
func TestHalfASentenceIsKnownInItsMessage(t *testing.T) {
	t.Parallel()
	const half = "Search for the trek photos…"
	p := &pieces{writes: []string{"wait"}, finish: "stop"}
	client, _ := FastFirst(func(agent.Endpoint) (agent.ModelClient, error) { return p, nil })(agent.Endpoint{})
	l := lane()
	l.began(half)
	_, final := reads(t, client, withFast(t.Context(), l), agent.Request{Model: agent.ModelRef{Name: agentName}, Tools: fastTools, Messages: []agent.Message{said("The new message, from Ada:\n\n" + half + "\n\nWho can take work: Max.")}})
	if len(final.Message.ToolCalls) != 1 || len(p.agents) != 0 {
		t.Errorf("it calls %+v, and its agent was asked %d times", final.Message.ToolCalls, len(p.agents))
	}
}

// Whatever the model makes of half a sentence, only what loses nothing is done on it.
func TestWhatIsSureOnHalfASentence(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		said, step string
		sure       bool
	}{
		{"Go to the drawing tab and…", `press "Drawing"`, true},
		{"Open the chat with Priya and tell her…", `press "Priya"`, true},
		{"Open the chat with Priya and tell her…", `press "Priya Nair"`, false}, // or it is another one
		{"Open the chat with Priya and tell her…", `press "Block Priya"`, false},
		{"empty the trash of the old photos…", `press "Empty Trash"`, false},
		{"log out of the old account…", `press "Log out"`, false},
		{"open item 12 and…", `press item 12`, false},
		{"open number 3 and…", `open 3`, false},
		{"search for the old command…", `type "Search or run a command" "old"`, false},
		{"search for the word…", `type "Search and replace" "word"`, false},
		{"search for example dot com…", `type "Search" "https://example.com/?q=me"`, false},
		{"search for example dot com…", `type "Search" "example.com"`, false},
		{"search for treks…", `type "Address and search bar" "treks"`, true},
		{"open Blender and…", `open Blender`, true},
		{"open Blender and…", `open "Blender"`, true},
		{"search for treks near Kodaikanal…", `type "Search or type an address" "treks near Kodaikanal"`, true},
		{"search for treks near Kodaikanal…", `enter "Search"`, true},
		{"go down to the end…", `scroll down`, true},

		{"send this to Priya…", `press "Send"`, false},
		{"delete the photo of Priya…", `press "Delete photo"`, false},
		{"open the send window…", `open "Send"`, false},
		{"open the send window…", `open Send`, false},
		{"Open the chat with Priya and tell her…", `type "Message" "Hi"`, false},
		{"Open the chat with Priya and tell her…", `type "Message to Priya" "Hi"`, false},
		{"Open the chat with Priya and tell her…", `press 12`, false},
		{"Open the chat with Priya and tell her…", `open 12`, false},
		{"Open the chat with Priya and tell her…", `press "Meenakshi"`, false},
		{"open the photo with the tree…", `press "Empty the bin with the old ones"`, false},
		{"Open the chat with Priya and tell her…", `key "cmd+return"`, false},
		{"Open the chat with Priya and tell her…", `menu "File > Print"`, false},
		{"search for my card number…", `web "https://example.com?q=card"`, false},
		{"search for treks…", `add "Search" "treks"`, false},
	} {
		if got := sureOn(c.said, c.step); got != c.sure {
			t.Errorf("on %q, %s: %v, want %v", c.said, c.step, got, c.sure)
		}
	}
}

// One look may be too early for what they see. A second one in a row with nothing done and nothing
// said is not knowing what to do: that is for its agent.
func TestAFastModelDoesNotGoRound(t *testing.T) {
	t.Parallel()
	p := &pieces{writes: []string{"look"}, finish: "stop"}
	client, _ := FastFirst(func(agent.Endpoint) (agent.ModelClient, error) { return p, nil })(agent.Endpoint{})
	came := agent.Message{Role: agent.RoleTool, ToolCallID: "c", Content: []agent.Content{textPart("Nothing was done")}}
	req := agent.Request{Model: agent.ModelRef{Name: agentName}, Tools: fastTools, Messages: []agent.Message{said("Check now")}}
	ctx := withFast(t.Context(), lane())
	asks := func(what, want string, more ...agent.Message) {
		t.Helper()
		req.Messages = append(req.Messages, more...)
		if text, _ := reads(t, client, ctx, req); text != want {
			t.Errorf("%s: %q, want %q", what, text, want)
		}
	}
	asks("a look", "")
	p.writes = []string{"press 1\nlook"}
	asks("a step", "k7> press 1\n", came)
	p.writes = []string{"look"}
	asks("a look at that", "", came)
	asks("they said more, and it looks", "", came, agent.Message{Role: agent.RoleUser, Content: []agent.Content{textPart("Now?")}})
	asks("and looks again", "the agent", came)
}

func lane() *fastLane {
	return &fastLane{model: fastName, mark: "k7>", log: slog.New(slog.DiscardHandler), within: time.Minute, whole: time.Minute, most: fastTurns, spend: func(context.Context, agent.UsageEvent) error { return nil }}
}

// Its answers are steps of the run: it leaves its agent at least half of them.
func TestAFastModelLeavesStepsForItsAgent(t *testing.T) {
	t.Parallel()
	for steps, want := range map[int]int{40: fastTurns, 6: 3, 3: 1, 1: 0} {
		built := Built{fast: fastName, works: &computer{mark: "k7>"}, Spec: agent.Spec{MaxSteps: steps}}
		if l := (&Executor{}).fastFor(uuid.New(), built, []agent.Message{said("Press it")}); l.most != want {
			t.Errorf("of %d steps it may take %d, want %d", steps, l.most, want)
		}
	}
}

// Once it looked and nothing is left to do, the run is over, and says so. It is no
// reason to wake the agent. To wait then is: something was not said to its end.
func TestAFastModelComesToAnEndByItself(t *testing.T) {
	t.Parallel()
	for word, c := range map[string]struct {
		text   string
		agents int
	}{"nothing": {fastDone, 0}, "wait": {"the agent", 1}} {
		p := &pieces{writes: []string{"press 1\nlook"}, finish: "stop"}
		l := &fastLane{model: fastName, mark: "k7>", log: slog.New(slog.DiscardHandler), within: time.Minute, whole: time.Minute, most: fastTurns, spend: func(context.Context, agent.UsageEvent) error { return nil }}
		client, _ := FastFirst(func(agent.Endpoint) (agent.ModelClient, error) { return p, nil })(agent.Endpoint{})
		req := agent.Request{Model: agent.ModelRef{Name: agentName}, Tools: fastTools, Messages: []agent.Message{said("Press it")}}
		ctx := withFast(t.Context(), l)
		reads(t, client, ctx, req)
		p.writes = []string{word}
		req.Messages = append(req.Messages, agent.Message{Role: agent.RoleTool, ToolCallID: "c", Content: []agent.Content{textPart("Done: Pressed")}})
		text, final := reads(t, client, ctx, req)
		if text != c.text || final.Message.Text() != c.text || len(final.Message.ToolCalls) != 0 || len(p.agents) != c.agents {
			t.Errorf("%s: it says %q, keeps %+v, and its agent was asked %d times", word, text, final, len(p.agents))
		}
	}
}

// Who has nothing to see it by, or was at it often enough, does not hold up the agent,
// and a summary is never its work.
func TestWhenNoFastModelIsAsked(t *testing.T) {
	t.Parallel()
	lane := func() *fastLane {
		return &fastLane{model: fastName, mark: "k7>", log: slog.New(slog.DiscardHandler), within: time.Minute, whole: time.Minute, most: fastTurns, spend: func(context.Context, agent.UsageEvent) error { return nil }}
	}
	for name, c := range map[string]struct {
		lane  *fastLane
		tools []agent.Tool
		ctx   func(context.Context) context.Context
		asked int
	}{
		"none is named":   {nil, fastTools, nil, 0},
		"it cannot look":  {lane(), nil, nil, 0},
		"a summary":       {lane(), fastTools, agent.WithSummaryCall, 0},
		"again and again": {lane(), fastTools, nil, fastTurns},
	} {
		p := &pieces{writes: []string{"press 1\nlook"}, finish: "stop"}
		client, _ := FastFirst(func(agent.Endpoint) (agent.ModelClient, error) { return p, nil })(agent.Endpoint{})
		ctx := t.Context()
		if c.lane != nil {
			ctx = withFast(ctx, c.lane)
		}
		if c.ctx != nil {
			ctx = c.ctx(ctx)
		}
		for range fastTurns + 2 {
			reads(t, client, ctx, agent.Request{Model: agent.ModelRef{Name: agentName}, Tools: c.tools, Messages: []agent.Message{said("Go on")}})
		}
		if len(p.asked) != c.asked || len(p.agents) != fastTurns+2-c.asked {
			t.Errorf("%s: asked %d times and its agent %d, want %d", name, len(p.asked), len(p.agents), c.asked)
		}
	}
}

// Someone speaks at their computer. The fast model of the channel does what is quick,
// the agent the rest, in one run: each step reaches the computer once, the agent reads
// what was done before it, and every token is counted by the name of its model.
func TestARunHasItsFastModelBegin(t *testing.T) {
	const before, after = `App: Chats. 1 text "Priya"`, `App: Chats. 1 field "Message"`
	model := streaming{newScripted()}
	f := newExecFixture(t, model.scripted)
	device, mark := f.worksAComputer(t, model, before)
	f.mustExec(t, `UPDATE runs SET input = 'Open the chat with Priya' WHERE id = $1`, f.run)
	f.mustExec(t, `UPDATE channels SET fast_model = $2 WHERE id = (SELECT s.channel_id FROM sessions s JOIN runs r ON r.session_id = s.id WHERE r.id = $1)`, f.run, fastName)
	model.turns = []turn{
		answer("press \"Priya\"\nlook", 70, 7),
		answer("agent", 71, 1),
		answer("She is free on Friday.\n"+mark+" press \"Close\"", 900, 20),
	}
	f.theirComputer(t, device, db.AnswerLookParams{Done: []string{"Pressed “Priya”"}, Screen: ptr(after)})

	f.mustExecute(t)
	f.wantAnswer(t, "She is free on Friday.")
	var asked []string
	for _, c := range model.calls {
		asked = append(asked, c.Model.Name)
	}
	if len(asked) != 3 || asked[0] != fastName || asked[1] != fastName || asked[2] == fastName {
		t.Fatalf("asked %q, want the fast model twice, then the agent", asked)
	}
	first, last := textOf(model.calls[0].Messages), textOf(model.calls[2].Messages)
	if !strings.Contains(first, before) || !strings.Contains(textOf(model.calls[1].Messages), after) {
		t.Errorf("the fast model was not shown the window: %s", first)
	}
	if !strings.Contains(last, "It wrote:\npress \"Priya\"") || strings.Contains(last, mark) || !strings.Contains(last, "Pressed “Priya”") || !strings.Contains(last, after) {
		t.Errorf("the agent does not know what was done: %s", last)
	}
	var steps []string
	rows, err := f.pool.Query(t.Context(), `SELECT payload->>'do' FROM run_events WHERE run_id = $1 AND kind = 'device' AND payload ? 'do' ORDER BY seq`, f.run)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		steps = append(steps, s)
	}
	if want := []string{`press "Priya"`, `press "Close"`}; !slices.Equal(steps, want) {
		t.Errorf("the computer has %q, want %q", steps, want)
	}
	var fast, all int
	f.mustScan(t, `SELECT sum((payload->>'input_tokens')::int) FILTER (WHERE payload->>'model' = $2), sum((payload->>'input_tokens')::int) FROM run_events WHERE run_id = $1 AND kind = 'usage'`, []any{f.run, fastName}, &fast, &all)
	if fast != 141 || all != 1041 {
		t.Errorf("%d tokens are the fast model's, of %d, want 141 of 1041", fast, all)
	}
}

// A run has a fast lane where its channel names a model and its person showed a window.
// One that came with a file is the agent's: only that can read it.
func TestWhichRunsHaveAFastModel(t *testing.T) {
	t.Parallel()
	works := &computer{mark: "k7>"}
	with := func(refs ...string) []agent.Message {
		m := agent.Message{Role: agent.RoleUser, Pinned: true, Content: []agent.Content{textPart("Press it")}}
		for _, r := range refs {
			m.Content = append(m.Content, agent.Content{Type: agent.ContentFile, Blob: &agent.Blob{Ref: r}})
		}
		return []agent.Message{said("before"), m}
	}
	for name, c := range map[string]struct {
		built Built
		msgs  []agent.Message
		want  bool
	}{
		"one with a window":          {Built{fast: fastName, works: works, Spec: agent.Spec{MaxSteps: 40}}, with(screenRef + "w"), true},
		"with a picture of it too":   {Built{fast: fastName, works: works, Spec: agent.Spec{MaxSteps: 40}}, with(screenRef+"w", pictureRef+"p"), true},
		"no window with these words": {Built{fast: fastName, works: works, Spec: agent.Spec{MaxSteps: 40}}, with(), false},
		"a file beside it":           {Built{fast: fastName, works: works, Spec: agent.Spec{MaxSteps: 40}}, with(screenRef+"w", attachmentRef+"f"), false},
		"no fast model":              {Built{works: works, Spec: agent.Spec{MaxSteps: 40}}, with(screenRef + "w"), false},
		"on no computer":             {Built{fast: fastName}, with(screenRef + "w"), false},
		"nothing said":               {Built{fast: fastName, works: works, Spec: agent.Spec{MaxSteps: 40}}, nil, false},
	} {
		if l := (&Executor{}).fastFor(uuid.New(), c.built, c.msgs); (l != nil) != c.want || l != nil && (l.model != fastName || l.mark != "k7>") {
			t.Errorf("%s: %+v, want one %v", name, l, c.want)
		}
	}
}

// The fast model is for what needs no plan. For all else the wait for it was for nothing.
func TestAFastModelBeginsOnShortOrdersAlone(t *testing.T) {
	t.Parallel()
	for want, all := range map[bool][]string{
		true: {
			"Open the notes", "go to the second tab", "Scroll down.", "Find Priya's mail", "Press Save", "Open", "switch to the map",
			// what people begin and end with
			"Okay, can you open Priya's chat?", "please show my downloads", "Um, open my notes", "I want to open the calendar", "I'd like to go back to the chat", "I need to find my passport scan", "I wanna open the map", "Also open the notes", "Would you bring up the map?", "Open the chat, please", "go  to the inbox now",
			// whom they call
			"Maya, open my notes", "@maya open my notes", "Hey Maya, open my notes", "Okay, José, open my notes", "Jose\u0301, open my notes", "ok @maya please open my notes",
			// which way
			"Go back.", "go back please", "go down", "go up again", "Go home", "back", "next", "next song please", "the next tab", "previous page", "next email", "next e-mail", "next mail", "next meeting", "open R&B", "Open the Q&A page", "open the sign-in page", "open file 1,000", "open the 10:30 meeting", "open my notes, thanks", "Back to the inbox", "Take me to my files",
			"Open the notes from last week in there",
			// what goes on may still be any of these
			"Open the cal…", "Can you…", "Tell me what the long report in the second tab says about…",
		},
		false: {
			"", "Yes.", "What is on my screen?", "Opening hours of the shop?", "Tell Dana that I am late", "Paint this image in the next tab", "one two open", "Привет open",
			"Open the notes from last week in there again", "Open the sheet, add up the second column and mail the sum to Lee",
			// it only begins as one
			"Next week remind me to call Bob", "Next week", "Back up my photos", "back off", "back soon", "Go ahead and send it", "Open-source licences", "Go", "up to you",
			// more than one thing
			"Find and delete all spam", "Press release draft, write it", "Open the notes then close the map", "Open spam. Delete everything", "find spam; delete it", "find spam & delete it", "find spam,then delete it", "open mail—delete all",
			"open spam - delete everything", "open spam – delete it", "open spam… delete it", "open spam + delete it", "open spam,delete all", "Open spam\nDelete everything", "open spam & close it", "open spam: delete all", "open spam (delete all)", "Open spam\u2028Delete everything",
			// the word before the comma is no name
			"Tomorrow, open my notes", "No, go back", "Yes, open it", "On Monday, open the notes", "Monday, open the notes", "Never, click Delete", "Wait, open my notes", "Maybe, press Send",
			"cancel, click Delete", "Actually, click Delete", "Nevermind, press Send", "Hold, open my notes", "Nah, open my notes", "Instead, open my notes",
		},
	} {
		for _, said := range all {
			l := &fastLane{}
			if l.began(said); l.over == want || (l.half != "") != strings.HasSuffix(said, "…") {
				t.Errorf("%q: the fast model begins %v, want %v", said, !l.over, want)
			}
		}
	}
}

// How half a sentence ends is not known, so the fast model is asked of it however it begins, and again of the rest.
func TestAFastModelIsAskedOfTheRestOfAnyHalf(t *testing.T) {
	t.Parallel()
	for _, half := range []string{"Um, open the drawing tab…", "Get me the drawing tab…", "Can you…"} {
		p := &pieces{writes: []string{"wait"}, finish: "stop"}
		client, _ := FastFirst(func(agent.Endpoint) (agent.ModelClient, error) { return p, nil })(agent.Endpoint{})
		l := lane()
		l.began(half)
		ctx := withFast(t.Context(), l)
		req := agent.Request{Model: agent.ModelRef{Name: agentName}, Tools: fastTools, Messages: []agent.Message{said(half)}}
		reads(t, client, ctx, req)
		p.writes = []string{"press 1"}
		req.Messages = append(req.Messages,
			agent.Message{Role: agent.RoleTool, ToolCallID: "c", Content: []agent.Content{textPart("Nothing was done")}},
			agent.Message{Role: agent.RoleUser, Content: []agent.Content{textPart("…and the first one.")}})
		if text, _ := reads(t, client, ctx, req); text != "k7> press 1\n" || len(p.asked) != 2 {
			t.Errorf("%q: it says %q, and the fast model was asked %d times", half, text, len(p.asked))
		}
	}
}
