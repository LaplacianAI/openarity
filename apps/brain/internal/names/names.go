// Package names is the rules a name keeps: which a team, channel, bot or
// agent may be given (this file), which the API's handlers and the agent
// harness both read here so the limit and what is refused cannot drift apart;
// and how one is cleaned, compared and shown to a model, and what a person may
// be called by (shown.go).
package names

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Max is the longest name, in characters (code points) as the spec's
// maxLength counts them, not in bytes.
const Max = 200

// Rule is what a name that is not one is refused with. It states Max, which
// TestRuleStatesTheLimit holds it to.
const Rule = "name must be between 1 and 200 characters, with no control characters or line breaks"

// Fits is whether name is valid UTF-8 of at most Max characters with no
// control character (Cc: NUL, a newline, a tab, DEL) and no line or
// paragraph separator (U+2028, U+2029). A name is drawn on one line before
// an agent's words and in lists, so any of those would break it; Postgres
// refuses a NUL outright. Whether it may be empty or padded is the caller's.
func Fits(name string) bool {
	return utf8.ValidString(name) && utf8.RuneCountInString(name) <= Max &&
		strings.IndexFunc(name, breaks) < 0
}

func breaks(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp)
}

// The marks a person's and a bot's name carry in the list of who is in a chat
// that an agent is given (runtime, takers.go), and may write back with the
// name. No new agent's name ends in one (harness.CheckName), so a marked name
// is an agent's only where it was named so before that was refused.
const (
	PersonMark = " (person)"
	BotMark    = " (bot)"
)

// Marked is name without the mark it ends in, in any case, and that mark; ""
// for a name with none.
func Marked(name string) (plain, mark string) {
	for _, m := range []string{PersonMark, BotMark} {
		if at := len(name) - len(m); at > 0 && strings.EqualFold(name[at:], m) {
			return strings.TrimSpace(name[:at]), m
		}
	}
	return name, ""
}
