package whatsapp

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
)

// handleMax bounds the digits of a handle the model may write back: a LID
// or a phone number's user. Its least is mention.NumberDigits, as
// mention.NumberAt finds it.
const handleMax = 20

// Handles are the digits of each handle text holds, once each, in order:
// one mention.NumberAt finds, of at most handleMax digits, with no letter,
// digit or _ touching either side, and no / or ` right before it: a link's
// path, and a code span that starts with it, are no one to tag. One further
// inside a code span, "`run @1234567`", still is. "@55293492875486" is a
// handle; "a@5529…", "@12", "@5529…x", "@1234567.com", "t.me/@1234567" and
// "`@1234567`" are not.
func Handles(text string) []string {
	var out []string
	seen := map[string]bool{}
	eachHandle(text, func(_, _ int, digits string) {
		if !seen[digits] {
			seen[digits] = true
			out = append(out, digits)
		}
	})
	return out
}

// Retag is text with each handle whose digits to names written as those
// instead, in one pass: a member a group addresses by phone number is
// tagged by it, though the model wrote the LID it was shown.
func Retag(text string, to map[string]string) string {
	if len(to) == 0 {
		return text
	}
	var b strings.Builder
	last := 0
	eachHandle(text, func(start, end int, digits string) {
		if user, ok := to[digits]; ok {
			b.WriteString(text[last:start])
			b.WriteString("@" + user)
			last = end
		}
	})
	b.WriteString(text[last:])
	return b.String()
}

// eachHandle calls f with each handle in text: where it starts and ends,
// the @ included, and its digits.
func eachHandle(text string, f func(start, end int, digits string)) {
	for i := 0; i < len(text); {
		at := strings.IndexByte(text[i:], '@')
		if at < 0 {
			return
		}
		start := i + at
		i = start + 1
		tok, ok := mention.NumberAt(text, start)
		if !ok || len(tok)-1 > handleMax {
			continue
		}
		end := start + len(tok)
		i = end
		prev, _ := utf8.DecodeLastRuneInString(text[:start])
		next, _ := utf8.DecodeRuneInString(text[end:])
		touchesBefore := start > 0 && (isWord(prev) || prev == '/' || prev == '`')
		touchesAfter := end < len(text) && isWord(next)
		if touchesBefore || touchesAfter {
			continue
		}
		f(start, end, tok[1:])
	}
}

// isWord is a rune a handle may not touch: one that would make it part of a
// word, a number or a name like snake_case.
func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
