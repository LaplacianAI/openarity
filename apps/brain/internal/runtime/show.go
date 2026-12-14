package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// ShowToolName shows the person something that reads better as a layout than
// as prose: a table, a chart, a list, a choice, a field to fill in.
const ShowToolName = "show"

const (
	shownDone = "Shown. Carry on; your answer still comes at the end, without repeating this."
	// A choice or a field is answered by the person's next message, which
	// starts the next turn: nothing parks, so the run ends here.
	shownAsks = "Shown. Their answer is their next message: end your turn now, without saying it again."
)

// showing is the tool, told to the person as reply is: the same tree, the
// same limit, the same channel, with a ui event where reply writes a said one.
type showing struct {
	*replying
	// picture sends a chart's picture to a chat that takes one; nil where
	// none goes.
	picture *picturing
}

// Where a choice or a field can be answered, and where nobody could answer
// one: a conversation the API or the CLI began has no chat to tap or type in,
// and the model is told so up front rather than by a refusal.
const (
	showAsks   = "At most one ChoicePicker or TextField: their next message, typed or tapped, answers it, so after showing one, end your turn."
	showNoAsks = "This conversation has no chat to choose or fill in from: show no ChoicePicker or TextField, and ask in words."
)

func (s showing) tool() agent.Tool {
	asks := showAsks
	if s.noChannel {
		asks = showNoAsks
	}
	return agent.Tool{
		Name: ShowToolName,
		Description: fmt.Sprintf("Show the person a table, chart, list, choice or form where that reads better than prose; "+
			"say the rest in words. Send a flat list of components, each {id, component, ...}, hung from the one "+
			"with the id \"root\", e.g. [{\"id\":\"root\",\"component\":\"Table\",\"columns\":[\"Agent\",\"Spent\"],"+
			"\"rows\":[[\"Triage\",12]]}]. Text {text}. Column, Row, List {children: [ids]}. Card {child}. Divider. "+
			"Table {columns, rows}. Chart {kind: bar (across, for names) or line (over time), title, unit, categories: "+
			"[names], series: [{name, values: [a number per category]}]}, at most 4 series and 50 categories, each value 0 or 1e-9 to 1e15 either side of zero. ChoicePicker {label, options: [{label, value}], variant: mutuallyExclusive or "+
			"multipleSelection}. TextField {label}. A string may be {\"@path\": \"/key\"} into dataModel. Their chat "+
			"draws it where it can and sends it as text where it cannot, %d characters at most on a chat channel. %s "+
			"It counts with reply toward the most you tell them in a task.", maxReply, asks),
		Schema: json.RawMessage(`{"type":"object","properties":{` +
			`"components":{"type":"array","minItems":1,"items":{"type":"object",` +
			`"properties":{"id":{"type":"string"},"component":{"type":"string","enum":["` +
			strings.Join(surface.Components, `","`) + `"]}},"required":["id","component"]}},` +
			`"dataModel":{"type":"object"}},"required":["components"],"additionalProperties":false}`),
		Invoke: s.invoke,
	}
}

func (s showing) invoke(ctx context.Context, raw json.RawMessage) (string, error) {
	if s.store == nil {
		return "", errors.New("nothing was shown: this run has no conversation to show")
	}
	surf, err := surface.Parse(raw, visible)
	if err != nil {
		return "", fmt.Errorf("nothing was shown: %w", err)
	}
	if s.noChannel && surf.Asks() {
		return "", errors.New("nothing was shown: this conversation has no chat to choose or fill in from, " +
			"so show it without the ChoicePicker or TextField and ask in words")
	}
	plain := surf.Plain()
	text, err := replyText(plain, s.prefix())
	switch {
	case errors.Is(err, errNoWords):
		return "", fmt.Errorf("nothing was shown, as it comes to no words they can read: %w", err)
	case err != nil && s.toChannel:
		// A channel is sent the surface as text too, which one message must
		// hold; the dashboard draws the event whole, within Parse's limits.
		return "", fmt.Errorf("nothing was shown: as text it is %d characters, and one message holds %d; show less",
			utf8.RuneCountInString(plain), maxReply-utf8.RuneCountInString(s.prefix()))
	}
	call, err := callOf(ctx)
	if err != nil {
		return "", fmt.Errorf("nothing was shown: %w", err)
	}
	msg, err := surf.Message(call)
	if err != nil {
		return "", fmt.Errorf("nothing was shown: %w", err)
	}
	seq, err := s.record(ctx, string(stream.KindUI), stream.UI{ToolCallID: call, Agent: s.run.AgentName, Spec: msg})
	if err != nil {
		return "", err
	}
	detail, err := json.Marshal(surface.Detail{Surface: msg, By: s.delegate()})
	if err != nil {
		return "", fmt.Errorf("nothing was shown: %w", err)
	}
	// The picture first, so the chat shows the chart and then its words. A
	// words reply that then fails leaves the picture queued alone, and a
	// show tried again sends another: both only as the database fails.
	if s.picture != nil {
		s.picture.post(ctx, call, surf)
	}
	if err := s.told(ctx, seq, text, detail); err != nil {
		return "", err
	}
	if surf.Asks() {
		return shownAsks, nil
	}
	return shownDone, nil
}

// showFor is the tool for a run that tells its person things, which says
// holds: nil where it has nobody to tell (a schedule's or a watcher's run).
// On a channel the surface is also posted as a reply; a conversation read on
// its stream, the dashboard's, draws it from the ui event alone. The builder
// has none: its page reads a run's answer, not the stream, so a surface
// there would reach nobody. A replay holds a stand-in, as it does for reply:
// called, it says so and shows nothing.
func (b *Builder) showFor(ctx context.Context, run db.Run, says *replying, files fileReach) (agent.Tool, bool) {
	if b.replay {
		return showing{replying: &replying{run: run}}.tool(), true
	}
	if says == nil || run.Builder {
		return agent.Tool{}, false
	}
	return showing{replying: says, picture: b.pictureFor(ctx, run, says, files)}.tool(), true
}
