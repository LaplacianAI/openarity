package speech

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Sentences cuts what an agent writes into what can be said, while it is written. Agents
// write Markdown, and what is no sentence is not said: code, tables, addresses.
type Sentences struct {
	rest  string // what no sentence was made of yet
	coded bool   // it is code, up to the next fence
}

// Add is the sentences that are whole now that more was written.
func (s *Sentences) Add(text string) (out []string) {
	for s.rest += text; ; {
		end, line := ends(s.rest)
		if end < 0 {
			return out
		}
		out = append(out, s.says(s.rest[:end], line)...)
		s.rest = s.rest[end:]
	}
}

// End is what is left once nothing more is written.
func (s *Sentences) End() []string {
	rest := s.rest
	s.rest = ""
	return s.says(rest, true)
}

// Rest is what is left where it ends as a sentence does. More may come all the same.
func (s *Sentences) Rest() []string {
	if rest := strings.TrimSpace(s.rest); !ended.MatchString(rest) || shorts.MatchString(rest) || counts.MatchString(rest) {
		return nil
	}
	return s.End()
}

func (s *Sentences) says(text string, line bool) []string {
	if fence := strings.HasPrefix(strings.TrimSpace(text), "```"); fence && line {
		s.coded = !s.coded
		return nil
	}
	if s.coded || table.MatchString(text) {
		return nil
	}
	if text = Aloud(text); strings.IndexFunc(text, unicode.IsLetter) < 0 && strings.IndexFunc(text, unicode.IsDigit) < 0 {
		return nil
	}
	return parts(text)
}

// saidLongest is how many letters a voice is given at most: one of them takes no more.
const saidLongest = 200

// parts are the parts of a sentence that is too long for a voice: up to a comma, or else a
// blank.
func parts(text string) (out []string) {
	for {
		all := []rune(text)
		if len(all) <= saidLongest {
			return append(out, text)
		}
		text = string(all)
		head := string(all[:saidLongest])
		at := strings.LastIndexAny(head, ",;:") + 1
		if at < len(head)/3 {
			at = strings.LastIndexByte(head, ' ') + 1
		}
		if at < 1 {
			at = len(head)
		}
		out = append(out, strings.TrimSpace(text[:at]))
		text = strings.TrimSpace(text[at:])
	}
}

var (
	// stops end a sentence, with what may close it, before a blank.
	stops = regexp.MustCompile(`[.!?…]+["”’)\]*_]*\s|[।॥。！？]["”’」』）]*`)
	ended = regexp.MustCompile(`[.!?…:]["”’)\]*_]*$`)
	// shorts are words with a full stop that ends no sentence, and so is a letter alone.
	shorts = regexp.MustCompile(`(?i)(?:^|[\s(“"])(?:\pL|mr|mrs|ms|dr|prof|st|vs|e\.g|i\.e|etc|no|nr|approx|incl|inc|ltd|fig|jan|feb|mar|apr|jun|jul|aug|sept?|oct|nov|dec)\.$`)
	// counts are what stands before a line of a list: "1. Open the mail".
	counts = regexp.MustCompile(`(?:^|\n)\s*\d{1,3}\.$`)
	table  = regexp.MustCompile(`^\s*\|.*\|\s*$|^\s*[-|:\s]{3,}$`)
)

// ends is after which byte of a text its first sentence is over, or -1 where nobody knows
// yet, and whether that is as its line is.
func ends(text string) (at int, line bool) {
	newline := strings.IndexByte(text, '\n')
	for from := 0; ; {
		stop := stops.FindStringIndex(text[from:])
		if stop == nil || newline >= 0 && from+stop[0] > newline {
			break
		}
		at := from + stop[1]
		before := text[:from+stop[0]+1]
		next, n := utf8.DecodeRuneInString(strings.TrimLeft(text[at:], " \t"))
		switch {
		case text[at-1] == '\n':
			return at, true
		case n == 0 && !strings.ContainsAny(text[from+stop[0]:at], "।॥。！？"):
			return -1, false // what comes next says whether that was one
		case shorts.MatchString(before), unicode.IsLower(next):
			from = at
		default:
			return at, false
		}
	}
	if newline >= 0 {
		return newline + 1, true
	}
	return -1, false
}

var (
	linked  = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	address = regexp.MustCompile(`<?https?://[^\s>)]+>?`)
	leads   = regexp.MustCompile(`^\s*(?:#{1,6}\s+|[-*•+]\s+|>\s*|\d{1,3}[.)]\s+|- \[[ xX]\]\s+)+`)
	marks   = strings.NewReplacer("**", "", "__", "", "`", "", "~~", "", "→", ", ", "•", "", "&", " and ")
	slanted = regexp.MustCompile(`(^|[\s("“])[*_]([^*_]+)[*_]($|[\s.,;:!?)"”])`)
)

// Aloud is a line as somebody reads it out: with no signs that only set it, and "a link" for
// an address that nobody wants to hear.
func Aloud(text string) string {
	text = linked.ReplaceAllString(text, "$1")
	text = address.ReplaceAllString(text, "a link")
	text = leads.ReplaceAllString(text, "")
	text = slanted.ReplaceAllString(marks.Replace(text), "$1$2$3")
	text = strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.So, unicode.Sk, unicode.Cs, unicode.Co) || r == '\uFE0F' || r == '\u200D' { // pictures
			return -1
		}
		return r
	}, text)
	return strings.Join(strings.Fields(text), " ")
}

// script is a way to write that tells a language, or a few.
type script struct {
	in    *unicode.RangeTable
	codes []string // by their first letters, the likeliest first
}

var scripts = []script{
	{unicode.Tamil, []string{"ta"}},
	{unicode.Telugu, []string{"te"}},
	{unicode.Kannada, []string{"kn"}},
	{unicode.Malayalam, []string{"ml"}},
	{unicode.Devanagari, []string{"hi", "mr", "ne"}},
	{unicode.Bengali, []string{"bn", "as"}},
	{unicode.Gujarati, []string{"gu"}},
	{unicode.Gurmukhi, []string{"pa"}},
	{unicode.Oriya, []string{"or"}},
	{unicode.Arabic, []string{"ar", "ur", "fa"}},
	{unicode.Hebrew, []string{"he"}},
	{unicode.Greek, []string{"el"}},
	{unicode.Cyrillic, []string{"ru", "uk", "bg", "sr"}},
	{unicode.Hiragana, []string{"ja"}},
	{unicode.Katakana, []string{"ja"}},
	{unicode.Hangul, []string{"ko"}},
	{unicode.Han, []string{"zh", "ja"}},
	{unicode.Thai, []string{"th"}},
}

// english are words that stand in nearly any sentence in English, and in few others.
var english = strings.Fields("the and you that with this your they she have has from what there would could should it its is not about after before because when where which who been were them their his her our any please done now")

// isEnglish is whether some words are English, as every eighth of them tells.
func isEnglish(text string) bool {
	all, n := words.Of(text), 0
	for _, w := range all {
		if slices.Contains(english, w) {
			n++
		}
	}
	return n > 0 && 8*n >= len(all)
}

// fewest is how many words, none of them English, tell that a text is not. Of fewer, as in "Build
// failed.", nobody knows.
const fewest = 4

// Written is the language a text is written in, as far as its letters tell: of those that
// people speak, where one of these is written so, and else the likeliest. Where Latin letters
// are most of it, it is English where its words are, else the first other one they speak that
// is written in them, and else English too. Of a few words that tell nothing it is the first one.
func Written(text string, speaks []string) string {
	most, best := 0, []string(nil)
	latin := 0
	for _, r := range text {
		if unicode.Is(unicode.Latin, r) {
			latin++
		}
	}
	for _, s := range scripts {
		n := 0
		for _, r := range text {
			if unicode.Is(s.in, r) {
				n++
			}
		}
		// Names and words of English stand in any text, so other letters weigh more. Kana is
		// in each line of Japanese, and never in one of Chinese.
		if n *= 3; s.in == unicode.Hiragana {
			n *= 9
		}
		if n > max(most, latin) {
			most, best = n, s.codes
		}
	}
	code := func(base string) string {
		i := slices.IndexFunc(Languages, func(l Language) bool { return Base([]string{l.Code}) == base })
		return Languages[i].Code
	}
	if best != nil {
		for _, l := range speaks {
			if slices.Contains(best, Base([]string{l})) {
				return l
			}
		}
		return code(best[0])
	}
	latins := slices.DeleteFunc(slices.Clone(speaks), func(l string) bool {
		return slices.ContainsFunc(scripts, func(s script) bool { return slices.Contains(s.codes, Base([]string{l})) })
	})
	if !isEnglish(text) && len(words.Of(text)) < fewest && len(latins) > 0 {
		return latins[0]
	}
	of := func(l string) bool { return Base([]string{l}) == "en" == isEnglish(text) }
	if i := slices.IndexFunc(latins, of); i >= 0 {
		return latins[i]
	}
	if len(latins) > 0 && !isEnglish(text) {
		return latins[0]
	}
	return "en-US"
}
