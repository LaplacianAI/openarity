package mention

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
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

// Changes is whether showing it changes the text: a mention with no name,
// shown by the token it was sent as, reads as it was sent.
func (n Named) Changes() bool {
	return n.Token != "" && n.shown() != n.Token
}

// Shown is text as a model is shown it: each mention's token replaced, in
// one pass, by who it names. A token is replaced only where it stands whole,
// with no letter or digit on either side, so "@123" is never found inside
// "@1234" or an address; where tokens share a start, the longest is tried
// first. What a replacement says is never read again, so a name that holds a
// token is shown as it is.
func Shown(text string, named []Named) string {
	if len(named) == 0 {
		return text
	}
	ns := slices.Clone(named)
	slices.SortStableFunc(ns, func(a, b Named) int { return len(b.Token) - len(a.Token) })
	var b strings.Builder
	prev := rune(-1)
	for i := 0; i < len(text); {
		if n, ok := at(text, i, prev, ns); ok {
			b.WriteString(n.shown())
			prev, _ = utf8.DecodeLastRuneInString(n.Token)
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

// at is the mention whose token stands whole at text[i:], prev being the
// rune before it.
func at(text string, i int, prev rune, ns []Named) (Named, bool) {
	if word(prev) {
		return Named{}, false
	}
	for _, n := range ns {
		if n.Token == "" || !strings.HasPrefix(text[i:], n.Token) {
			continue
		}
		next, _ := utf8.DecodeRuneInString(text[i+len(n.Token):])
		if i+len(n.Token) < len(text) && word(next) {
			continue
		}
		return n, true
	}
	return Named{}, false
}

func word(r rune) bool {
	return r >= 0 && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

// Encode is named as a message keeps it, nil for none.
func Encode(named []Named) []byte {
	if len(named) == 0 {
		return nil
	}
	b, err := json.Marshal(named)
	if err != nil {
		return nil
	}
	return b
}

// Decode is what a message keeps, read back. Anything that does not read is
// none: the text is then shown as it was sent.
func Decode(raw []byte) []Named {
	var named []Named
	if err := json.Unmarshal(raw, &named); err != nil {
		return nil
	}
	return slices.DeleteFunc(named, func(n Named) bool { return n.Token == "" })
}
