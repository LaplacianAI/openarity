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
// several is numbered text answered by typing, as Telegram has no checkboxes
// (DECISIONS.md, "A channel draws a surface"). A surface asks one thing at
// most, so there is one keyboard at most; nil where nothing is tapped. A long
// surface is several messages, the keyboard on the last.
func surfaceText(sh *gateway.Shown, ref string) (string, *inlineKeyboard) {
	var parts []string
	if sh.By != "" {
		parts = append(parts, contextLine(sh.By))
	}
	var keys *inlineKeyboard
	for _, b := range sh.Blocks {
		switch b.Kind {
		case surface.BlockHeader, surface.BlockContext, surface.BlockFields:
			parts = append(parts, ownLine(b))
		case surface.BlockTable:
			parts = append(parts, markdown.Table(b.Columns, b.Rows))
		case surface.BlockChoice:
			if b.Choice.Multi {
				parts = append(parts, numbered(b.Choice)...)
				continue
			}
			label := escapeWords(b.Choice.Label)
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

// blocksText is the brain's own message as rich Markdown: an approval's or
// a delegate's blocks, which hold no choice, so no keyboard.
func blocksText(bs []surface.Block) string {
	text, _ := surfaceText(&gateway.Shown{Blocks: bs}, "")
	return text
}

// ownLine is one of the brain's own blocks: a header bold, a context line
// in italics, fields each a bold label and its value. Every word is the
// agent's or a call's, so each is escaped to stay words.
func ownLine(b surface.Block) string {
	switch b.Kind {
	case surface.BlockHeader:
		return "**" + escapeWords(b.Text) + "**"
	case surface.BlockContext:
		return contextLine(b.Text)
	case surface.BlockFields:
		lines := make([]string, len(b.Fields))
		for i, f := range b.Fields {
			lines[i] = escapeWords(f.Value)
			if f.Label != "" {
				lines[i] = "**" + escapeWords(f.Label) + ":** " + lines[i]
			}
		}
		return strings.Join(lines, "\n")
	case surface.BlockText, surface.BlockList, surface.BlockTable, surface.BlockDivider, surface.BlockChoice:
	}
	return escapeWords(b.Text)
}

// contextLine is a small line beside the words, who speaks or how long is
// left: in italics.
func contextLine(s string) string { return "_" + escapeWords(s) + "_" }

// numbered is a choice of several as paragraphs: its question, its options
// as a list, and how to answer, apart from the list so Markdown does not read
// it as part of the last option.
func numbered(c *surface.Choice) []string {
	var parts []string
	if c.Label != "" {
		parts = append(parts, escapeWords(c.Label))
	}
	items := make([]string, len(c.Options))
	for i, o := range c.Options {
		items[i] = strconv.Itoa(i+1) + ". " + escapeWords(o.Label)
	}
	return append(parts, strings.Join(items, "\n"), "Reply with the numbers you want.")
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
func choiceData(data string) (ref string, pos int, ok bool) {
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
	if _, ok := canonicalInt(parts[1]); !ok {
		return "", 0, false
	}
	pos, ok = canonicalInt(parts[2])
	if !ok {
		return "", 0, false
	}
	return parts[0] + ":" + parts[1], pos, true
}

// canonicalInt reads a number written as strconv writes one: no sign, no
// padding, nothing else.
func canonicalInt(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || strconv.Itoa(n) != s {
		return 0, false
	}
	return n, true
}
