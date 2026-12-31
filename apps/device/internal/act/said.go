package act

import (
	"slices"
	"strings"
	"sync"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Said is one thing that the person said. All who work at what they asked for hold the same one, in
// whichever run: once a deed was done for it, or they said no, that is so for each of them.
type Said struct {
	text string
	of   *Said // the first words of it, where these were said before all of it was known
	// echo is that it is no more than what an ear was told is on the screen. Where nobody talks that
	// may hear just this, so no deed is done for it unasked.
	echo bool

	mu    sync.Mutex
	void  bool     // they said no since
	wrong bool     // they never said it (TakeBack): it authorizes nothing
	spent []string // the kinds of deeds that were done for it (Question.spends)
}

// NewSaid is something they said. of is what they had said of it before, or none.
func NewSaid(text string, echo bool, of *Said) *Said { return &Said{text: text, echo: echo, of: of} }

// gone is whether it is good for no deed that goes by one of these names any more.
func (s *Said) gone(looks []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.void || slices.ContainsFunc(looks, func(k string) bool { return slices.Contains(s.spent, k) })
}

func (s *Said) spend(notes []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range notes {
		if !slices.Contains(s.spent, k) {
			s.spent = append(s.spent, k)
		}
	}
}

func (s *Said) refuse() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.void = true
}

// TakeBack is that they never said it: it was heard otherwise. No deed is done for it from here on.
func (s *Said) TakeBack() {
	for ; s != nil; s = s.of {
		s.refuse()
		s.mu.Lock()
		s.wrong = true
		s.mu.Unlock()
	}
}

// TakenBack is whether they never said it.
func (s *Said) TakenBack() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wrong
}

// left is what of it still stands for a deed that goes by one of these names: nothing, or what came
// after its first words where these are gone.
func (s *Said) left(looks []string) string {
	switch {
	case s.echo, s.gone(looks):
		return ""
	case s.of != nil && s.of.gone(looks):
		rest, is := strings.CutPrefix(words.Fold(s.text), words.Fold(words.Plain(s.of.text)))
		if !is { // it was heard otherwise at first, so nobody can tell what came after that
			return ""
		}
		return rest
	}
	return s.text
}
