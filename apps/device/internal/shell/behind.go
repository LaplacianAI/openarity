package shell

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// What an agent's tools do behind it, while it hears them, is on show until that is over: no
// answer and nothing they say puts it away.

// behindID is one of these by its run and its number there.
func behindID(run string, n int32) string { return fmt.Sprintf("%s %d", run, n) }

// behind is that something goes on behind a run, or no more. The lock is held.
func (s *Shell) behind(e agents.Event, is agents.Behind) {
	id := behindID(e.RunID, is.N)
	s.notBehind(func(b Behind) bool { return b.ID == id })
	if !is.On() || !s.runs[e.RunID].on {
		return
	}
	began := time.Now().Add(-e.Late - time.Duration(is.Seconds*float64(time.Second)))
	s.now.Behind = append(s.now.Behind, Behind{ID: id, Who: Clean(e.Agent), Text: toolName(is.Tool), Since: began.UnixMilli()})
}

// nothingBehind is that nothing goes on behind a run any more. The lock is held.
func (s *Shell) nothingBehind(run string) {
	s.notBehind(func(b Behind) bool { return strings.HasPrefix(b.ID, run+" ") })
}

// notBehind takes some off what is on show. That is made anew, as whoever draws it may still
// have the last one.
func (s *Shell) notBehind(which func(Behind) bool) {
	s.now.Behind = slices.DeleteFunc(slices.Clone(s.now.Behind), which)
}

// stopsBehind ends one of them, and its agent goes on.
func (s *Shell) stopsBehind(id string) {
	run, number, _ := strings.Cut(id, " ")
	n, err := strconv.ParseInt(number, 10, 32)
	on, team, _ := s.session()
	if err != nil || on == nil {
		return
	}
	if err := on.StopBehind(team, run, int32(n)); err != nil {
		s.wentWrong(team, err)
		return
	}
	s.change(func() { s.notBehind(func(b Behind) bool { return b.ID == id }) })
}

// toolName is the name of a tool as words: "Gmail search messages" for
// "gmail_search_messages", and "Get PDF report" for "getPDFReport".
func toolName(tool string) string {
	var out strings.Builder
	was, all := ' ', []rune(Tame(tool)+"  ")
	for i, r := range all[:len(all)-2] {
		next := all[i+1]
		if next == 's' && unicode.IsUpper(was) && !unicode.IsLower(all[i+2]) {
			next = 'S' // several of what the letters stand for: "getURLs"
		}
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			out.WriteByte(' ')
		case unicode.IsUpper(r) && unicode.IsUpper(next) && (unicode.IsLower(was) || unicode.IsDigit(was)):
			out.WriteString(" " + string(r)) // letters that stand for words
		case unicode.IsUpper(r) && (unicode.IsLower(was) || unicode.IsDigit(was) || unicode.IsUpper(was) && unicode.IsLower(next)):
			out.WriteString(" " + string(unicode.ToLower(r)))
		default:
			out.WriteRune(r)
		}
		was = r
	}
	if text := Clean(out.String()); text != "" {
		return sentence(text)
	}
	return "A tool"
}

// ends is whether an answer ends with a text. One of several turns has the last words of
// each, a blank line between, and what the last turn wrote is on show already.
func ends(answer, with string) bool {
	return with != "" && (answer == with || strings.HasSuffix(answer, "\n\n"+with))
}
