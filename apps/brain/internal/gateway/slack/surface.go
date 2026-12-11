package slack

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/markdown"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

const (
	// choicePrefix starts the block id of a surface's choice: what follows
	// is the surface's name, its reply's id.
	choicePrefix = "choice:"
	// actionPick is a button for one option, "openarity_pick:<n>", or the
	// menu of them, which says which in its selected option's value.
	actionPick = "openarity_pick"
	// actionTick is the checkboxes or menu of a choice of several, which
	// changes nothing until actionSend, the button under it, sends what is
	// ticked.
	actionTick = "openarity_tick"
	actionSend = "openarity_send"

	// maxButtons is how many options draw as buttons; more are a menu.
	maxButtons = 5
	// maxCheckboxes is the most a checkboxes element takes; more are a menu.
	maxCheckboxes = 10
	// maxBlocks is the most a message holds.
	maxBlocks = 50
	// maxOptionText bounds a button's or an option's text, as Slack does.
	maxOptionText = 75
	// maxHeader is the most a header block's text holds.
	maxHeader = 150
	// maxFields is the most fields a section holds; maxField, one's text.
	maxFields = 10
	maxField  = 2000
)

type choiceOption struct {
	Text  plain  `json:"text"`
	Value string `json:"value"`
}

// surfaceBlocks draws what a run showed, under the name of the delegate
// whose it is. ok is false for a surface past what a message holds, which
// is then sent as its text.
func surfaceBlocks(sh *gateway.Shown, ref string) ([]block, bool) {
	var by []surface.Block
	if sh.By != "" {
		by = []surface.Block{{Kind: surface.BlockContext, Text: sh.By}}
	}
	return drawBlocks(append(by, sh.Blocks...), ref, false)
}

// drawBlocks draws blocks as Slack's: words as markdown, a table set in a
// code block so its columns line up, a divider, a header, a context line,
// fields two to a row, and a choice as buttons, a menu, or checkboxes with a
// Send button, its controls named by ref. settled draws a choice's question
// alone, for a message whose choice is answered. Every line but markdown is
// plain text, so nothing in it is read as a mention or a link. ok is false
// for blocks past what a message holds, which are then sent as their text.
func drawBlocks(bs []surface.Block, ref string, settled bool) ([]block, bool) {
	var out []block
	words := 0
	md := func(text string) {
		text = Sanitize(text)
		words += utf8.RuneCountInString(text)
		out = append(out, block{Type: "markdown", Text: text})
	}
	for _, b := range bs {
		switch b.Kind {
		case surface.BlockDivider:
			out = append(out, block{Type: "divider"})
		case surface.BlockTable:
			md(markdown.Table(b.Columns, b.Rows))
		case surface.BlockChoice:
			if b.Choice.Label != "" {
				md(b.Choice.Label)
			}
			if !settled {
				out = append(out, choiceBlock(b.Choice, ref))
			}
		case surface.BlockHeader:
			out = append(out, block{Type: "header", Text: plainText(clipRunes(b.Text, maxHeader))})
		case surface.BlockContext:
			out = append(out, block{Type: "context", Elements: []element{{Type: "plain_text", Text: clipRunes(b.Text, maxLabel)}}})
		case surface.BlockFields:
			for rest := b.Fields; len(rest) > 0; {
				n := min(len(rest), maxFields)
				s := block{Type: "section"}
				for _, f := range rest[:n] {
					text := f.Value
					if f.Label != "" {
						text = f.Label + ": " + f.Value
					}
					s.Fields = append(s.Fields, plainText(clipRunes(text, maxField)))
				}
				out = append(out, s)
				rest = rest[n:]
			}
		case surface.BlockText, surface.BlockList:
			// A list's words are already its markdown.
			md(b.Text)
		}
	}
	if len(out) > maxBlocks || words > messageLimits.Runes {
		return nil, false
	}
	return out, true
}

// choiceBlock is a choice's controls: one option is a button press or a menu
// pick; several are ticked, then sent. Each names its option by position.
func choiceBlock(c *surface.Choice, ref string) block {
	options := make([]choiceOption, len(c.Options))
	for i, o := range c.Options {
		options[i] = choiceOption{Text: plainText(clipRunes(o.Label, maxOptionText)), Value: strconv.Itoa(i)}
	}
	b := block{Type: "actions", BlockID: choicePrefix + ref}
	switch {
	case !c.Multi && len(options) <= maxButtons:
		for i, o := range options {
			b.Elements = append(b.Elements, element{Type: "button", Text: o.Text, ActionID: actionPick + ":" + strconv.Itoa(i), Value: o.Value})
		}
	case !c.Multi:
		b.Elements = []element{{Type: "static_select", ActionID: actionPick, Placeholder: ptr(plainText("Choose")), Options: options}}
	default:
		kind := "checkboxes"
		var placeholder *plain
		if len(options) > maxCheckboxes {
			kind, placeholder = "multi_static_select", ptr(plainText("Choose"))
		}
		b.Elements = []element{
			{Type: kind, ActionID: actionTick, Placeholder: placeholder, Options: options},
			{Type: "button", Text: plainText("Send"), ActionID: actionSend, Value: "send", Style: "primary"},
		}
	}
	return b
}

func ptr[T any](v T) *T { return &v }

// choiceOf reads a tap on a surface's choice: a button names its option, a
// menu its selected one, and Send what the checkboxes or menu above it hold.
// A tick before Send is nothing yet. ok is false for a tap on none of ours.
func (p *interaction) choiceOf() (string, []int, bool) {
	for _, a := range p.Actions {
		r, isChoice := strings.CutPrefix(a.BlockID, choicePrefix)
		if !isChoice {
			continue
		}
		var at []int
		switch {
		case strings.HasPrefix(a.ActionID, actionPick+":"):
			at = positions(a.Value)
		case a.ActionID == actionPick && a.SelectedOption != nil:
			at = positions(a.SelectedOption.Value)
		case a.ActionID == actionSend:
			var picked []string
			for _, o := range p.State.Values[a.BlockID][actionTick].SelectedOptions {
				picked = append(picked, o.Value)
			}
			at = positions(picked...)
		default:
			return "", nil, false
		}
		return r, at, at != nil
	}
	return "", nil, false
}

// positions reads option positions, or nil if any is not one: a number with
// no sign or padding, as choiceBlock wrote it.
func positions(values ...string) []int {
	if len(values) == 0 {
		return nil
	}
	out := make([]int, 0, len(values))
	for _, v := range values {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || strconv.Itoa(n) != v {
			return nil
		}
		out = append(out, n)
	}
	return out
}
