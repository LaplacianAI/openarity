package telegram

import (
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/markdown"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// choicePrefix starts the callback_data of an option's button: "c:", the
// surface's name (its reply's id, "<run id>:<seq>") and the option's
// position, at most 2+36+1+10+1+2 = 52 of the 64 bytes Telegram allows.
const choicePrefix = "c:"

// maxButtonText bounds an option's button, which Telegram draws on one line.
const maxButtonText = 64

// surfaceText is what a run showed as rich Markdown, and the keyboard its
// choice is tapped on: words as they are, a table in a code block so its
// columns line up, and a choice of one as a row per option. A choice of
// several is its numbered text, answered by typing (design question 2):
// Telegram has no checkboxes. Nil keyboard where nothing is tapped.
func surfaceText(sh *gateway.Shown, ref string) (string, *inlineKeyboard) {
	var parts []string
	if sh.By != "" {
		parts = append(parts, sh.By+":")
	}
	var keys *inlineKeyboard
	for _, b := range sh.Blocks {
		switch b.Kind {
		case surface.BlockTable:
			parts = append(parts, markdown.Table(b.Columns, b.Rows))
		case surface.BlockChoice:
			if b.Choice.Multi {
				parts = append(parts, b.Text)
				continue
			}
			label := b.Choice.Label
			if label == "" {
				label = "Choose one:"
			}
			parts = append(parts, label)
			keys = choiceKeyboard(b.Choice, ref)
		case surface.BlockText, surface.BlockList, surface.BlockDivider:
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n\n"), keys
}

// choiceKeyboard is a row for each option, its button naming the surface and
// the option's position.
func choiceKeyboard(c *surface.Choice, ref string) *inlineKeyboard {
	kb := &inlineKeyboard{}
	for i, o := range c.Options {
		kb.InlineKeyboard = append(kb.InlineKeyboard, []inlineButton{{
			Text: clip(o.Label, maxButtonText), CallbackData: choicePrefix + ref + ":" + strconv.Itoa(i),
		}})
	}
	return kb
}

// choiceData reads an option's button: exactly what choiceKeyboard writes,
// the surface's name and a position, and nothing else.
func choiceData(data string) (ref string, at int, ok bool) {
	rest, isChoice := strings.CutPrefix(data, choicePrefix)
	if !isChoice {
		return "", 0, false
	}
	parts := strings.Split(rest, ":")
	if len(parts) != 3 {
		return "", 0, false
	}
	run, err := uuid.Parse(parts[0])
	if err != nil || run.String() != parts[0] {
		return "", 0, false
	}
	for _, p := range parts[1:] {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || strconv.Itoa(n) != p {
			return "", 0, false
		}
	}
	at, _ = strconv.Atoi(parts[2])
	return parts[0] + ":" + parts[1], at, true
}
