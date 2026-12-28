package providers

import (
	"context"
	"maps"
	"slices"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
)

// File is a model that they got for a job, by its name (Choice.Model).
func (c Chosen) File(job Job, name string) (hub.File, bool) {
	i := slices.IndexFunc(c.Got[job], func(f hub.File) bool { return f.ID() == name })
	if i < 0 {
		return hub.File{}, false
	}
	return c.Got[job][i], true
}

// Files are all the models that they got.
func (c Chosen) Files() (all []hub.File) {
	for _, job := range Jobs {
		all = append(all, c.Got[job]...)
	}
	return all
}

// Gets is the same with another model for a job, or without one they had.
func (c Chosen) Gets(job Job, f hub.File, yes bool) Chosen {
	got := slices.DeleteFunc(slices.Clone(c.Got[job]), func(had hub.File) bool { return had.ID() == f.ID() })
	if yes {
		got = append(got, f)
	}
	if c.Got = maps.Clone(c.Got); c.Got == nil {
		c.Got = map[Job][]hub.File{}
	}
	c.Got[job] = got
	return c
}

// Changed is closed once they choose something else.
func (s *Set) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

// here is by which model this computer does a job, and whether it is to: by the one that
// comes with this app where they chose somebody else, as that one steps in. The lock is held.
func (s *Set) here(job Job) (model string, wanted bool) {
	by := s.chosen.Of(job)
	if by.By == Here {
		return by.Model, true
	}
	return "", by.By != Rules
}

// While runs the model of this computer that does a job (here), until ctx ends. Once they
// choose another it is run anew, and none is while the rules decide alone. What run says as it
// ends by itself comes back.
func (s *Set) While(ctx context.Context, job Job, run func(ctx context.Context, model string) error) error {
	state := func() (model string, wanted bool, changed <-chan struct{}) {
		s.mu.Lock()
		defer s.mu.Unlock()
		model, wanted = s.here(job)
		return model, wanted, s.changed
	}
	for ctx.Err() == nil {
		model, wanted, changed := state()
		on, off := context.WithCancel(ctx)
		over := make(chan struct{})
		go func() {
			defer close(over)
			defer off()
			for same := true; same; {
				select {
				case <-changed:
					var now string
					var still bool
					now, still, changed = state()
					same = now == model && still == wanted
				case <-on.Done():
					return
				}
			}
		}()
		if !wanted {
			<-over
			continue
		}
		err := run(on, model)
		stopped := on.Err() != nil
		if off(); !stopped {
			return err
		}
	}
	return nil
}
