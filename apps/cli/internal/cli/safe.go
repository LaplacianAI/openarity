package cli

import (
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/cli/internal/ui"
)

// Safe is a value as a table cell may show it. A plain value is returned as
// it is; one holding anything a terminal would act on rather than print — an
// escape sequence, a control character, a line break, a bidirectional
// override, invalid UTF-8 — is quoted with strconv.QuoteToGraphic, which
// escapes all of those and keeps one value to one row.
//
// Names, URLs, commands and references are written by any member with the
// right permission, and printed to whoever lists them, an admin included.
// Quoting everything would make every ordinary name look odd; quoting
// nothing lets one member clear another's screen. Inside a Table callback,
// and in an error that prints what the brain wrote; -o json carries what the
// brain sent.
func Safe(s string) string {
	if !utf8.ValidString(s) {
		return strconv.QuoteToGraphic(s)
	}
	for _, r := range s {
		if !strconv.IsGraphic(r) {
			return strconv.QuoteToGraphic(s)
		}
	}
	return s
}

// SafeName is Safe for a person's name, which may hold the two joiners the
// brain keeps in one, where they are part of how it is written (a Persian
// name, a joined emoji): a terminal prints them. Anywhere else, as between
// Latin or Cyrillic letters, one draws nothing and only hides that two names
// differ, so the name is quoted.
func SafeName(s string) string {
	if !utf8.ValidString(s) {
		return strconv.QuoteToGraphic(s)
	}
	runes := []rune(s)
	for i, r := range runes {
		if !strconv.IsGraphic(r) && !joinerIsWritten(runes, i) {
			return strconv.QuoteToGraphic(s)
		}
	}
	return s
}

const (
	nonJoiner = '\u200c'
	joiner    = '\u200d'
)

// joiningScripts are those whose letters are drawn joined, or as one, so a
// joiner between two of them says how.
var joiningScripts = []*unicode.RangeTable{
	unicode.Arabic, unicode.Syriac, unicode.Nko, unicode.Mongolian, unicode.Adlam, unicode.Hanifi_Rohingya,
	unicode.Devanagari, unicode.Bengali, unicode.Gurmukhi, unicode.Gujarati, unicode.Oriya,
	unicode.Tamil, unicode.Telugu, unicode.Kannada, unicode.Malayalam, unicode.Sinhala,
	unicode.Khmer, unicode.Myanmar, unicode.Tibetan,
}

// viramas take the vowel off the letter before them. A zero width joiner right
// after one changes how that letter is drawn, whatever follows: a word may end in it.
const viramas = "\u094d\u09cd\u0a4d\u0acd\u0b4d\u0bcd\u0c4d\u0ccd\u0d4d\u0dca"

// joinerIsWritten is whether runes[i] is a joiner that is part of how the text
// is written: between two letters of one of joiningScripts, or, for the zero
// width joiner, after a letter and its virama or between two emoji.
func joinerIsWritten(runes []rune, i int) bool {
	if runes[i] != nonJoiner && runes[i] != joiner || i == 0 {
		return false
	}
	// A mark or an emoji's variation selector belongs to what it is on.
	on := i - 1
	for on > 0 && unicode.Is(unicode.M, runes[on]) {
		on--
	}
	before := runes[on]
	if runes[i] == joiner && strings.ContainsRune(viramas, runes[i-1]) && joins(before, runes[i-1]) {
		return true
	}
	if i+1 == len(runes) {
		return false
	}
	after := runes[i+1]
	return joins(before, after) || runes[i] == joiner && isEmoji(before) && isEmoji(after)
}

// joins is whether letter is one of joiningScripts, and next a letter or mark
// of the same.
func joins(letter, next rune) bool {
	return unicode.IsLetter(letter) && (unicode.IsLetter(next) || unicode.Is(unicode.M, next)) &&
		slices.ContainsFunc(joiningScripts, func(s *unicode.RangeTable) bool { return unicode.Is(s, letter) && unicode.Is(s, next) })
}

// isEmoji is whether a character may be part of a joined emoji: a symbol, a
// skin tone, or the one arrow Unicode counts as a mathematical sign.
func isEmoji(r rune) bool {
	return r > unicode.MaxLatin1 && unicode.In(r, unicode.So, unicode.Sk) || r == '\u2194'
}

// ErrUnsafeForTerminal is a file that would act on the terminal it is printed
// to rather than be read on it.
var ErrUnsafeForTerminal = errors.New("the file holds control characters a terminal would act on — " +
	"redirect it to a file, or pass --raw to print it anyway")

// WriteRaw writes a file's bytes as they are stored. To a pipe or a file that
// is always right. To a terminal it is right for text and wrong for anything
// carrying an escape sequence: a skill's files are written by any member with
// skill:write, or by whoever published an imported skill, and printing one
// could rewrite the screen of whoever ran the command. force is the person
// saying they know.
func WriteRaw(opts *Options, body []byte, force bool) error {
	return writeRaw(opts.Stdout, ui.IsTerminal(opts.Stdout), body, force)
}

func writeRaw(w io.Writer, terminal bool, body []byte, force bool) error {
	if terminal && !force && actsOnTerminal(body) {
		return ErrUnsafeForTerminal
	}
	_, err := w.Write(body)
	return err
}

// actsOnTerminal reports bytes a terminal interprets rather than shows: any
// control character but tab and line feed, the C1 controls a UTF-8 terminal
// also honours, a carriage return that does not end a line — alone it moves
// back to the start and lets the rest overwrite what was printed — line and
// paragraph separators, bidirectional controls, and bytes that are not UTF-8.
func actsOnTerminal(body []byte) bool {
	if !utf8.Valid(body) {
		return true
	}
	text := string(body)
	for i, r := range text {
		switch {
		case r == '\t' || r == '\n':
		case r == '\r':
			if i+1 >= len(text) || text[i+1] != '\n' {
				return true
			}
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r), unicode.In(r, unicode.Zl, unicode.Zp):
			return true
		}
	}
	return false
}
