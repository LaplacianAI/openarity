package approval

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
)

// codeAlphabet is what a code is drawn from: nothing that reads as another
// character, so no I, O, 0 or 1. ASCII, so a code's bytes are its
// characters.
const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// CodeLength is how many characters a request's code has: what a person
// types to answer it, and what its poll's options name.
const CodeLength = 4

// NewCode draws a code at random. Whether it is unused is the caller's to
// check, against the requests it would sit beside.
func NewCode() (string, error) {
	var b strings.Builder
	limit := big.NewInt(int64(len(codeAlphabet)))
	for range CodeLength {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", fmt.Errorf("drawing a code: %w", err)
		}
		b.WriteByte(codeAlphabet[n.Int64()])
	}
	return b.String(), nil
}

// IsCode is whether s is a code as NewCode draws one.
func IsCode(s string) bool {
	if len(s) != CodeLength {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune(codeAlphabet, r) {
			return false
		}
	}
	return true
}
