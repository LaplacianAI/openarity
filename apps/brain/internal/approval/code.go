package approval

import "strings"

// A request's code is what a person types to answer it, and what its poll's
// options name: four characters, none that reads as another (no I, O, 0 or
// 1).
const (
	CodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	CodeLength   = 4
)

// IsCode is whether s is a code as one is drawn: CodeLength characters of
// CodeAlphabet, upper case.
func IsCode(s string) bool {
	if len(s) != CodeLength {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune(CodeAlphabet, r) {
			return false
		}
	}
	return true
}
