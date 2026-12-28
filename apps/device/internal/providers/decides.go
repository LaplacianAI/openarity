package providers

import (
	"context"
	"errors"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

var errNobody = errors.New("the rules decide alone")

// Model is whoever makes the small decisions now.
func (s *Set) Model() understand.Model { return model{s} }

type model struct{ *Set }

func (m model) now() (f *far[understand.Model], here bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.decides, m.chosen.Decides.By != Rules
}

// There is whether it can be asked at once.
func (m model) There() bool {
	f, here := m.now()
	return f != nil || here && is(m.own.Model)
}

// Ask asks whoever it is. The one here is asked as well where one that is somewhere else
// takes a third of the time there is, and the first answer counts: whoever asks waits for
// little.
func (m model) Ask(ctx context.Context, state understand.Facts, q understand.Question) (map[string]float64, error) {
	f, here := m.now()
	here = here && is(m.own.Model)
	if f == nil && !here {
		return nil, errNobody
	}
	ctx, over := context.WithCancel(ctx)
	defer over()
	type answer struct {
		likely map[string]float64
		err    error
		away   bool
	}
	all, asked := make(chan answer, 2), 0
	asks := func(by understand.Model, away bool) {
		asked++
		go func() {
			began := time.Now()
			likely, err := by.Ask(ctx, state, q)
			if err == nil && ctx.Err() == nil {
				m.done(Decides, began)
			}
			all <- answer{likely, err, away}
		}()
	}
	var late <-chan time.Time
	if f == nil {
		asks(m.own.Model, false)
	} else {
		asks(f.by, true)
		wait := stepsIn
		if until, is := ctx.Deadline(); is {
			wait = min(wait, time.Until(until)/3)
		}
		late = time.After(wait)
	}
	stepped := f == nil
	stepsIn := func() {
		if !stepped && here {
			asks(m.own.Model, false)
		}
		stepped = true
	}
	for {
		select {
		case a := <-all:
			if a.away && ctx.Err() == nil {
				worked(m.Set, f, a.err)
			}
			if a.err == nil {
				return a.likely, nil
			}
			stepsIn()
			if asked--; asked == 0 {
				return nil, a.err
			}
		case <-late:
			stepsIn()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// While runs the model on this computer until ctx ends, but for while the rules decide
// alone. What run says as it ends by itself comes back.
func (s *Set) While(ctx context.Context, run func(context.Context) error) error {
	state := func() (alone bool, changed <-chan struct{}) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.chosen.Decides.By == Rules, s.changed
	}
	for ctx.Err() == nil {
		alone, changed := state()
		if alone {
			select {
			case <-changed:
			case <-ctx.Done():
			}
			continue
		}
		on, off := context.WithCancel(ctx)
		go func() {
			for alone := false; !alone; {
				select {
				case <-changed:
					alone, changed = state()
				case <-on.Done():
					return
				}
			}
			off()
		}()
		err := run(on)
		stopped := on.Err() != nil
		if off(); !stopped {
			return err
		}
	}
	return nil
}
