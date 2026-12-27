package whatsapp

import "sync"

// sentMemory is how many message ids sentIDs keeps across every number in
// the process: far more than echo in the moments a send takes.
const sentMemory = 4096

// sentIDs is the messages named to send, by number, oldest let go first.
// The zero value is ready to use.
type sentIDs struct {
	mu  sync.Mutex
	ids map[string]struct{}
	fif []string
}

func (s *sentIDs) add(number, id string) {
	k := number + "/" + id
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ids == nil {
		s.ids = map[string]struct{}{}
	}
	if _, ok := s.ids[k]; ok {
		return
	}
	s.ids[k] = struct{}{}
	s.fif = append(s.fif, k)
	if len(s.fif) > sentMemory {
		delete(s.ids, s.fif[0])
		s.fif = s.fif[1:]
	}
}

func (s *sentIDs) has(number, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.ids[number+"/"+id]
	return ok
}
