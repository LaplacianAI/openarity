package db

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
)

// NameMax is the most characters a person's name is kept with. name_of in SQL
// cuts an address to as many.
const NameMax = 64

// The rules for a name shown to the model, a person's, an agent's, a file's
// or one a channel gives: written by hand beside the generated code, so the
// catch-up, history, mentions and the gateway name things one way.

// Name is a name as it is shown in a line the model reads: on one line
// (OneLine), without what hidesText says has no place in a name, and with a
// variation selector only right after a character that shows, as a sequence
// is written: one says how its character is drawn, and one anywhere else
// shows as nothing and could carry anything. A joiner or a selector
// otherwise stays: it is part of how a word or an emoji is written.
func Name(text string) string {
	var b strings.Builder
	afterShown := false
	for _, r := range text {
		switch {
		case hidesText(r):
			continue
		case unicode.Is(unicode.Variation_Selector, r):
			if !afterShown {
				continue
			}
			afterShown = false
		default:
			afterShown = !unicode.IsSpace(r) && !unicode.IsControl(r) && !Invisible(r)
		}
		b.WriteRune(r)
	}
	return OneLine(b.String())
}

// CleanName turns a name from outside, a sender's, a mention's or one a
// sign-in gives, into one that is safe to keep and show.
//
// Bytes that do not decode become spaces. The rest becomes a Name: one
// line, with nothing that hides text, but with the joiners and selectors it
// is written with (a Persian "نیم‌رخ" keeps its non-joiner). It is cut by CutName to
// NameMax characters, so it never ends in a space, or in a joiner
// left with nothing to join. Blank is asked last, as the cut can leave only
// what shows as nothing: such a name is empty, so a caller's word for nobody
// is used. So is a name whose email address the cut would leave part of,
// which nothing after could tell for one.
//
// Other characters that show as nothing, such as a zero-width space, stay
// inside a name. They add no way to pose as someone: a sender is told apart
// by their ref, not their name, and anyone can already take any name by
// writing it plainly.
func CleanName(raw string) string {
	whole := Name(strings.Map(func(r rune) rune {
		if r == utf8.RuneError {
			return ' '
		}
		return r
	}, raw))
	cleaned := CutName(whole, NameMax)
	if Blank(cleaned) || HoldsEmail(whole) && !HoldsEmail(cleaned) {
		return ""
	}
	return cleaned
}

// AccountName is what someone who signs in is called by, of a name that they or
// their provider give: CleanName, or "" where NameOf says it is none. Their
// sign-in id is one only where it reads as a name.
func AccountName(raw, subject string) string {
	return NameOf(CleanName(raw), CleanName(subject))
}

// Shown is a Name, or "" when nothing of it shows: what a caller names
// something by, before its own word for nothing.
func Shown(text string) string {
	if name := Name(text); !Blank(name) {
		return name
	}
	return ""
}

// AgentName is an agent's name as an agent reading the conversation is told
// it: Shown, and "unnamed" when nothing of it shows, so a line never reads
// as one without a speaker. An agent named "unnamed" reads the same; its
// name is its team's to choose.
func AgentName(name string) string {
	if name = Shown(name); name != "" {
		return name
	}
	return "unnamed"
}

// ReadName is what an agent's name is compared as: as an agent is shown it
// (AgentName), in any case, without the characters that show as nothing,
// which no one reading it writes back.
func ReadName(name string) string {
	return strings.ToLower(AgentName(strings.Map(func(r rune) rune {
		if Invisible(r) {
			return -1
		}
		return r
	}, name)))
}

// IsAgents is whether name reads as the name of one of agents, so that
// calling on it reaches that agent: an @ before it changes nothing.
func IsAgents(name string, agents []string) bool {
	name = strings.TrimLeft(name, " @")
	return name != "" && slices.ContainsFunc(agents, func(a string) bool { return ReadName(a) == ReadName(name) })
}

// address is an email address, wherever in a name it is, and id what an
// account's address on a channel looks like where it is no name.
var (
	address = regexp.MustCompile(`[^ @]@[^ @]+\.[^ @]`)
	id      = regexp.MustCompile(`[0-9@]|^[A-Z]+$`)
)

// HoldsEmail is whether an email address is in name.
func HoldsEmail(name string) bool { return address.MatchString(name) }

// NameOf is name where it is one someone whose address is ref can be called
// by, else "": their own address given for a name is none, unless it reads as
// one. It is name_of in SQL.
func NameOf(name, ref string) string {
	if !IsName(name) || name == ref && id.MatchString(name) {
		return ""
	}
	return name
}

// IsName is whether name is one someone can be called by: not empty, not only
// a number, whole or masked, with no phone's worth of digits in it and no
// email address. It is real_name in SQL.
func IsName(name string) bool {
	if HoldsEmail(name) {
		return false
	}
	digits := 0
	for _, r := range name {
		if unicode.IsDigit(r) {
			digits++
		}
	}
	return digits < 7 && strings.ContainsFunc(name, func(r rune) bool {
		return !unicode.IsDigit(r) && !strings.ContainsRune("-+(). •·∙⋅*…", r)
	})
}

// PersonName is a person's name as an agent reading the conversation is
// told it: Shown, "someone" when nothing of it shows, and marked "(a
// person)" when it reads as one of the forms an agent is shown as ("you",
// "... (you)", "... (agent)"). A person's name is theirs to choose, so it
// must not pass for the agent itself or for another agent. The mark is a
// second guard: what keeps a name from passing for a line of its own is that
// only the brain starts one.
func PersonName(who string) string {
	if who = Shown(who); who == "" {
		return "someone"
	}
	if reads := ReadsAs(who); reads == "you" || strings.HasSuffix(reads, "(you)") || strings.HasSuffix(reads, "(agent)") {
		return who + " (a person)"
	}
	return who
}

// Speaker is who wrote a message, as an agent handed it is told: PersonName,
// and marked as the list of who is here marks a person when an agent of the
// team has the name too, or the agent would call on that one by it.
func (r MessageSpeakerRow) Speaker() string {
	if IsAgents(r.Name, r.Agents) {
		return PersonName(r.Name) + names.PersonMark
	}
	return PersonName(r.Name)
}

// Cut is text cut at n characters (none when n is below zero), on a
// character, without what the cut left at its end that shows nothing and
// belongs to nothing: a character that shows as nothing (a joiner, a
// non-joiner, a zero-width space, a direction mark), or a selector after
// one. A selector right after a character that shows stays, as it says how
// that one is drawn.
func Cut(text string, n int) string {
	return cut(text, n, false)
}

// CutName is a name cut as Cut cuts, its spaces at the end trimmed with
// what shows nothing, so a joiner before a space the cut ends on goes too.
func CutName(text string, n int) string {
	return cut(text, n, true)
}

// cut is Cut, trimming spaces at the end too when trimSpaces is set. Text
// within n characters is not cut, and nothing of it is trimmed.
func cut(text string, n int, trimSpaces bool) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	runes = runes[:max(n, 0)]
	for len(runes) > 0 && dangles(runes, trimSpaces) {
		runes = runes[:len(runes)-1]
	}
	return string(runes)
}

// dangles is whether the last of runes is what a cut must not end on: a
// character that shows as nothing; a selector after a character that shows
// nothing, after a space, or at the start; and a space when trimSpaces is
// set. A selector after a character
// that shows belongs to it.
func dangles(runes []rune, trimSpaces bool) bool {
	last := runes[len(runes)-1]
	switch {
	case trimSpaces && unicode.IsSpace(last):
		return true
	case unicode.Is(unicode.Variation_Selector, last):
		if len(runes) == 1 {
			return true
		}
		before := runes[len(runes)-2]
		return Invisible(before) || unicode.IsSpace(before)
	}
	return Invisible(last)
}

// ignorableTags are the tag characters (U+E0000 to U+E007F), which spell
// letters a reader cannot see, and the code points around them that Unicode
// keeps to be drawn as nothing (to U+E0FFF), the variation selectors U+E0100
// to U+E01EF aside.
var ignorableTags = &unicode.RangeTable{R32: []unicode.Range32{
	{Lo: 0xE0000, Hi: 0xE00FF, Stride: 1},
	{Lo: 0xE01F0, Hi: 0xE0FFF, Stride: 1},
}}

// directionControls are the embeddings, overrides and isolates that reorder
// how the text after them is drawn (U+202A to U+202E, U+2066 to U+2069). The
// marks U+200E and U+200F are not among them: they reorder nothing, and a
// name written right to left may need them.
var directionControls = &unicode.RangeTable{R16: []unicode.Range16{
	{Lo: 0x202A, Hi: 0x202E, Stride: 1},
	{Lo: 0x2066, Hi: 0x2069, Stride: 1},
}}

// hidesText is whether a character has no place in a name and can hide text
// in it: one of ignorableTags or a direction control.
func hidesText(r rune) bool {
	return unicode.Is(ignorableTags, r) || unicode.Is(directionControls, r)
}

// ReadsAs is what a name reads as, to compare with the forms an agent or a
// mention is shown as ("you", "... (you)", "... (agent)"): without what
// shows as nothing, lookalikes made plain by NFKC (a fullwidth "（you）"),
// lower case, and only its letters, digits and brackets, so no mark, blank,
// filler or space sits between them. Letters of other scripts that look like
// Latin ones (a Cyrillic "у") are still other letters.
func ReadsAs(name string) string {
	return strings.Map(func(r rune) rune {
		if !Invisible(r) && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '(' || r == ')') {
			return r
		}
		return -1
	}, strings.ToLower(norm.NFKC.String(name)))
}

// Blank is whether nothing of a text shows: it is empty, or only spaces and
// characters that show as nothing.
func Blank(text string) bool {
	return strings.TrimFunc(text, func(r rune) bool { return unicode.IsSpace(r) || Invisible(r) }) == ""
}

// Invisible is whether a character shows as nothing: a format character (a
// zero-width space, a direction mark), a variation selector, or another
// that Unicode says to ignore when drawing (a filler, a combining joiner),
// or the blank Braille pattern, which draws as a space. Text keeps them,
// since a joiner or a selector is part of how a word or an emoji is
// written; only what a name is compared or checked as leaves them out.
func Invisible(r rune) bool {
	return unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Variation_Selector, r) ||
		unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) || unicode.Is(braille, r)
}

// braille is the blank Braille pattern, which draws as a space.
var braille = &unicode.RangeTable{R16: []unicode.Range16{{Lo: 0x2800, Hi: 0x2800, Stride: 1}}}

// UnreadChars is, as a bracket of a Postgres regular expression, the
// characters a name is compared without: what Invisible says shows as nothing,
// spaces, and control characters but NUL, which Postgres holds none of.
var UnreadChars = bracket(unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point,
	braille, unicode.White_Space, unicode.Cc)

// bracket is a regular expression's bracket of the characters in tables.
func bracket(tables ...*unicode.RangeTable) string {
	var b strings.Builder
	add := func(lo, hi, stride uint32) {
		if stride != 1 {
			for r := lo; r <= hi; r += stride {
				fmt.Fprintf(&b, `\U%08x`, r)
			}
			return
		}
		fmt.Fprintf(&b, `\U%08x-\U%08x`, max(lo, 1), hi)
	}
	for _, t := range tables {
		for _, r := range t.R16 {
			add(uint32(r.Lo), uint32(r.Hi), uint32(r.Stride))
		}
		for _, r := range t.R32 {
			add(r.Lo, r.Hi, r.Stride)
		}
	}
	return "[" + b.String() + "]"
}

// OneLine is text on one line, as a name or a file's name is shown in a line
// the model reads, which must not start a line of its own: every run of
// whitespace and control characters, line breaks and the separators U+001C
// to U+001F included, made one space.
func OneLine(text string) string {
	return strings.Join(strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
}
