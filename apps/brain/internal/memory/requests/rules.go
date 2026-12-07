// Package requests sorts what runs ask to remember: each request screened,
// made clear on its own and compared with its owner's memories by one model
// call, then a person's own memory written and every other proposed in the
// Improvements queue. It runs in the background, off the memory queue and a
// sweep; nobody waits on it.
package requests

import (
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
)

// screen holds a request's text to the rules every memory meets, and refuses
// the shape of a secret. A correction with no text has nothing to screen. It
// answers why it refuses, or "".
func screen(text string, maxChars int, correction bool) string {
	if correction && text == "" {
		return ""
	}
	if _, err := memory.CheckText(text, maxChars); err != nil {
		return err.Error()
	}
	return secretReason(text)
}

// secretReason is why a text that looks like a secret is refused, or "".
func secretReason(text string) string {
	if what := memory.LooksSecret(text); what != "" {
		return "it holds what looks like " + what + ", and a memory is told to every run it reaches"
	}
	return ""
}
