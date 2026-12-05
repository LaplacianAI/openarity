// Package requests sorts what runs ask to remember: each request screened,
// made clear on its own and compared with its owner's memories by one model
// call, then a person's own memory written and every other proposed in the
// Improvements queue. It runs in the background, off the memory queue and a
// sweep; nobody waits on it.
package requests

import (
	"regexp"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
)

// secretShapes are what a key or a token looks like, refused before any
// model reads the request: a memory is told to every run it reaches, so a
// secret in one would be told too.
var secretShapes = []struct {
	what string
	re   *regexp.Regexp
}{
	{"an API key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`)},
	{"an AWS access key", regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"a GitHub token", regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{40,})`)},
	{"a Slack token", regexp.MustCompile(`\bxox[abpr]-[A-Za-z0-9-]{10,}`)},
	{"a Google API key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
	{"a private key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"a signed token", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)},
}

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
	for _, s := range secretShapes {
		if s.re.MatchString(text) {
			return "it holds what looks like " + s.what + ", and a memory is told to every run it reaches"
		}
	}
	return ""
}
