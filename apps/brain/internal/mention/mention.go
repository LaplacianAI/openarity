package mention

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// TokenMax bounds a mention's Token and Handle, which name one person: an
	// address, never a sentence.
	TokenMax = 64
	// KeptMax is how many of a message's mentions are kept with it. Past it
	// a mention is not kept, and Show hides it if it looks like a number.
	KeptMax = 32
)

// Named is one person a message mentions, as a model is shown them. Token is
// the text the message names them by, exactly as sent ("@55293492875486").
// Name is who they are, empty when nobody knows. Handle is what the model is
// shown to name them back by, empty when it may be shown none: a phone
// number never is.
type Named struct {
	Token  string `json:"token"`
	Name   string `json:"name,omitempty"`
	Handle string `json:"handle,omitempty"`
}

// shown is what a model reads in place of the token.
func (n Named) shown() string {
	switch {
	case n.Name != "" && n.Handle != "":
		return n.Name + " (" + n.Handle + ")"
	case n.Name != "":
		return n.Name
	case n.Handle != "":
		return n.Handle
	default:
		return "someone"
	}
}

// Kept is what a message keeps of the mentions named in it: each whose
// token stands whole in text and is no longer than TokenMax, once per token,
// its name made plain and its handle kept only if it is one, at most
// KeptMax. A mention with no name is kept too, so Show knows its token is a
// handle it may show and not a number to hide.
func Kept(text string, named []Named) []Named {
	var out []Named
	seen := map[string]bool{}
	for _, n := range named {
		if n.Token == "" || utf8.RuneCountInString(n.Token) > TokenMax || seen[n.Token] || !InText(text, n.Token) {
			continue
		}
		seen[n.Token] = true
		if len(out) == KeptMax {
			break
		}
		n.Name, n.Handle = plainName(n.Name), handleOrNone(n.Handle)
		out = append(out, n)
	}
	return out
}

// plainName is a name with nothing in it that reads as a handle or a number:
// brackets and @ are taken out, so "Boss (@555)" cannot pose as a mention,
// and a name that is mostly a number (a contact saved as "+91 98765 43210")
// is no name at all.
func plainName(name string) string {
	name = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r == '(' || r == ')' || r == '@' {
			return -1
		}
		return r
	}, name)), " ")
	digits, letters := 0, 0
	for _, r := range name {
		switch {
		case unicode.IsDigit(r):
			digits++
		case unicode.IsLetter(r):
			letters++
		}
	}
	if digits >= 5 && digits > letters {
		return ""
	}
	return name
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

// numberLike is a token that may be a phone number: @ and five or more
// digits.
var numberLike = regexp.MustCompile(`@[0-9]{5,}`)

// Show is text as a model is shown it: each mention kept replaced by who it
// names, and any other token that may be a phone number (one past
// KeptMax, one in a message kept before its mentions were, one kept in a form
// that does not read) shown as someone. A token is replaced only where it
// stands whole, with no letter or digit on either side, so "@123" is never
// found inside "@1234" or "user@12345.com"; where tokens share a start, the
// longest is tried first. A replacement is never read again, so a name that
// holds a token is shown as it is, and a token right after one still
// stands whole.
func Show(text string, kept []Named) string {
	named := slices.Clone(kept)
	known := map[string]bool{}
	for _, n := range named {
		known[n.Token] = true
	}
	for _, t := range numberLike.FindAllString(text, -1) {
		if !known[t] {
			known[t] = true
			named = append(named, Named{Token: t})
		}
	}
	if len(named) == 0 {
		return text
	}
	slices.SortStableFunc(named, func(a, b Named) int { return len(b.Token) - len(a.Token) })
	var b strings.Builder
	prev := rune(-1)
	for i := 0; i < len(text); {
		if n, ok := tokenAt(text, i, prev, named); ok {
			b.WriteString(n.shown())
			prev = -1
			i += len(n.Token)
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		b.WriteString(text[i : i+size])
		prev = r
		i += size
	}
	return b.String()
}

// Render is a message's text as a model is shown it, from its mentions as
// the message keeps them. What does not read is no mentions: Show then hides
// every token that may be a number, so it fails closed.
func Render(text string, stored []byte) string {
	return Show(text, decode(stored))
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
		if at == 0 {
			prev = -1
		}
		if _, ok := tokenAt(text, at, prev, []Named{{Token: token}}); ok {
			return true
		}
		i = at + 1
	}
}

// tokenAt is the mention whose token stands whole at text[i:], prev being the
// rune before it (-1 for none).
func tokenAt(text string, i int, prev rune, named []Named) (Named, bool) {
	if isWordRune(prev) {
		return Named{}, false
	}
	for _, n := range named {
		if n.Token == "" || !strings.HasPrefix(text[i:], n.Token) {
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
// json.Marshal cannot fail on a slice of string fields.
func Encode(kept []Named) []byte {
	if len(kept) == 0 {
		return nil
	}
	b, _ := json.Marshal(kept)
	return b
}

// decode is what a message stores, read back: nil when nothing reads.
func decode(stored []byte) []Named {
	var named []Named
	if err := json.Unmarshal(stored, &named); err != nil {
		return nil
	}
	return slices.DeleteFunc(named, func(n Named) bool { return n.Token == "" })
}
