package runtime

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

const showTable = `{"components":[` +
	`{"id":"root","component":"Column","children":["t","pick"]},` +
	`{"id":"t","component":"Table","columns":["Agent","Spent"],"rows":[["Triage",12],["Digest","41k"]]},` +
	`{"id":"pick","component":"ChoicePicker","label":"Pause Digest?","options":[{"label":"Yes","value":"y"},{"label":"No","value":"n"}]}]}`

const showText = `{"components":[{"id":"root","component":"Text","text":"All three are done."}]}`

func (f *replyFixture) show(t *testing.T, args string) (string, error) {
	t.Helper()
	ctx := agent.WithToolCallID(t.Context(), "c1")
	return tool(t, f.build(t), ShowToolName).Invoke(ctx, json.RawMessage(args))
}

// A run is given show where it tells its person things: on a channel, and on
// the dashboard, which draws the surface from its event. A schedule's or a
// watcher's run has nobody to tell.
func TestShowIsGivenWhereReplyReachesAPerson(t *testing.T) {
	for name, tc := range map[string]struct {
		reach  db.GetReplyReachRow
		mutate func(*replyFixture)
		want   bool
	}{
		"the dashboard":               {toDashboard, nil, true},
		"a channel":                   {toChannel, nil, true},
		"a delegate of a channel run": {toChannel, func(f *replyFixture) { f.run.ParentRunID = new(uuid.New()) }, true},
		"a schedule's or a watcher's": {db.GetReplyReachRow{}, nil, false},
		"no replies":                  {toChannel, func(f *replyFixture) { f.builder.replies = nil }, false},
		"no recorder":                 {toChannel, func(f *replyFixture) { f.builder.noteSeq = nil }, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReplyFixture(tc.reach)
			if tc.mutate != nil {
				tc.mutate(f)
			}
			if got := held(f.build(t), ShowToolName); got != tc.want {
				t.Errorf("show given = %v, want %v", got, tc.want)
			}
		})
	}
}

// The builder's page reads a run's answer, not the stream: it shows nothing.
func TestTheBuilderIsNotGivenShow(t *testing.T) {
	b := &Builder{}
	if _, ok := b.showFor(t.Context(), db.Run{Builder: true}, &replying{}, nil); ok {
		t.Error("the builder was given show")
	}
	if _, ok := b.showFor(t.Context(), db.Run{}, &replying{}, nil); !ok {
		t.Error("a run that tells its person things was not given show")
	}
}

// On the dashboard what was shown is its ui event alone: the stream draws it,
// and nothing is posted as a reply.
func TestOnTheDashboardWhatWasShownIsItsEventAlone(t *testing.T) {
	f := newReplyFixture(toDashboard)
	got, err := f.show(t, showTable)
	if err != nil || got != shownAsks {
		t.Fatalf("show = %q, %v; a surface with a choice ends the turn", got, err)
	}
	if len(f.notes) != 1 || f.notes[0].kind != "ui" {
		t.Errorf("notes = %+v, want the ui event", f.notes)
	}
	if len(f.store.replies) != 0 || len(f.kicked) != 0 {
		t.Errorf("replies %+v, kicks %v; want nothing posted on the dashboard", f.store.replies, f.kicked)
	}
}

func TestAReplayHoldsShowAsAStandIn(t *testing.T) {
	f := newReplyFixture(db.GetReplyReachRow{})
	f.builder.replay = true
	built := f.build(t)
	if !held(built, ShowToolName) {
		t.Fatal("a replay has no show")
	}
	ctx := agent.WithToolCallID(t.Context(), "c1")
	if _, err := tool(t, built, ShowToolName).Invoke(ctx, json.RawMessage(showText)); err == nil ||
		!strings.Contains(err.Error(), "nothing was shown") {
		t.Errorf("the stand-in called = %v, want it to refuse", err)
	}
}

// On a channel the surface is also a reply of plain text, named by its
// event and kicked now: the base every channel can send. A delegate's carries
// its agent's name.
func TestOnAChannelWhatWasShownIsSaidAsText(t *testing.T) {
	for name, tc := range map[string]struct {
		delegate bool
		prefix   string
	}{
		"the run answering": {false, ""},
		"a delegate":        {true, "researcher: "},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReplyFixture(toChannel)
			if tc.delegate {
				f.run.ParentRunID = new(uuid.New())
			}
			got, err := f.show(t, showTable)
			if err != nil || got != shownAsks {
				t.Fatalf("show = %q, %v; a surface with a choice ends the turn", got, err)
			}
			want := tc.prefix + "Agent | Spent\nTriage | 12\nDigest | 41k\nPause Digest?\n1. Yes\n2. No\nReply with a number."
			if len(f.store.replies) != 1 {
				t.Fatalf("replies = %+v, want one", f.store.replies)
			}
			r := f.store.replies[0]
			if r.RunID != f.run.ID || r.EventSeq != 7 || r.Text != want {
				t.Errorf("reply = %+v, want %q at seq 7", r, want)
			}
			// The reply carries what was shown, for a channel that draws it,
			// and whose it is: the same message the ui event holds.
			var detail struct {
				Surface json.RawMessage `json:"surface"`
				By      string          `json:"by"`
			}
			if err := json.Unmarshal(r.Detail, &detail); err != nil {
				t.Fatalf("detail %s: %v", r.Detail, err)
			}
			if ev, ok := f.notes[0].payload.(stream.UI); !ok || string(detail.Surface) != string(ev.Spec) {
				t.Errorf("the reply's surface is not the event's: %s", detail.Surface)
			}
			if wantBy := strings.TrimSuffix(tc.prefix, ": "); detail.By != wantBy {
				t.Errorf("by = %q, want %q", detail.By, wantBy)
			}
			if len(f.kicked) != 1 || f.kicked[0] != 7 {
				t.Errorf("kicked %v, want the reply's seq", f.kicked)
			}
			if len(f.notes) != 1 || f.notes[0].kind != "ui" {
				t.Fatalf("notes = %+v, want one ui event", f.notes)
			}
			ev, ok := f.notes[0].payload.(stream.UI)
			if !ok || ev.ToolCallID != "c1" || ev.Agent != "researcher" {
				t.Fatalf("the event is %+v", f.notes[0].payload)
			}
			var msg struct {
				Version       string `json:"version"`
				CreateSurface struct {
					SurfaceID string `json:"surfaceId"`
				} `json:"createSurface"`
			}
			if err := json.Unmarshal(ev.Spec, &msg); err != nil || msg.Version != "1.0" || msg.CreateSurface.SurfaceID != "c1" {
				t.Errorf("the spec is %s (%v), want A2UI 1.0 named by the call", ev.Spec, err)
			}
		})
	}
}

// longSurface is three texts of 1900 characters: more than one message on
// a channel holds, and within what a surface may be.
var longSurface = func() string {
	long := strings.Repeat("x", 1900)
	return `{"components":[{"id":"root","component":"Column","children":["a","b","c"]},` +
		`{"id":"a","component":"Text","text":"` + long + `"},{"id":"b","component":"Text","text":"` + long + `"},` +
		`{"id":"c","component":"Text","text":"` + long + `"}]}`
}()

// The dashboard draws the event whole, so the message limit a channel has
// does not hold there.
func TestOnTheDashboardASurfaceLongerThanAMessageIsShown(t *testing.T) {
	f := newReplyFixture(toDashboard)
	if _, err := f.show(t, longSurface); err != nil {
		t.Fatalf("show = %v", err)
	}
	if len(f.notes) != 1 || f.notes[0].kind != "ui" {
		t.Errorf("notes = %+v, want the ui event", f.notes)
	}
}

// With no chat to answer in, the model is told so before it shows anything,
// rather than learning it from a refusal; elsewhere it is told how a choice
// is answered.
func TestShowSaysWhetherAChoiceCanBeAnswered(t *testing.T) {
	noChannel := tool(t, newReplyFixture(db.GetReplyReachRow{Answers: true, Streamed: true, NoChannel: true}).build(t), ShowToolName)
	if !strings.Contains(noChannel.Description, showNoAsks) || strings.Contains(noChannel.Description, "end your turn") {
		t.Errorf("with no channel, description =\n%s", noChannel.Description)
	}
	dashboard := tool(t, newReplyFixture(toDashboard).build(t), ShowToolName)
	if !strings.Contains(dashboard.Description, showAsks) || strings.Contains(dashboard.Description, showNoAsks) {
		t.Errorf("on the dashboard, description =\n%s", dashboard.Description)
	}
}

// A conversation the API or the CLI began has no chat to tap a choice in: a
// surface that asks is refused, and one that only shows is shown.
func TestWithNoChannelASurfaceThatAsksIsRefused(t *testing.T) {
	f := newReplyFixture(db.GetReplyReachRow{Answers: true, Streamed: true, NoChannel: true})
	if _, err := f.show(t, showTable); err == nil || !strings.Contains(err.Error(), "ask in words") {
		t.Errorf("show with a choice = %v, want it refused", err)
	}
	if len(f.notes) != 0 {
		t.Errorf("notes = %+v, want nothing written", f.notes)
	}
	if _, err := f.show(t, showText); err != nil || len(f.notes) != 1 {
		t.Errorf("show of words = %v, notes %+v; want it shown", err, f.notes)
	}
}

// A surface whose text is longer than one message is refused as too long,
// not as empty, and nothing is stored.
func TestASurfaceLongerThanAMessageIsRefusedAsTooLong(t *testing.T) {
	f := newReplyFixture(toChannel)
	_, err := f.show(t, longSurface)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("one message holds %d", maxReply)) || strings.Contains(err.Error(), "no words") {
		t.Errorf("show = %v", err)
	}
	if len(f.notes) != 0 || len(f.store.replies) != 0 {
		t.Errorf("notes %v, replies %v; a refused surface leaves nothing", f.notes, f.store.replies)
	}
}

// A surface whose post fails is said not to have reached the person; its
// event stays, counted, as reply's does.
func TestAShownSurfaceNotPostedIsSaidNotToHaveReachedThem(t *testing.T) {
	f := newReplyFixture(toChannel)
	f.store.inserted = 0
	if _, err := f.show(t, showText); err == nil || !strings.Contains(err.Error(), "did not reach the person") {
		t.Errorf("show = %v", err)
	}
	if len(f.notes) != 1 || len(f.kicked) != 0 {
		t.Errorf("notes %v, kicks %v; the event stays and nothing is kicked", f.notes, f.kicked)
	}
}

// What the model sends is checked before anything is written: no event the
// dashboard would draw, no words a channel would send.
func TestASurfaceThatIsNotValidIsNeitherStoredNorSent(t *testing.T) {
	f := newReplyFixture(toChannel)
	_, err := f.show(t, `{"components":[{"id":"root","component":"Image","text":"x"}]}`)
	if err == nil || !strings.Contains(err.Error(), "nothing was shown") || !strings.Contains(err.Error(), "not a component here") {
		t.Errorf("show = %v", err)
	}
	if len(f.notes) != 0 || len(f.store.replies) != 0 {
		t.Errorf("notes %v, replies %v; a refused surface leaves nothing", f.notes, f.store.replies)
	}
}

// A surface counts with reply toward what a tree tells its person, so a
// run cannot narrate in surfaces what it may not in words.
func TestShowSpendsTheLimitReplySpends(t *testing.T) {
	f := newReplyFixture(toChannel)
	f.store.said = repliesPerTree
	_, err := f.show(t, showText)
	if err == nil || !strings.Contains(err.Error(), "the most it tells them") {
		t.Errorf("show = %v", err)
	}
	if len(f.notes) != 0 || len(f.store.replies) != 0 {
		t.Errorf("notes %v, replies %v; past the limit nothing is sent", f.notes, f.store.replies)
	}
}

// Text a person cannot see is no words: a surface of nothing else is refused
// before it is stored.
func TestASurfaceOfNothingTheyCanSeeIsNotShown(t *testing.T) {
	f := newReplyFixture(toChannel)
	_, err := f.show(t, `{"components":[{"id":"root","component":"Text","text":"\u200b\u200b"}]}`)
	if err == nil || !strings.Contains(err.Error(), "no words they can read") {
		t.Errorf("show = %v", err)
	}
	if len(f.notes) != 0 {
		t.Errorf("notes = %v, want none", f.notes)
	}
}

// An MCP server's tool may not take show's name where the run holds it.
func TestAServersToolMayNotTakeShowsName(t *testing.T) {
	if !reserved(ShowToolName, reservedFor{show: true}) {
		t.Error("show is the run's own where it holds it")
	}
	if reserved(ShowToolName, reservedFor{}) {
		t.Error("where the run has no show, a server's is its own")
	}
}

func TestShowIsGivenBesideRunCodeNotInsideAScript(t *testing.T) {
	var found bool
	for _, n := range codeDirect {
		found = found || n == ShowToolName
	}
	if !found {
		t.Error("show talks to the person, so it is given beside run_code, not inside a script")
	}
}

// A side answer reads that a surface was shown, never what it held.
func TestASideAnswerReadsThatASurfaceWasShown(t *testing.T) {
	line, ok := workLine(db.ListTreeEventsTailRow{AgentName: "billing", Kind: "ui", Payload: []byte(`{"tool_call_id":"c1","agent":"billing"}`)})
	if !ok || line != "billing showed the person a table, list, choice or form" {
		t.Errorf("workLine = %q, %v", line, ok)
	}
}

// What show stores is what a person can see: hidden characters are gone from
// the event, not only from the text the channel is sent.
func TestShowStoresTheSurfaceCleaned(t *testing.T) {
	f := newReplyFixture(toChannel)
	if _, err := f.show(t, `{"components":[{"id":"root","component":"TextField","label":"Your name\u202e","value":"x\u202e"}]}`); err != nil {
		t.Fatal(err)
	}
	ev, ok := f.notes[0].payload.(stream.UI)
	if !ok {
		t.Fatalf("the event is %+v", f.notes[0].payload)
	}
	if strings.Contains(string(ev.Spec), "\u202e") || strings.Contains(string(ev.Spec), `\u202e`) {
		t.Errorf("the stored spec %s keeps a hidden character", ev.Spec)
	}
}

// A field whose label is only what a person cannot see asks nothing, so it
// is refused once that is taken out.
func TestAFieldWithAnInvisibleLabelIsRefused(t *testing.T) {
	f := newReplyFixture(toChannel)
	if _, err := f.show(t, `{"components":[{"id":"root","component":"TextField","label":"\u202e\u200b"}]}`); err == nil ||
		!strings.Contains(err.Error(), "label is empty") {
		t.Errorf("show = %v", err)
	}
}

// bigChart is a Chart at its caps, 50 long categories by four series: within
// what a surface may be, and more as words than one message holds.
var bigChart = func() string {
	cats := make([]string, 50)
	vals := make([]string, 50)
	for i := range cats {
		cats[i] = fmt.Sprintf(`"%s %02d"`, strings.Repeat("c", 60), i)
		vals[i] = "123456.78"
	}
	var series []string
	for i := range 4 {
		series = append(series, fmt.Sprintf(`{"name":"Series %d","values":[%s]}`, i+1, strings.Join(vals, ",")))
	}
	return `{"components":[{"id":"root","component":"Chart","kind":"line","categories":[` + strings.Join(cats, ",") +
		`],"series":[` + strings.Join(series, ",") + `]}]}`
}()

const smallChart = `{"components":[{"id":"root","component":"Chart","kind":"bar","title":"Spend","unit":"USD",` +
	`"categories":["Triage","Digest"],"series":[{"name":"Spend","values":[12,41.5]}]}]}`

// A chart reaches a channel as its numbers in words, a line a category, and
// the dashboard as the Chart itself; it asks nothing, so the turn goes on.
func TestOnAChannelAChartIsSaidAsItsNumbers(t *testing.T) {
	f := newReplyFixture(toChannel)
	got, err := f.show(t, smallChart)
	if err != nil || got != shownDone {
		t.Fatalf("show = %q, %v", got, err)
	}
	if len(f.store.replies) != 1 || f.store.replies[0].Text != "Spend (USD)\nTriage: 12\nDigest: 41.5" {
		t.Fatalf("replies = %+v", f.store.replies)
	}
	ev, ok := f.notes[0].payload.(stream.UI)
	if !ok || !strings.Contains(string(ev.Spec), `"component":"Chart","kind":"bar"`) {
		t.Errorf("the event is %+v", f.notes[0].payload)
	}
}

// A chart whose words are more than one message holds is refused on a
// channel, as too long, and drawn whole on the dashboard.
func TestAChartLongerThanAMessageIsRefusedOnAChannelAndShownOnTheDashboard(t *testing.T) {
	f := newReplyFixture(toChannel)
	if _, err := f.show(t, bigChart); err == nil || !strings.Contains(err.Error(), "as text it is") {
		t.Errorf("show on a channel = %v, want it refused as too long", err)
	}
	if len(f.notes) != 0 || len(f.store.replies) != 0 {
		t.Errorf("notes %v, replies %v; a refused chart leaves nothing", f.notes, f.store.replies)
	}
	d := newReplyFixture(toDashboard)
	if _, err := d.show(t, bigChart); err != nil || len(d.notes) != 1 {
		t.Errorf("show on the dashboard = %v, notes %+v; want it shown", err, d.notes)
	}
}

// The model is told a Chart's shape and its caps, as the catalogue checks them.
func TestShowDescribesAChart(t *testing.T) {
	d := tool(t, newReplyFixture(toDashboard).build(t), ShowToolName).Description
	for _, want := range []string{"Chart {kind: bar", "series: [{name, values:", "at most 4 series and 50 categories", "1e-9 to 1e15"} {
		if !strings.Contains(d, want) {
			t.Errorf("description lacks %q:\n%s", want, d)
		}
	}
}
