package session

// stop is that they stopped everything at this computer. From then on a run may ask
// for something here only where it goes by something new: what they said or decided
// since is with it, it began after that was with someone, or it does a part for one
// that may. None is that every run may.
type stop struct {
	anew    bool              // whether something they said since is with someone
	runs    map[string]string // that go by something new, each with the one it does a part for, or none
	decided map[string]bool   // the requests they answered here since
}

func newStop() *stop { return &stop{runs: map[string]string{}, decided: map[string]bool{}} }

// begins is that a run began, as a part of another or by itself.
func (s *stop) begins(run, of string) {
	if s != nil && (of != "" || s.anew) {
		s.runs[run] = of
	}
}

// reaches is that something new is with a run.
func (s *stop) reaches(run string) {
	if s != nil {
		s.runs[run] = ""
	}
}

// decides is that they answer a request here.
func (s *stop) decides(request string) {
	if s != nil {
		s.decided[request] = true
	}
}

// holds is whether a run still goes by something from before.
func (s *stop) holds(run string) bool {
	if s == nil {
		return false
	}
	for range len(s.runs) + 1 { // however they are parts of each other
		of, may := s.runs[run]
		if !may || of == "" {
			return !may
		}
		run = of
	}
	return true
}
