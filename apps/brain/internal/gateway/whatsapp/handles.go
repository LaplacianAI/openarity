package whatsapp

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// handleMin and handleMax bound the digits of a handle the model may
	// write back: a LID or a phone number's user, never a short number.
	handleMin = 5
	handleMax = 20
)

// Handles are the digits of each handle text holds, once each, in order:
// an @ and handleMin to handleMax digits, with no letter or digit touching
// either side, as HandleOf writes one. "@55293492875486" is one;
// "a@5529…", "@12" and "@5529…x" are not.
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
		if n := end - start - 1; n < handleMin || n > handleMax {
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

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
