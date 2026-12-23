package screen

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

const (
	passageMost = 900 // letters of one passage
	shortLine   = 70  // bytes: a cell of a table, a line of a list
	joinedMost  = 240 // bytes until short lines are joined no further
)

// Passages picks the parts of a long text that fit a request best, in the
// order they stand, up to most bytes: so a question about a page is answered
// without scrolling through it. "" is a request that names nothing in it.
func Passages(text, request string, most int) string {
	parts := paragraphs(text)
	want := meant(words.Telling(request), words.Stems(text))
	if len(want) == 0 || len(parts) == 0 {
		return ""
	}

	type scored struct {
		part  int
		score float64
	}
	var fits []scored
	for i, score := range scores(parts, want) {
		if score > 0 {
			fits = append(fits, scored{i, score})
		}
	}
	slices.SortStableFunc(fits, func(a, b scored) int { return cmp.Compare(b.score, a.score) })

	var keep []int
	size := 0
	for _, s := range fits {
		if size += min(len(parts[s.part]), passageMost); size > most {
			break
		}
		keep = append(keep, s.part)
	}
	slices.Sort(keep)
	var b strings.Builder
	for _, i := range keep {
		b.WriteString("- " + words.Cut(parts[i], passageMost) + "\n")
	}
	return b.String()
}

// paragraphs are the lines of a text, short ones joined to what is before
// them: alone, a cell of a table says nothing.
func paragraphs(text string) []string {
	var out []string
	for line := range strings.Lines(text) {
		// U+FFFC stands where a page has a picture.
		line = strings.Join(strings.Fields(strings.ReplaceAll(line, "\ufffc", " ")), " ")
		switch n := len(out); {
		case line == "":
		case n > 0 && len(out[n-1]) < joinedMost && len(line) < shortLine:
			out[n-1] += "; " + line
		default:
			out = append(out, line)
		}
	}
	return out
}

// meant is the words asked for as the text spells them: a name heard a little
// wrong is still that name.
func meant(want []string, have map[string]bool) []string {
	out := slices.Clone(want)
	for i, w := range out {
		if have[w] || utf8.RuneCountInString(w) <= 4 || strings.ContainsFunc(w, unicode.IsDigit) {
			continue
		}
		first, _ := utf8.DecodeRuneInString(w)
		near, far := w, utf8.RuneCountInString(w)/4+1
		for h := range have {
			if r, _ := utf8.DecodeRuneInString(h); r != first || utf8.RuneCountInString(h) <= 4 {
				continue
			}
			if d := words.Apart(h, w); d < far || d == far && h < near && near != w {
				near, far = h, d
			}
		}
		out[i] = near
	}
	return out
}

// scores is how well each part fits: by the words asked for that it holds, a
// rare one saying more. One word of several is no fit.
func scores(parts, want []string) []float64 {
	in, parted := make([]map[string]bool, len(parts)), map[string]int{}
	for i, p := range parts {
		in[i] = words.Stems(p)
		for _, w := range want {
			if in[i][w] {
				parted[w]++
			}
		}
	}
	out := make([]float64, len(parts))
	for i, p := range parts {
		score, n := 0.0, 0
		for _, w := range want {
			if in[i][w] {
				score += math.Log(1 + float64(len(parts))/float64(parted[w]))
				n++
			}
		}
		if n > 1 || len(want) == 1 {
			out[i] = score / (1 + float64(len(p))/2500)
		}
	}
	return out
}
