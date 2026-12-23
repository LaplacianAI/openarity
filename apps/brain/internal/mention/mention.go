// Package mention is how a message's mentions are shown to a model: by
// name, with a handle to name them back by, and never a phone number.
package mention

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	// TokenMax bounds a mention's Token and Handle, which name one person: an
	// address, never a sentence.
	TokenMax = 64
	// KeptMax is how many of a message's mentions are kept with it. Past it
	// a mention is not kept, and Show hides it if it looks like a number.
	KeptMax = 32
	// NumberDigits is how many digits make something look like a phone
	// number: a phone number has at least seven, a LID thirteen or more.
	NumberDigits = 7
	// readMax bounds how many mentions Keep reads of one message.
	readMax = 1000
)

// Named is one person a message mentions, as a model is shown them. Token is
// the text the message names them by, exactly as sent ("@55293492875486").
// Name is who they are, empty when nobody knows. Handle is what the model is
// shown to name them back by, empty when it may be shown none: a phone
// number never is, and a provider that knows only a number leaves it empty.
// Self is the account itself, shown as "you".
type Named struct {
	Token  string `json:"token"`
	Name   string `json:"name,omitempty"`
	Handle string `json:"handle,omitempty"`
	Self   bool   `json:"self,omitempty"`
	// At is shown with @ before the name.
	At bool `json:"at,omitempty"`
	// Person is shown with the mark of one after the name, an agent's too.
	Person bool `json:"person,omitempty"`
	// Bot is which of the channel's bots it is (Called); none for a person.
	Bot uuid.UUID `json:"bot,omitzero"`
}

// Mentions are a message's mentions once Keep has held them to its rules:
// the only mentions Show takes.
type Mentions []Named

// shown is what a model reads in place of the token. The name is shown as
// db.Shown has it, whenever it was kept: on one line, nothing in it that
// hides text, none when nothing of it shows.
func (n Named) shown() string {
	name := db.Shown(n.Name)
	if name != "" && n.Person {
		name += names.PersonMark
	}
	switch {
	case n.Self:
		return "you"
	case name != "" && n.Handle != "":
		return name + " (" + n.Handle + ")"
	case name != "" && n.At:
		return "@" + name
	case name != "":
		return name
	case n.Handle != "":
		return n.Handle
	default:
		return "someone"
	}
}

// Keep is what a message keeps of the mentions named in it: of the first
// readMax, each whose token stands whole in text and is no longer than
// TokenMax, once per token, its name made plain and its handle kept only if
// it is one, at most KeptMax. A mention with no name is kept too, so Show
// knows its token is a handle it may show and not a number to hide.
func Keep(text string, named []Named) Mentions {
	var out Mentions
	seen := map[string]bool{}
	for _, n := range named[:min(len(named), readMax)] {
		if len(out) == KeptMax {
			break
		}
		if n.Token == "" || utf8.RuneCountInString(n.Token) > TokenMax || seen[n.Token] || !InText(text, n.Token) {
			continue
		}
		seen[n.Token] = true
		n.Handle = handleOrNone(n.Handle)
		if !n.Self {
			n.Name = Plain(n.Name)
		}
		out = append(out, n)
	}
	return out
}

// Plain is a name with nothing in it that reads as a handle, a number or
// the account: brackets and @ are taken out, so "Boss (@555)" cannot pose as
// a mention; a name holding NumberDigits digits in a row, spaces and + - .
// between them aside, is no name at all, so "Alexander 98765 43210" does not
// carry a number in, nor is one with an email address in it; and a name that
// reads as "you" (db.ReadsAs: a joiner or a fullwidth letter in it changes
// nothing) is the account's alone.
func Plain(name string) string {
	if db.HoldsEmail(name) {
		return ""
	}
	name = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r == '(' || r == ')' || r == '@' {
			return -1
		}
		return r
	}, name)), " ")
	if db.ReadsAs(name) == "you" || holdsNumber(name) {
		return ""
	}
	return name
}

// holdsNumber is whether s has NumberDigits digits in a row, spaces and
// + - . between them aside, and what is drawn on or with a digit and not
// between them: a character that shows as nothing (db.Invisible: a joiner,
// a zero-width space) or a mark, so neither splits a number that reads whole.
func holdsNumber(s string) bool {
	run := 0
	for _, r := range s {
		switch {
		case unicode.IsDigit(r):
			if run++; run == NumberDigits {
				return true
			}
		case r == ' ' || r == '+' || r == '-' || r == '.':
		case db.Invisible(r), unicode.In(r, unicode.Mn, unicode.Me):
		default:
			run = 0
		}
	}
	return false
}

// handleOrNone is a handle that is @ and letters or digits only, within
// TokenMax; anything else is none, and the person is shown by name.
func handleOrNone(handle string) string {
	if len(handle) < 2 || handle[0] != '@' || utf8.RuneCountInString(handle) > TokenMax {
		return ""
	}
	for _, r := range handle[1:] {
		if !isWordRune(r) {
			return ""
		}
	}
	return handle
}

// Show is text as a model is shown it, in one pass:
//
//   - an @ followed by NumberDigits or more digits is a kept mention's, shown
//     by who it names, or, kept by none, someone: it may be a phone number,
//     so it is hidden whatever text touches it, unless a domain follows it
//     ("user@1234567.com" is an address, left as it is);
//   - any other kept mention's token is replaced where it stands whole, with
//     no letter or digit on either side, the longest first where tokens
//     share a start;
//   - Slack's mention of an account ("<@U123>") that no kept mention has, one
//     past the cap or of a message kept before they were, is someone's.
//
// A replacement is never read again, so a name that holds a token is shown
// as it is, and a token right after one still stands whole.
func Show(text string, kept Mentions) string {
	byToken := make(map[string]Named, len(kept))
	for _, n := range kept {
		byToken[n.Token] = n
	}
	others := slices.Clone(kept)
	slices.SortStableFunc(others, func(a, b Named) int { return len(b.Token) - len(a.Token) })
	var b strings.Builder
	prev := rune(-1)
	for i := 0; i < len(text); {
		if text[i] == '@' || text[i] == '<' {
			if tok, ok := NumberAt(text, i); ok {
				if n, kept := byToken[tok]; kept {
					b.WriteString(n.shown())
				} else {
					b.WriteString("someone")
				}
				prev = -1
				i += len(tok)
				continue
			}
			if n, ok := tokenAt(text, i, prev, others); ok {
				b.WriteString(n.shown())
				prev = -1
				i += len(n.Token)
				continue
			}
			if tok := accountAt(text, i); tok != "" {
				b.WriteString("someone")
				prev = -1
				i += len(tok)
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		b.WriteString(text[i : i+size])
		prev = r
		i += size
	}
	return b.String()
}

// NumberAt is the token at text[i:], an @ there, when it may be a phone
// number: the @ and NumberDigits or more digits, not followed by a domain.
func NumberAt(text string, i int) (string, bool) {
	if text[i] != '@' {
		return "", false
	}
	end := i + 1
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	if end-i-1 < NumberDigits || domainAt(text, end) {
		return "", false
	}
	return text[i:end], true
}

// account is a mention as Slack writes one: an account, and no name.
var account = regexp.MustCompile(`^<@[UW][A-Z0-9]+(?:\|[^<>]*)?>`)

// accountAt is the account's mention at text[i:], "" for none. It reads no
// further than the next "<", so Show stays linear in a text of many.
func accountAt(text string, i int) string {
	return account.FindString(text[i:])
}

// domainAt is whether a domain starts at text[i:]: a dot, then a letter.
// Digits it follows are part of an address ("user@1234567.com"), never a
// mention.
func domainAt(text string, i int) bool {
	if i+1 >= len(text) || text[i] != '.' {
		return false
	}
	r, _ := utf8.DecodeRuneInString(text[i+1:])
	return unicode.IsLetter(r)
}

// Render is a message's text as a model is shown it, from its mentions as
// the message keeps them. What does not read is no mentions: Show then hides
// every token that may be a number, so it fails closed.
func Render(text string, stored []byte) string {
	return Show(text, decode(stored))
}

// Called is how a message that mentions a bot reads to a model where it does
// (Render): "@scout". "" is a message that does not, or whose mention of it
// shows no name. It goes by the mention kept, never by the text: "@devops"
// holds "@dev", as "x@dev.io" does, and a person may have an agent's name.
func Called(stored []byte, bot uuid.UUID) string {
	for _, n := range decode(stored) {
		if bot != uuid.Nil && n.Bot == bot && db.Shown(n.Name) != "" {
			return n.shown()
		}
	}
	return ""
}

// InText is whether token stands whole somewhere in text.
func InText(text, token string) bool {
	if token == "" {
		return false
	}
	for i := 0; ; {
		j := strings.Index(text[i:], token)
		if j < 0 {
			return false
		}
		at := i + j
		prev, _ := utf8.DecodeLastRuneInString(text[:at])
		if _, ok := tokenAt(text, at, prev, []Named{{Token: token}}); ok {
			return true
		}
		i = at + 1
	}
}

// tokenAt is the mention whose token stands whole at text[i:], prev being the
// rune before it. One in brackets of its own ("<@U123>") is whole whatever
// touches it.
func tokenAt(text string, i int, prev rune, named []Named) (Named, bool) {
	for _, n := range named {
		if n.Token == "" || !strings.HasPrefix(text[i:], n.Token) {
			continue
		}
		if n.Token[0] == '<' && n.Token[len(n.Token)-1] == '>' {
			return n, true
		}
		if isWordRune(prev) {
			continue
		}
		end := i + len(n.Token)
		if next, _ := utf8.DecodeRuneInString(text[end:]); end < len(text) && isWordRune(next) {
			continue
		}
		return n, true
	}
	return Named{}, false
}

// isWordRune is a rune a token may not touch.
func isWordRune(r rune) bool {
	return r >= 0 && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

// Encode is kept mentions as a message stores them, nil for none.
// json.Marshal cannot fail on a slice of string and bool fields.
func Encode(kept Mentions) []byte {
	if len(kept) == 0 {
		return nil
	}
	b, _ := json.Marshal(kept)
	return b
}

// decode is what a message stores, read back: none when nothing reads. What
// it stored was kept by Keep when it was written.
func decode(stored []byte) Mentions {
	var named Mentions
	if err := json.Unmarshal(stored, &named); err != nil {
		return nil
	}
	return slices.DeleteFunc(named, func(n Named) bool { return n.Token == "" })
}
