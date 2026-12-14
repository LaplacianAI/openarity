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
// must not pass for the agent itself or for another agent: the forms are
// matched as the name reads, without the characters that do not show (a
// zero-width space after "(you)") and with lookalikes that read the same
// made plain (a fullwidth "（you）"), by NFKC.
func PersonName(who string) string {
	who = OneLine(who)
	if who == "" {
		return "someone"
	}
	reads := strings.ToLower(OneLine(norm.NFKC.String(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, who))))
	if reads == "you" || strings.HasSuffix(reads, "(you)") || strings.HasSuffix(reads, "(agent)") {
		return who + " (a person)"
	}
	return who
}

// OneLine is text with every run of whitespace and control characters, line
// breaks and the separators U+001C to U+001F included, made one space: a name
// or a file's name shown in a line the model reads, which must not start a
// line of its own.
func OneLine(text string) string {
	return strings.Join(strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
}
