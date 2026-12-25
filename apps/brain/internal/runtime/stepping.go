package runtime

import (
	"regexp"
	"strings"
)

// stepping tells the steps an agent writes for its person's computer from its
// words, as they come. A step goes from its mark to the end of its line, or to
// the next mark in it: what a model writes before one is words, and no reason
// to read the step out.
type stepping struct {
	mark string
	// held is the step so far, or the end of the words that may yet turn out to
	// be a mark and what is put around one.
	held string
	step bool // whether held is a step
	mid  bool // whether words of this line were given already
	// owes is that words stand before the step on its line, so the break after
	// it is theirs as well.
	owes bool
}

// around is what a model may put around a step it means as one, and bulleted a
// line with nothing else in it yet.
const around = " \t`*•>–-"

var bulleted = regexp.MustCompile("^[" + around + "]*(?:\\d{1,2}[.)]?[" + around + "]*)?$")

// add takes the next piece of an answer, and gives its words and its steps on,
// in order. A step is given once its line has ended.
func (s *stepping) add(piece string, say, do func(string)) {
	s.held += piece
	for {
		if s.step {
			line, rest, ended := strings.Cut(s.held, "\n")
			one, next, another := strings.Cut(line, s.mark)
			if !ended && !another {
				return
			}
			s.does(one, do)
			switch {
			case !another:
				s.held, s.step = rest, false
				if s.owes {
					s.owes = false
					say("\n")
				}
			case ended:
				s.held = next + "\n" + rest
			default:
				s.held = next
			}
			continue
		}
		words, rest, found := strings.Cut(s.held, s.mark)
		if found {
			s.held = rest
			s.words(undressed(words, s.mid), say)
			s.step, s.owes, s.mid = true, s.mid, false
			continue
		}
		n := len(s.held) - s.maybe()
		s.words(s.held[:n], say)
		s.held = s.held[n:]
		return
	}
}

// end is that the line which is being written has ended, though with no break:
// the answer goes on with something else, or was finished.
func (s *stepping) end(say, do func(string)) {
	if s.step {
		s.does(s.held, do)
	} else {
		s.words(s.held, say)
	}
	s.held, s.step, s.mid, s.owes = "", false, false, false
}

func (s *stepping) words(w string, say func(string)) {
	if w == "" {
		return
	}
	s.mid = !strings.HasSuffix(w, "\n")
	say(w)
}

func (s *stepping) does(step string, do func(string)) {
	if step = strings.Trim(step, " \t\r`*"); step != "" {
		do(step)
	}
}

// maybe is how much of the end of the words held may yet be the start of a
// step: a part of its mark, and what a model puts before one.
func (s *stepping) maybe() int {
	rest := s.held
	for n := min(len(s.mark)-1, len(rest)); n > 0; n-- {
		if strings.HasSuffix(rest, s.mark[:n]) {
			rest = rest[:len(rest)-n]
			break
		}
	}
	return len(s.held) - len(undressed(rest, s.mid))
}

// undressed is some words without what stands around a step after them. mid is
// whether their line had words before.
func undressed(words string, mid bool) string {
	before, line := "", words
	if i := strings.LastIndexByte(words, '\n'); i >= 0 {
		before, line, mid = words[:i+1], words[i+1:], false
	}
	if !mid && bulleted.MatchString(line) {
		return before
	}
	return before + strings.TrimRight(line, around)
}

// wordsOf is an answer without its steps, as others read it. One that is steps
// alone says what they were, so that it does not look like no answer. open is
// the step it ends with, where that has no break after it.
func wordsOf(answer, mark string) (words, open string) {
	var said strings.Builder
	var steps []string
	s := stepping{mark: mark}
	say, do := func(w string) { said.WriteString(w) }, func(step string) { steps = append(steps, step) }
	s.add(answer, say, do)
	if s.step {
		s.does(s.held, func(step string) { open = step })
	}
	s.end(say, do)
	if words = strings.TrimSpace(said.String()); words == "" && len(steps) > 0 {
		words = "On your computer: " + strings.Join(steps, " · ")
	}
	return words, open
}
