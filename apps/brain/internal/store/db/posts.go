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
		return AgentName(r.Agent) + " (agent)"
	}
	return PersonName(r.Who)
}

// AgentName is an agent's name as an agent reading the conversation is told
// it: a Name, and "unnamed" when nothing of it shows, so a line never reads
// as one without a speaker. An agent named "unnamed" reads the same; its
// name is its team's to choose.
func AgentName(name string) string {
	if name = Name(name); !Blank(name) {
		return name
	}
	return "unnamed"
}

// Name is a name, a person's, an agent's or a file's, as it is shown in a
// line the model reads: on one line (OneLine), and without the characters
// that have no place in a name and can hide text in it, the tag characters
// U+E0000 to U+E007F, which spell letters a reader cannot see, and the
// overrides and isolates that reorder how text is drawn (U+202A to U+202E,
// U+2066 to U+2069). A joiner or a selector stays: it is part of how a word
// or an emoji is written.
func Name(text string) string {
	return OneLine(strings.Map(func(r rune) rune {
		if (r >= 0xE0000 && r <= 0xE007F) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, text))
}

// PersonName is a person's name as an agent reading the conversation is
// told it: a Name, "someone" when nothing of it shows, and marked "(a
// person)" when it reads as one of the forms an agent is shown as ("you",
// "... (you)", "... (agent)"). A person's name is theirs to choose, so it
// must not pass for the agent itself or for another agent. The mark is a
// second guard: what keeps a name from passing for a line of its own is that
// only the brain starts one.
func PersonName(who string) string {
	who = Name(who)
	if Blank(who) {
		return "someone"
	}
	if reads := readsAs(who); reads == "you" || strings.HasSuffix(reads, "(you)") || strings.HasSuffix(reads, "(agent)") {
		return who + " (a person)"
	}
	return who
}

// readsAs is what a name reads as, to compare with the forms an agent is
// shown as: without what shows as nothing, lookalikes made plain by NFKC (a
// fullwidth "（you）"), lower case, and only its letters, digits and
// brackets, so no mark, blank, filler or space sits between them. Letters of
// other scripts that look like Latin ones (a Cyrillic "у") are still other
// letters.
func readsAs(name string) string {
	return strings.Map(func(r rune) rune {
		if !invisible(r) && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '(' || r == ')') {
			return r
		}
		return -1
	}, strings.ToLower(norm.NFKC.String(name)))
}

// Blank is whether nothing of a text shows: it is empty, or only spaces and
// characters that show as nothing.
func Blank(text string) bool {
	return strings.TrimFunc(text, func(r rune) bool { return unicode.IsSpace(r) || invisible(r) }) == ""
}

// invisible is whether a character shows as nothing: a format character
// (a zero-width space, a direction mark), a variation selector, or another
// that Unicode says to ignore when drawing (a filler, a combining joiner),
// or the blank Braille pattern, which draws as a space.
// Text keeps them, since a joiner or a selector is part of how a word or an
// emoji is written; only what a name is compared as leaves them out.
func invisible(r rune) bool {
	return unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Variation_Selector, r) ||
		unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) || r == '\u2800'
}

// OneLine is text on one line, as a name or a file's name is shown in a line
// the model reads, which must not start a line of its own: every run of
// whitespace and control characters, line breaks and the separators U+001C
// to U+001F included, made one space.
func OneLine(text string) string {
	return strings.Join(strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
}
