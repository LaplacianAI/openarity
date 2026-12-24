package memory

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
)

// secretShapes are what a key, a token or a password looks like. A memory is
// told to every run it reaches, so a secret in one would be told too.
var secretShapes = []struct {
	what string
	re   *regexp.Regexp
}{
	{"an API key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`)},
	{"a Stripe secret key", regexp.MustCompile(`\b(sk|rk)_(live|test)_[A-Za-z0-9]{16,}`)},
	{"a webhook signing secret", regexp.MustCompile(`\bwhsec_[A-Za-z0-9+/=]{20,}`)},
	{"an AWS access key", regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"an AWS secret key", regexp.MustCompile(`(?i)\baws_?secret(_access)?_?key\b["']?\s*[:=]\s*["']?[A-Za-z0-9/+=]{40}`)},
	{"a GitHub token", regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{40,})`)},
	{"a Slack token", regexp.MustCompile(`\bxox[abpr]-[A-Za-z0-9-]{10,}`)},
	{"a Google API key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
	{"a private key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"a Telegram bot token", regexp.MustCompile(`\b(?:bot)?\d{6,}:[A-Za-z0-9_-]{30,}`)},
	{"a signed token", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)},
	{"a bearer token", regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/-]{20,}=*`)},
	{"an address with a password in it", regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s:/@]+:[^\s@/]+@`)},
}

// valued are a password, a key or a token given a value: "password=…"
// always, and "password: …" or "my password is …" when the value has a
// digit or a symbol, so "password: rotate it every 90 days" is a fact and
// "password: hunter2!" is not. A key or token's value is long as well. A
// value that only says where something is ("/srv/app", a wiki's address) is
// not a secret; see where. The name must end a word, and may end a longer
// one, as DB_PASSWORD, GITHUB_TOKEN or dbPassword do: a separator follows
// it, so "passwords:" and "tokens:" are not one. This is a net for the
// usual shapes, not every way a secret can be written.
var valued = []struct {
	what string
	re   *regexp.Regexp
	// least is the shortest value taken for a secret.
	least int
}{
	{"a password", regexp.MustCompile(`(?i)(?:password|passwd|pwd)["']?\s*(?P<sep>[:=]|is\b)\s*["']?(?P<value>[^\s"']+)`), 6},
	{"a key or a token", regexp.MustCompile(`(?i)(?:api[_-]?key|access[_-]?token|auth[_-]?token|(?:secret|private)[_-]?key|secret|token)["']?\s*(?P<sep>[:=]|is\b)\s*["']?(?P<value>[^\s"']+)`), 16},
}

// LooksSecret is what a text holds that looks like a secret, or "".
func LooksSecret(text string) string {
	for _, s := range secretShapes {
		if s.re.MatchString(text) {
			return s.what
		}
	}
	for _, v := range valued {
		sep, value := v.re.SubexpIndex("sep"), v.re.SubexpIndex("value")
		for _, m := range v.re.FindAllStringSubmatch(text, -1) {
			if len([]rune(m[value])) >= v.least && !where(m[value]) && (m[sep] == "=" || strings.ContainsFunc(m[value], unlikeAWord)) {
				return v.what
			}
		}
	}
	return ""
}

// plainPath is a path of plain names: letters, digits, dots, hyphens and
// underscores between its slashes.
var plainPath = regexp.MustCompile(`^(/[A-Za-z0-9._-]+)+/?$`)

// where is a value that says where something is, not what: a path of plain
// names, or a web address with no name, password, query or fragment in it
// and at most two parts to its path, none of them shaped like a token. A
// longer address can carry its secret in the path, as a webhook's does.
// Only the punctuation that closes a sentence or a bracket is trimmed: a
// "!" or "?" may end a password.
//
// It errs towards a secret: a part with a version in it, as python3.12, reads
// as a token, and the memory is refused for a person to write without it;
// a short or digitless one-part path after "password=" passes. Both are
// pinned in TestTheNetsEdges.
func where(value string) bool {
	value = strings.TrimRight(value, ".,;)")
	if plainPath.MatchString(value) {
		return noTokenIn(strings.Split(value, "/"))
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	path := strings.Trim(u.Path, "/")
	if path == "" {
		return true
	}
	parts := strings.Split(path, "/")
	return len(parts) <= 2 && noTokenIn(parts)
}

// noTokenIn reports whether every part of a path or an address reads like a
// name, not a key.
func noTokenIn(parts []string) bool {
	return !slices.ContainsFunc(parts, tokenLike)
}

// tokenLike is a part of a path or an address that reads like a key, not a
// name: eight characters or more, with letters and digits in it.
func tokenLike(part string) bool {
	return len(part) >= 8 && strings.ContainsFunc(part, unicode.IsLetter) && strings.ContainsFunc(part, unicode.IsDigit)
}

// unlikeAWord is a character a word in a sentence does not hold: a digit or
// a symbol other than a hyphen or the punctuation that ends a clause.
func unlikeAWord(r rune) bool {
	return !unicode.IsLetter(r) && !strings.ContainsRune("-.,;:!?)", r)
}

// phone is what a phone number is written as: a plus and its digits, or ten
// digits or more in groups. dateOrID, amounts and numbered are what may have as
// many digits and says what it is: a date or an id, an amount beside its
// currency, and a ticket's or an invoice's number. The last two take every
// group of digits there is, so a phone number beside one is never cut short.
// Digits alone, and a range of plain numbers, are taken for a phone number: a
// line refused can be put another way, one kept tells everyone in the chat.
// All read the text as plain has it.
var (
	phone    = regexp.MustCompile(`\+\d[\d ()./-]{6,}\d|\(?\b\d{1,5}\)?(?:` + between + `?\(?\d{2,5}\)?){2,4}\b`)
	dateOrID = regexp.MustCompile(`(?i)\b(?:` + dated("-") + `|` + dated(`\.`) + `|` + dated("/") + `|[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})\b`)
	amounts  = regexp.MustCompile(`(?i)` + currency + ` ?` + digits + `|(?:\+|\b)` + digits + ` ?` + currency)
	numbered = regexp.MustCompile(`(?i)\b(?:ticket|invoice)s? (?:no\.? |number |id )?#?` + digits + `\b`)

	// amount is written as one: nine digits at most unbroken, or in groups of
	// three, or of two and a last three as lakhs are, and a range of those.
	amount = regexp.MustCompile(`^(?:\d{1,9}(?:[.,]\d{1,2})?|` + grouped + `(?: ?-+ ?` + grouped + `)?)$`)
	oneRun = regexp.MustCompile(`^\D*\d+$`)
	// count is a number in groups of three by commas, which no phone number is.
	count = regexp.MustCompile(`^[1-9]\d{0,2}(?:,\d{3})+$`)
)

const (
	currency = `(?:[$€£¥₹]|\b(?:EUR|USD|GBP|INR|JPY|CHF|AUD|CAD|SGD|AED|euros?|dollars?|pounds?|rupees?)\b)`
	between  = `(?:[ .,]| ?[/-]+ ?)`
	digits   = `\d+(?:` + between + `\d+)*`
	grouped  = `(?:[1-9]\d{0,2}(?:(?: \d{3})+(?:[.,]\d{1,2})?|(?:\.\d{3})+(?:,\d{1,2})?|(?:,\d{3})+(?:\.\d{1,2})?)|[1-9]\d?(?:,\d{2})+,\d{3}(?:\.\d{1,2})?)`
)

// plain is a text with every way to write a digit, a space or a dash as one: a
// digit of another script, whose value is not needed, is 9.
// Invisible characters are refused before (CheckText).
func plain(text string) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case unicode.In(r, unicode.Pd, unicode.Pc), r == '\u2212':
			return '-'
		case r > unicode.MaxASCII && unicode.IsDigit(r):
			return '9'
		}
		return r
	}, norm.NFKC.String(text))
	return strings.Join(strings.Fields(text), " ")
}

// dated is a date with sep between its parts, its year first or last.
func dated(sep string) string {
	const year, part = `(?:19|20)\d\d`, `(?:0?[1-9]|[12]\d|3[01])`
	return year + sep + part + sep + part + `|` + part + sep + part + sep + year
}

// unsaid is a text without the numbers that say what they are.
func unsaid(text string) string {
	text = dateOrID.ReplaceAllString(text, " ")
	text = amounts.ReplaceAllStringFunc(text, func(m string) string {
		if amount.MatchString(strings.TrimFunc(m, func(r rune) bool { return !unicode.IsDigit(r) && r != '+' })) {
			return " "
		}
		return m
	})
	return numbered.ReplaceAllStringFunc(text, func(m string) string {
		if oneRun.MatchString(m) {
			return " "
		}
		return m
	})
}

// ScreenAbout is Screen for what is said of someone in a chat, which also
// holds no way to reach them: nobody approves it, so this is not left to the
// model alone.
func ScreenAbout(text string, maxChars int, correction bool) error {
	if err := Screen(text, LongestOf(About, maxChars), correction); err != nil {
		return err
	}
	if names.HoldsEmail(text) {
		return refuse(Invalid, "it holds an email address, and what is known of someone holds no way to reach them")
	}
	for _, m := range phone.FindAllString(unsaid(plain(text)), -1) {
		if strings.HasPrefix(m, "+") || digitsIn(m) >= 10 && !count.MatchString(m) {
			return refuse(Invalid, "it holds what looks like a phone number, and what is known of someone holds no way to reach them")
		}
	}
	return nil
}

func digitsIn(s string) (n int) {
	for _, r := range s {
		if unicode.IsDigit(r) {
			n++
		}
	}
	return n
}

// Screen holds what a run asks to remember to the rules every memory meets,
// and refuses one that looks like a secret. A correction with no text has
// nothing to screen.
func Screen(text string, maxChars int, correction bool) error {
	if correction && text == "" {
		return nil
	}
	if _, err := CheckText(text, maxChars); err != nil {
		return err
	}
	if what := LooksSecret(text); what != "" {
		return refuse(Invalid, "it holds what looks like %s, and a memory is told to every run it reaches", what)
	}
	return nil
}
