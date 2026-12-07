package memory

import (
	"regexp"
	"strings"
)

// secretShapes are what a key, a token or a password looks like. A memory is
// told to every run it reaches, so a secret in one would be told too.
var secretShapes = []struct {
	what string
	re   *regexp.Regexp
}{
	{"an API key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`)},
	{"a Stripe secret key", regexp.MustCompile(`\b(sk|rk)_live_[A-Za-z0-9]{16,}`)},
	{"an AWS access key", regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"a GitHub token", regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{40,})`)},
	{"a Slack token", regexp.MustCompile(`\bxox[abpr]-[A-Za-z0-9-]{10,}`)},
	{"a Google API key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
	{"a private key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"a signed token", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)},
	{"a bearer token", regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/-]{20,}=*`)},
	{"an address with a password in it", regexp.MustCompile(`\b[a-z][a-z0-9+.-]*://[^\s:/@]+:[^\s@/]+@`)},
}

// passwordSet is a password given a value: "password=…" always, and
// "password: …" when the value has a digit or a symbol, so "password: rotate
// it every 90 days" is a fact and "password: hunter2!" is not.
var passwordSet = regexp.MustCompile(`(?i)\b(?:password|passwd|pwd)\b["']?\s*([:=])\s*["']?([^\s"']{6,})`)

// LooksSecret is what a text holds that looks like a secret, or "".
func LooksSecret(text string) string {
	for _, s := range secretShapes {
		if s.re.MatchString(text) {
			return s.what
		}
	}
	for _, m := range passwordSet.FindAllStringSubmatch(text, -1) {
		if m[1] == "=" || strings.ContainsFunc(m[2], notLetter) {
			return "a password"
		}
	}
	return ""
}

func notLetter(r rune) bool {
	return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
}
