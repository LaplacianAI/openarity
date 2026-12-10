package slack_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

const surfaceRef = "6f1c2a8e-4b1d-4c55-9a3e-2f7b8c9d0e11:7"

type drawn struct {
	Channel  string `json:"channel"`
	ThreadTS string `json:"thread_ts"`
	Text     string `json:"text"`
	Blocks   []struct {
		Type     string `json:"type"`
		BlockID  string `json:"block_id"`
		Text     string `json:"text"`
		Elements []struct {
			Type     string `json:"type"`
			ActionID string `json:"action_id"`
			Value    string `json:"value"`
			Text     any    `json:"text"`
			Options  []struct {
				Text  struct{ Text string } `json:"text"`
				Value string                `json:"value"`
			} `json:"options"`
		} `json:"elements"`
	} `json:"blocks"`
}

func shown(t *testing.T, in, by string) *gateway.Shown {
	t.Helper()
	s, err := surface.Parse([]byte(in), nil)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := s.Message("call-1")
	if err != nil {
		t.Fatal(err)
	}
	return &gateway.Shown{Blocks: s.Blocks(), Message: msg, By: by}
}

func draw(t *testing.T, sh *gateway.Shown) (gateway.OutboundRequest, drawn) {
	t.Helper()
	reqs, err := replier(t).Reply(gateway.Channel{}, gateway.Outbound{
		ID: surfaceRef, Session: gateway.Session{Ref: thread}, Kind: "event", Text: "the surface as text", Surface: sh,
	}, creds(), receivedAt)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("Reply: %d requests, %v; want one", len(reqs), err)
	}
	var d drawn
	if err := json.Unmarshal(reqs[0].Body, &d); err != nil {
		t.Fatalf("body %s: %v", reqs[0].Body, err)
	}
	return reqs[0], d
}

func options(n int, variant string) string {
	var o []string
	for i := range n {
		o = append(o, fmt.Sprintf(`{"label":"Option %d","value":"v%d"}`, i, i))
	}
	return `{"components":[{"id":"root","component":"ChoicePicker","label":"Pick","variant":"` + variant +
		`","options":[` + strings.Join(o, ",") + `]}]}`
}

// A surface is drawn in one message, in order: who showed it, words as
// markdown, a table lined up in a code block, a divider, and a choice of up
// to five as a button each, naming the surface and its option's position.
func TestASurfaceIsDrawnInOrder(t *testing.T) {
	req, d := draw(t, shown(t, `{"components":[
	  {"id":"root","component":"Column","children":["h","t","d","pick"]},
	  {"id":"h","component":"Text","text":"Spend @here this week"},
	  {"id":"t","component":"Table","columns":["Agent","Spent"],"rows":[["Triage","12"],["Dig`+"`"+`est","41k"]]},
	  {"id":"d","component":"Divider"},
	  {"id":"pick","component":"ChoicePicker","label":"Pause Digest?","options":[{"label":"Yes","value":"y"},{"label":"No","value":"n"}]}
	]}`, "researcher"))
	if req.URL != "https://slack.com/api/chat.postMessage" || d.Channel != "C2147483705" || d.ThreadTS != "1763544601.000300" {
		t.Errorf("posted to %s %+v", req.URL, d)
	}
	if d.Text != "the surface as text" {
		t.Errorf("notification text %q", d.Text)
	}
	var kinds []string
	for _, b := range d.Blocks {
		kinds = append(kinds, b.Type)
	}
	if got := strings.Join(kinds, ","); got != "context,markdown,markdown,divider,markdown,actions" {
		t.Fatalf("blocks %s", got)
	}
	if got := fmt.Sprint(d.Blocks[0].Elements[0].Text); got != "researcher" {
		t.Errorf("context %q, want the delegate's name", got)
	}
	if strings.Contains(d.Blocks[1].Text, "@here") {
		t.Errorf("a broadcast was left whole: %q", d.Blocks[1].Text)
	}
	wantTable := "```\nAgent    Spent\n-------  -----\nTriage   12\nDigʼest  41k\n```"
	if d.Blocks[2].Text != wantTable {
		t.Errorf("table\n%s\nwant\n%s", d.Blocks[2].Text, wantTable)
	}
	if d.Blocks[4].Text != "Pause Digest?" {
		t.Errorf("question %q", d.Blocks[4].Text)
	}
	act := d.Blocks[5]
	if act.BlockID != "choice:"+surfaceRef || len(act.Elements) != 2 {
		t.Fatalf("actions %+v", act)
	}
	for i, e := range act.Elements {
		if e.Type != "button" || e.ActionID != fmt.Sprintf("openarity_pick:%d", i) || e.Value != fmt.Sprint(i) {
			t.Errorf("button %d = %+v", i, e)
		}
	}
}

// Past five, one option is a menu; several are checkboxes, or a menu past
// ten, each with a Send button. Every option is named by its position.
func TestAChoiceIsDrawnAsItsSizeAllows(t *testing.T) {
	cases := []struct {
		n       int
		variant string
		kinds   string
	}{
		{5, "mutuallyExclusive", "button,button,button,button,button"},
		{6, "mutuallyExclusive", "static_select"},
		{10, "multipleSelection", "checkboxes,button"},
		{11, "multipleSelection", "multi_static_select,button"},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%d %s", c.n, c.variant), func(t *testing.T) {
			_, d := draw(t, shown(t, options(c.n, c.variant), ""))
			act := d.Blocks[len(d.Blocks)-1]
			var kinds []string
			for _, e := range act.Elements {
				kinds = append(kinds, e.Type)
			}
			if got := strings.Join(kinds, ","); got != c.kinds {
				t.Fatalf("elements %s, want %s", got, c.kinds)
			}
			if menu := act.Elements[0]; menu.Type != "button" {
				if len(menu.Options) != c.n || menu.Options[c.n-1].Value != fmt.Sprint(c.n-1) || menu.Options[0].Text.Text != "Option 0" {
					t.Errorf("options %+v", menu.Options)
				}
			}
		})
	}
}

// A surface past what one message holds is sent as its text, as any channel
// that draws nothing sends it.
func TestASurfaceTooBigToDrawIsSentAsText(t *testing.T) {
	// 26 texts and 26 dividers, in two columns: 52 blocks, past 50.
	var comps []string
	column := func(id string, from int) string {
		var kids []string
		for i := from; i < from+13; i++ {
			kids = append(kids, fmt.Sprintf(`"t%d","d%d"`, i, i))
			comps = append(comps, fmt.Sprintf(`{"id":"t%d","component":"Text","text":"x"},{"id":"d%d","component":"Divider"}`, i, i))
		}
		return `{"id":"` + id + `","component":"Column","children":[` + strings.Join(kids, ",") + `]}`
	}
	a, b := column("a", 0), column("b", 13)
	in := `{"components":[{"id":"root","component":"Column","children":["a","b"]},` + a + "," + b + "," + strings.Join(comps, ",") + `]}`
	reqs, err := replier(t).Reply(gateway.Channel{}, gateway.Outbound{
		ID: surfaceRef, Session: gateway.Session{Ref: thread}, Kind: "event", Text: "the surface as text", Surface: shown(t, in, ""),
	}, creds(), receivedAt)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("Reply: %v", err)
	}
	if s := body(t, reqs[0]); s.Markdown != "the surface as text" {
		t.Errorf("sent %+v, want the text", s)
	}
}

func choicePayload(actions, state string) string {
	return `{"type":"block_actions","user":{"id":"U2147483697","username":"asha","name":"asha"},` +
		`"trigger_id":"13345224609.738474920.8088930838d88f008e0",` +
		`"container":{"type":"message","channel_id":"C2147483705","is_ephemeral":false,"thread_ts":"1763544601.000300"},` +
		`"channel":{"id":"C2147483705"},` +
		`"message":{"type":"message","ts":"1763544800.000700","thread_ts":"1763544601.000300",` +
		`"blocks":[{"type":"markdown","text":"Spend"},{"type":"markdown","text":"Pause Digest?"},{"type":"actions"}]},` +
		`"response_url":"` + hookURL + `","actions":[` + actions + `]` + state + `}`
}

// A tap on a surface's choice is a Choice naming the surface and the
// positions chosen, with the handle to settle it where it was made and the
// message's words to settle it under.
func TestATapOnAChoiceNamesTheSurfaceAndThePositions(t *testing.T) {
	block := `"block_id":"choice:` + surfaceRef + `"`
	cases := map[string]struct {
		payload string
		want    []int
	}{
		"a button": {choicePayload(`{"action_id":"openarity_pick:1",`+block+`,"value":"1","type":"button"}`, ""), []int{1}},
		"a menu":   {choicePayload(`{"action_id":"openarity_pick",`+block+`,"type":"static_select","selected_option":{"value":"7"}}`, ""), []int{7}},
		"send": {choicePayload(`{"action_id":"openarity_send",`+block+`,"value":"send","type":"button"}`,
			`,"state":{"values":{"choice:`+surfaceRef+`":{"openarity_tick":{"type":"checkboxes","selected_options":[{"value":"0"},{"value":"2"}]}}}}`), []int{0, 2}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			in := tap(t, c.payload)
			if in.Answer != nil || in.Choice == nil || in.Choice.Surface != surfaceRef || fmt.Sprint(in.Choice.Options) != fmt.Sprint(c.want) {
				t.Fatalf("tap = %+v %+v", in.Answer, in.Choice)
			}
			var h struct {
				ResponseURL string `json:"response_url"`
				Ref         string `json:"ref"`
				Original    string `json:"original"`
			}
			if err := json.Unmarshal(in.Choice.Handle, &h); err != nil {
				t.Fatal(err)
			}
			if h.ResponseURL != hookURL || h.Ref != thread || h.Original != "Spend\n\nPause Digest?" {
				t.Errorf("handle %+v", h)
			}
		})
	}
}

// A tick before Send, an empty Send, or a position that is not one as we
// wrote it, is no message.
func TestATapOnAChoiceThatChoosesNothingIsNothing(t *testing.T) {
	block := `"block_id":"choice:` + surfaceRef + `"`
	for name, payload := range map[string]string{
		"a tick":            choicePayload(`{"action_id":"openarity_tick",`+block+`,"type":"checkboxes"}`, ""),
		"send, none ticked": choicePayload(`{"action_id":"openarity_send",`+block+`,"value":"send","type":"button"}`, ""),
		"a padded position": choicePayload(`{"action_id":"openarity_pick:1",`+block+`,"value":"01","type":"button"}`, ""),
		"a signed position": choicePayload(`{"action_id":"openarity_pick:1",`+block+`,"value":"+1","type":"button"}`, ""),
		"no position":       choicePayload(`{"action_id":"openarity_pick",`+block+`,"type":"static_select"}`, ""),
		"not our block":     choicePayload(`{"action_id":"openarity_pick:1","block_id":"other","value":"1","type":"button"}`, ""),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseTap(t, payload)
			if err != nil || len(got.Messages) != 0 {
				t.Errorf("Parse = %+v, %v; want nothing", got, err)
			}
		})
	}
}

// tapOriginal is the words a tap on a message of these markdown blocks keeps
// to settle it under.
func tapOriginal(t *testing.T, action string, blocks ...string) string {
	t.Helper()
	var bs []string
	for _, b := range blocks {
		raw, _ := json.Marshal(b)
		bs = append(bs, `{"type":"markdown","text":`+string(raw)+`}`)
	}
	payload := `{"type":"block_actions","user":{"id":"U2147483697","username":"asha"},` +
		`"trigger_id":"13345224609.738474920.8088930838d88f008e0",` +
		`"container":{"type":"message","channel_id":"C2147483705","thread_ts":"1763544601.000300"},` +
		`"channel":{"id":"C2147483705"},` +
		`"message":{"type":"message","thread_ts":"1763544601.000300","blocks":[` + strings.Join(bs, ",") + `,{"type":"actions"}]},` +
		`"response_url":"` + hookURL + `","actions":[` + action + `]}`
	in := tap(t, payload)
	var raw json.RawMessage
	switch {
	case in.Choice != nil:
		raw = in.Choice.Handle
	case in.Answer != nil:
		raw = in.Answer.Handle
	}
	var h struct {
		Original string `json:"original"`
	}
	if err := json.Unmarshal(raw, &h); err != nil {
		t.Fatal(err)
	}
	return h.Original
}

// The words a settled message keeps are whole blocks, as many as fit, so a
// table's code block is never cut open; a first block too long alone is cut
// and its code block closed. An approval's one block is kept as it was.
func TestASettledMessageKeepsWholeBlocks(t *testing.T) {
	pick := `{"action_id":"openarity_pick:0","block_id":"choice:` + surfaceRef + `","value":"0","type":"button"}`
	table := "```\n" + strings.Repeat("Triage  12\n", 300) + "```" // 3,307 characters
	if got := tapOriginal(t, pick, "Spend this week", table, "Pause Digest?"); got != "Spend this week\n\n…" {
		t.Errorf("kept %q, want the blocks that fit, then an ellipsis", got)
	}
	got := tapOriginal(t, pick, table)
	if n := len([]rune(got)); n > 3000 || !strings.HasSuffix(got, "\n```") || strings.Count(got, "```") != 2 {
		t.Errorf("a table too long alone kept %d characters, ending %q", n, got[len(got)-10:])
	}
	approve := `{"action_id":"openarity_approve","block_id":"approval:ap-1","value":"ap-1","type":"button"}`
	if got := tapOriginal(t, approve, "I'd like to open an issue."); got != "I'd like to open an issue." {
		t.Errorf("an approval kept %q", got)
	}
}

// At the boundary: the last block may fill the budget exactly, an ellipsis
// always fits inside it, a character is a rune not a byte, and a first block
// too long alone is cut to the budget, ending in an ellipsis, its code block
// closed.
func TestASettledMessageStaysWithinItsBudget(t *testing.T) {
	pick := `{"action_id":"openarity_pick:0","block_id":"choice:` + surfaceRef + `","value":"0","type":"button"}`
	approve := `{"action_id":"openarity_approve","block_id":"approval:ap-1","value":"ap-1","type":"button"}`
	runes := func(s string) int { return len([]rune(s)) }
	thousand, filling := strings.Repeat("é", 1000), strings.Repeat("é", 1998)
	for name, tc := range map[string]struct {
		action string
		blocks []string
		check  func(got string) bool
	}{
		"two blocks filling it exactly": {
			pick,
			[]string{thousand, filling},
			func(got string) bool { return got == thousand+"\n\n"+filling },
		},
		"one more character": {
			pick,
			[]string{thousand, filling + "é"},
			func(got string) bool { return got == thousand+"\n\n…" },
		},
		"an ellipsis at the edge": {
			pick,
			[]string{strings.Repeat("é", 2996), "x", "y"},
			func(got string) bool { return got == strings.Repeat("é", 2996)+"\n\n…" },
		},
		"an approval too long alone": {
			approve,
			[]string{strings.Repeat("é", 3500)},
			func(got string) bool { return runes(got) > 2900 && strings.HasSuffix(got, "…") },
		},
		"a code block too long alone": {
			pick,
			[]string{"```\n" + strings.Repeat("Triage  12\n", 400) + "```"},
			func(got string) bool {
				return strings.HasPrefix(got, "```\n") && strings.HasSuffix(got, "\n```") && strings.Count(got, "```") == 2
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := tapOriginal(t, tc.action, tc.blocks...)
			if n := runes(got); n > 3000 || !tc.check(got) {
				tail := []rune(got)
				tail = tail[max(0, len(tail)-12):]
				t.Errorf("kept %d characters, ending %q", n, string(tail))
			}
		})
	}
}
