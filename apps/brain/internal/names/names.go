// Package names is the one rule a name of a team, channel, bot or agent
// keeps: the API's handlers and the agent harness both read it here, so the
// limit and what is refused cannot drift apart.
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
