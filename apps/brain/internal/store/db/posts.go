package db

import (
	"strings"
	"unicode"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
)

// What an agent's post is, as posts.kind stores it and its CHECK names them.
// Written by hand beside the generated code, which sqlc leaves alone, so
// every package that writes a post spells it once.
const (
	PostSaid   = "said"
	PostShow   = "show"
	PostAsked  = "asked"
	PostFile   = "file"
	PostAnswer = "answer"
)

// PostKinds is every kind, in the CHECK's order.
var PostKinds = []string{PostSaid, PostShow, PostAsked, PostFile, PostAnswer}

// Speaker is who said a line of the conversation, as an agent reading it is
// told: self's own posts as "you", another agent's by its name and
// "(agent)", a person by PersonName. uuid.Nil as self is a reader that is no
// agent.
func (r ListSessionHistoryRow) Speaker(self uuid.UUID) string {
	switch {
	case r.Agent != "" && r.AgentID != nil && *r.AgentID == self && self != uuid.Nil:
		return "you"
	case r.Agent != "":
		return OneLine(r.Agent) + " (agent)"
	}
	return PersonName(r.Who)
}

// PersonName is a person's name as an agent reading the conversation is
// told it: on one line, "someone" when they have none, and marked "(a
// person)" when it reads as one of the forms an agent is shown as ("you",
// "... (you)", "... (agent)"). A person's name is theirs to choose, so it
// must not pass for the agent itself or for another agent. The mark is a
// second guard: what keeps a name from passing for a line of its own is that
// only the brain starts one.
func PersonName(who string) string {
	who = OneLine(who)
	if who == "" {
		return "someone"
	}
	if reads := readsAs(who); reads == "you" || strings.HasSuffix(reads, "(you)") || strings.HasSuffix(reads, "(agent)") {
		return who + " (a person)"
	}
	return who
}

// readsAs is what a name on one line (OneLine, so with nothing invisible
// left) reads as, to compare with the forms an agent is shown as: lookalikes
// made plain by NFKC (a fullwidth "（you）"), lower case, and only its
// letters, digits and brackets, so no mark, blank or space sits between them.
// Letters of other scripts that look like Latin ones (a Cyrillic "у") are
// still other letters.
func readsAs(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '(' || r == ')' {
			return r
		}
		return -1
	}, strings.ToLower(norm.NFKC.String(name)))
}

// invisible is whether a character shows as nothing: a format character
// (a zero-width space, a direction mark), a variation selector, or another
// that Unicode says to ignore when drawing (a filler, a combining joiner).
func invisible(r rune) bool {
	return unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Variation_Selector, r) ||
		unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r)
}

// OneLine is text on one line, as a name or a file's name is shown in a line
// the model reads, which must not start a line of its own: every run of
// whitespace and control characters, line breaks and the separators U+001C
// to U+001F included, made one space, and what shows as nothing dropped.
func OneLine(text string) string {
	return strings.Join(strings.FieldsFunc(strings.Map(func(r rune) rune {
		if invisible(r) {
			return -1
		}
		return r
	}, text), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
}
