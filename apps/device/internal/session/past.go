package session

import "context"

// Past tells what was on their screen before, where they speak of that.
type Past interface {
	// Of is what it was, in words, and how it looked, as a JPEG, or that they speak of none.
	Of(ctx context.Context, said string) (what string, picture []byte, is bool)
}

// Remembers has what they say about the last while go along with a picture of it.
func (s *Session) Remembers(p Past) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.past = p
}

// remembers adds that picture, if they speak of one: it is what they mean then, and not the window
// as it is now, which is told in words still.
func (s *Session) remembers(ctx context.Context, w *words, window string, picture []byte) (string, []byte) {
	s.mu.Lock()
	past := s.past
	s.mu.Unlock()
	if past == nil || w.ours || !w.first && w.on == nil {
		return window, picture
	}
	what, was, is := past.Of(ctx, w.theirs)
	if !is {
		return window, picture
	}
	w.saw = nil // nothing is there to click any more
	return "(They speak of what was on their screen before. The picture is of that: " + what + ". It is not there now, so do not point in it.)\n" + window, was
}
