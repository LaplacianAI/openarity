package session

import (
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// Some work begins here that they said nothing for: at a time, or as something is there that they wait for. What
// of it needs a yes is always asked, whatever they let agents do by themselves, as they may be away. That holds
// until such a run is over, whatever they say meanwhile: they may speak of something else.
//
// The chat does not say who handed work to whom. So while such a run goes on, each that begins is in doubt as
// well, unless it began with their words, and so is one that reads what they did not say here. Of what was at work
// before this computer listened nobody knows, so it is in doubt too.

// doubts are the runs that they may have said nothing for.
type doubts struct {
	runs   map[string]bool // that go on
	theirs map[string]bool // that go on, and began with their words
	comes  map[string]bool // what one begins of now, and it is not known yet which it is
	met    map[string]bool // those that began since
	told   bool            // whether it was told what was at work as it began to listen
}

func newDoubts() *doubts {
	return &doubts{runs: map[string]bool{}, theirs: map[string]bool{}, comes: map[string]bool{}, met: map[string]bool{}}
}

func (d *doubts) is(run string) {
	d.runs[run] = true
	delete(d.theirs, run)
}

// begins is that a run begins.
func (d *doubts) begins(run string) {
	if len(d.comes) > 0 {
		d.met[run] = true
	}
	if (len(d.comes) > 0 || len(d.runs) > 0) && !d.theirs[run] {
		d.runs[run] = true
	}
}

// began is that a run began with their words.
func (d *doubts) began(run string) {
	d.theirs[run] = true
	delete(d.runs, run)
}

func (d *doubts) over(run string) {
	delete(d.runs, run)
	delete(d.theirs, run)
}

// Unasked is that the server is told now to begin work here that they said nothing for, and what that is of. Began
// tells which run it is, and where that is never known each that begins is taken for it.
func (s *Session) Unasked(of string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.doubts.comes[of] = true
}

// Began is which run began of that, or with none that nothing did.
func (s *Session) Began(of, run string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.doubts
	if run != "" && !d.met[run] { // else it is known, and may be over by now
		d.is(run)
	}
	if delete(d.comes, of); len(d.comes) == 0 {
		clear(d.met)
	}
}

// unasked is whether they may have said nothing for a run.
func (s *Session) unasked(run string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.doubts.runs[run]
}

// wasAtWork takes what was at work before this computer listened. The lock is held.
func (s *Session) wasAtWork(e agents.Event) {
	if is, ok := e.Event.(stream.Custom); !ok || is.Name != agents.AtWork || s.doubts.told {
		return
	}
	s.doubts.told = true
	for _, run := range agents.AtWorkIn(e) {
		if _, began := s.order.as[run]; !began && !s.doubts.theirs[run] {
			s.doubts.is(run)
		}
	}
}

// readsOf is that a run reads messages. One that they did not say here came from another run, which may be one that
// they said nothing for. The lock is held.
func (s *Session) readsOf(run string, messages []string) {
	if len(s.doubts.runs) == 0 {
		return
	}
	for _, m := range messages {
		if _, here := s.order.said[m]; !here {
			s.doubts.is(run)
		}
	}
}
