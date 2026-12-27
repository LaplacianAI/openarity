package cli

import (
	"strings"
	"unicode/utf8"
)

// OneLine is s on one line, limit characters at most, the last of them an
// ellipsis when it is cut: a cell of a table. limit is at least 1. The
// result is not quoted: pass it through Safe, after, as a cut made in
// quoted text could split an escape.
func OneLine(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return s[:cutAt(s, limit-1)] + "…"
}

// cutAt is the index of s's n-th character, len(s) when it has fewer: each
// invalid byte counts as one.
func cutAt(s string, n int) int {
	i := 0
	for range n {
		if i >= len(s) {
			return len(s)
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return i
}
