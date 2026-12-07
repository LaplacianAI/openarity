package whatsapp

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
)

// handleMax bounds the digits of a handle the model may write back: a LID
// or a phone number's user. Its least is mention.NumberDigits, as fewer is
// nothing a model is shown as a handle.
const handleMax = 20

// Handles are the digits of each handle text holds, once each, in order:
// an @ and mention.NumberDigits to handleMax digits, as HandleOf writes one,
// with no letter, digit or _ touching either side and no domain after it.
// "@55293492875486" is one; "a@5529…", "@12", "@5529…x" and "@1234567.com"
// are not.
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
		end := start + 1
		for end < len(text) && text[end] >= '0' && text[end] <= '9' {
			end++
		}
		i = end
		if n := end - start - 1; n < mention.NumberDigits || n > handleMax || mention.DomainAt(text, end) {
			continue
		}
		prev, _ := utf8.DecodeLastRuneInString(text[:start])
		next, _ := utf8.DecodeRuneInString(text[end:])
		if start > 0 && isWord(prev) || end < len(text) && isWord(next) {
			continue
		}
		f(start, end, text[start+1:end])
	}
}

// isWord is a rune a handle may not touch: one that would make it part of a
// word, a number or a name like snake_case.
func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
