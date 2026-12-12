package whatsapp

import (
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/markdown"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// PollPart ends the id of the part that asks a surface's choice: the reply's
// id, then ":poll". A vote names the message it was cast on, which the socket
// maps back to this part, so to the surface it answers.
const PollPart = ":poll"

// choiceQuestion is a poll's question when its choice has no label.
const choiceQuestion = "Choose one"

// pollQuestionMax is the most a poll's question holds. Neither question this
// package asks is cut to it, so each is held within it as the code is
// compiled, beside where it is written: a choice's here, an approval's by
// PollQuestion.
const pollQuestionMax = 255

// If this does not compile, surface.MaxLabel was raised past what a poll's
// question holds, and a choice's question, its label whole, could be
// refused by WhatsApp: a negative constant is no uint.
const _ = uint(pollQuestionMax - surface.MaxLabel)

// surfaceText is what a run showed as Markdown, and the poll its choice is
// voted on: words as they are, a table in a code block so its columns line
// up, and a choice of one as a poll after the words. A choice of several is
// its numbered text, answered by typing: WhatsApp sends a vote on every
// tick, and the first vote answers, so a poll would settle on the first
// (DECISIONS.md, "A channel draws a surface"). A surface asks one thing at
// most, so there is one poll at most; nil where nothing is voted on.
func surfaceText(sh *gateway.Shown) (string, *Poll) {
	var parts []string
	if sh.By != "" {
		parts = append(parts, marked("_", sh.By))
	}
	var poll *Poll
	for _, b := range sh.Blocks {
		switch {
		case b.Kind == surface.BlockHeader:
			parts = append(parts, marked("**", b.Text))
		case b.Kind == surface.BlockContext:
			parts = append(parts, marked("_", b.Text))
		case b.Kind == surface.BlockFields:
			lines := make([]string, len(b.Fields))
			for i, f := range b.Fields {
				lines[i] = literal(f.Value)
				if f.Label != "" {
					lines[i] = marked("**", f.Label+":") + " " + lines[i]
				}
			}
			parts = append(parts, strings.Join(lines, "\n"))
		case b.Kind == surface.BlockTable:
			parts = append(parts, markdown.Table(b.Columns, b.Rows))
		case b.Kind == surface.BlockChoice && !b.Choice.Multi:
			poll = choicePoll(b.Choice)
		default:
			parts = append(parts, b.Text)
		}
	}
	// A block that draws as nothing, such as an empty header, leaves no
	// blank paragraph behind.
	parts = slices.DeleteFunc(parts, func(p string) bool { return p == "" })
	return strings.Join(parts, "\n\n"), poll
}

// marks are the characters Format and WhatsApp read as formatting.
const marks = "*_~`"

// marked is the brain's own words in a mark, bold or italic, or, when they
// hold a mark of their own (a tool named create_issue), as code instead,
// which neither Format nor WhatsApp reads inside: words never take on a
// mark they did not ask for, nor break the one around them.
func marked(mark, words string) string {
	switch {
	case words == "":
		// Nothing to mark: two marks alone would be drawn as they are.
		return ""
	case !strings.ContainsAny(words, marks):
		return mark + words + mark
	}
	return literal(words)
}

// literal is words that may hold marks, a call's argument, shown as typed:
// as code when they hold one. A backtick, which would end the code early, is
// drawn as a lookalike, ˋ.
func literal(words string) string {
	if !strings.ContainsAny(words, marks) {
		return words
	}
	return "`" + strings.ReplaceAll(words, "`", "ˋ") + "`"
}

// choicePoll is a choice of one as a single-choice poll, its options as
// gateway.ChoicePollOptions draws them, which is how a vote is read back.
func choicePoll(c *surface.Choice) *Poll {
	q := c.Label
	if q == "" {
		q = choiceQuestion
	}
	return &Poll{Question: q, Options: gateway.ChoicePollOptions(*c)}
}
