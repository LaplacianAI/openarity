// Package requests sorts what runs ask to remember: each request screened,
// made clear on its own and compared with its owner's memories by one model
// call, then a person's own memory written and every other proposed in the
// Improvements queue. It runs in the background, off the memory queue and a
// sweep; nobody waits on it.
package requests

import (
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
)

// screen is why a text is refused, by the rules the remember tool held the
// request to, or "".
func screen(scope memory.Scope, text string, maxChars int, correction bool) string {
	rule := memory.Screen
	if scope == memory.About {
		rule = memory.ScreenAbout
	}
	if err := rule(text, maxChars, correction); err != nil {
		return err.Error()
	}
	return ""
}
