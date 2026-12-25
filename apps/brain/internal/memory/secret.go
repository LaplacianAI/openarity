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

// A phone number is ten digits or more, or eight after a plus, however they are
// set apart: a line is read as its runs of digits, each as long as nothing but
// signs and spaces is between two of them. A letter, a currency, a "#", and what
// separates the items of a list (", " or ";") end a run. A word that is a date,
// a time or the like is left out first (named), so the digits on each side of
// one are still counted together. A run that long is let through only when all
// of it says what else it is (notPhone): a line refused can be put another way,
// one kept tells everyone in the chat.
var (
	digitRun = regexp.MustCompile(`(?:\+[^\p{L}\d\p{Sc}]{0,3})?\d(?:(?:,|[^\p{L}\d,;#\p{Sc}]+)?\d)*`)
	// increment is the pluses of "C++" and "G++", which start no number.
	increment = regexp.MustCompile(`(?i)\b([cg])\+{2,}([^\d+]|$)`)
	// id is a UUID, which says nothing of what it is joined to.
	id = regexp.MustCompile(`(?i)(^|[^0-9a-z])[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\b`)
	// spaced is hours with a dot set apart, which plain writes as one word.
	spaced = regexp.MustCompile(`\b(` + dotted + `) - (` + dotted + `)\b`)

	// named is what a word can be as a whole that is no part of a number.
	named = []*regexp.Regexp{
		// A date, two of them, or days up to one.
		regexp.MustCompile(`^\D*(?:` + day + `(?:\.(?:` + month + `\.?)?|/` + month + `)?-)?` + date + `(?:[-/]` + date + `)?\D*$`),
		// Times.
		regexp.MustCompile(`^\D*` + clock + `(?:[-,/]` + clock + `)*\D*$`),
		regexp.MustCompile(`^\D*` + dotted + `-` + dotted + `\D*$`),
		// A time zone's offset.
		regexp.MustCompile(`(?i)^\(?(?:UTC|GMT)[+-](?:0?\d|1[0-4])\D*$`),
		// An IP address no phone number is written as: a network, one with its
		// port, or a private one. Any other can be the end of "+41 79.123.45.67".
		regexp.MustCompile(`^[^\d+]*(?:` + octet + `(?:\.` + octet + `){3}(?:/\d{1,2}|:\d{1,5})|192\.168\.` + octet + `\.` + octet + `)\D*$`),
	}

	// amount is in groups of three, or of two and a last three as lakhs are, or
	// a range of those; count is in groups of three by commas.
	amount = regexp.MustCompile(`^` + grouped + `(?: ?- ?` + grouped + `)?$`)
	count  = regexp.MustCompile(`^[1-9]\d{0,2}(?:,\d{3})+$`)
	whole  = regexp.MustCompile(`^\d+$`)

	moneyBefore = regexp.MustCompile(`(?i)(?:\p{Sc}|\b` + currency + `) ?$`)
	moneyAfter  = regexp.MustCompile(`(?i)^ ?(?:\p{Sc}|` + currency + `\b)`)
	numbers     = regexp.MustCompile(`(?i)\b(?:ticket|invoice)s? (?:no\.? |number |id )?#?$`)
)

const (
	currency = `(?:EUR|USD|GBP|INR|JPY|CHF|AUD|CAD|SGD|AED|euros?|dollars?|pounds?|rupees?)`
	grouped  = `(?:[1-9]\d{0,2}(?:(?: \d{3})+(?:[.,]\d{1,2})?|(?:\.\d{3})+(?:,\d{1,2})?|(?:,\d{3})+(?:\.\d{1,2})?)|[1-9]\d?(?:,\d{2})+,\d{3}(?:\.\d{1,2})?)`

	// A time with a dot is only taken for one on the quarter hour, as two
	// digits, a dot and two more are part of many a phone number.
	hour   = `(?:[01]?\d|2[0-3])`
	clock  = hour + `:[0-5]\d`
	dotted = hour + `\.(?:00|15|30|45)`
	octet  = `(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)`

	// The first two parts of a date are in either order, a day or a month.
	year  = `(?:19|20)\d\d`
	month = `(?:0?[1-9]|1[0-2])`
	day   = `(?:0?[1-9]|[12]\d|3[01])`
	date  = `(?:` + year + `(?:-` + day + `-|\.` + day + `\.|/` + day + `/)` + day + `|` +
		day + `(?:-` + day + `-|\.` + day + `\.|/` + day + `/)` + year + `)`
)

// holdsPhone is whether a text has a phone number in it.
func holdsPhone(text string) bool {
	words := slices.DeleteFunc(plain(text), func(w string) bool {
		return slices.ContainsFunc(named, func(r *regexp.Regexp) bool { return r.MatchString(w) })
	})
	text = increment.ReplaceAllString(strings.Join(words, " "), "$1$2")
	for _, at := range digitRun.FindAllStringIndex(text, -1) {
		run := text[at[0]:at[1]]
		plus := strings.Index(run, "+")
		if digitsIn(run) < 10 && (plus < 0 || digitsIn(run[plus:]) < 8) {
			continue
		}
		if !notPhone(text[:at[0]], run, text[at[1]:]) {
			return true
		}
	}
	return false
}

// notPhone is whether a run of digits is, as a whole, a count, an amount beside
// its currency, or a ticket's or an invoice's number. After a plus it is only so
// many thousand more, as "+12,000,000" is.
func notPhone(before, run, after string) bool {
	number, more := strings.CutPrefix(run, "+")
	if count.MatchString(number) || amount.MatchString(number) && (moneyBefore.MatchString(before) || moneyAfter.MatchString(after)) {
		return !more || strings.HasSuffix(number, "000")
	}
	return !more && whole.MatchString(number) && numbers.MatchString(before)
}

// plain is a text's words, with one way to write a digit and a dash, and
// without what shows as nothing or is an id.
func plain(text string) []string {
	text = strings.Map(func(r rune) rune {
		switch {
		case unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point):
			return -1
		case unicode.Is(unicode.Pd, r), r == '\u2212':
			return '-'
		case r > unicode.MaxASCII && unicode.IsDigit(r):
			return digitOf(r)
		}
		return r
	}, norm.NFKC.String(text))
	text = spaced.ReplaceAllString(strings.Join(strings.Fields(text), " "), "$1-$2")
	return strings.Fields(id.ReplaceAllString(text, "$1"))
}

// digitOf is a digit of another script as ours: each script has its ten in a
// row, from nought.
func digitOf(r rune) rune {
	value := rune(0)
	for unicode.IsDigit(r - value - 1) {
		value++
	}
	return '0' + value%10
}

func digitsIn(s string) (n int) {
	for _, r := range s {
		if unicode.IsDigit(r) {
			n++
		}
	}
	return n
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
	if holdsPhone(text) {
		return refuse(Invalid, "it holds what looks like a phone number, and what is known of someone holds no way to reach them")
	}
	return nil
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
