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

// Here is the model on this computer alone, for what may not leave it. Whoever else
// was chosen is never asked, and with the rules chosen nobody is.
func (s *Set) Here() understand.Model { return here{s} }

type here struct{ *Set }

// There is whether it can be asked at once.
func (h here) There() bool {
	_, may := model(h).now()
	return may && is(h.own.Model)
}

// Ask asks the one on this computer.
func (h here) Ask(ctx context.Context, state understand.Facts, q understand.Question) (map[string]float64, error) {
	if !h.There() {
		return nil, errNobody
	}
	return h.own.Model.Ask(ctx, state, q)
}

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
// little. A question with a picture goes to the chosen one alone: whether it sees was tried on
// it, and another one's answer tells nothing of that.
func (m model) Ask(ctx context.Context, state understand.Facts, q understand.Question) (map[string]float64, error) {
	chosen, here := m.now()
	sees := len(q.Pictures) > 0
	here = here && is(m.own.Model) && (!sees || chosen == nil)
	f, waits := chosen, ctx
	if f != nil && !sees && failed(m.Set, f, func() { _, _ = m.far(waits, chosen, state, q) }) {
		f = nil
	}
	if f == nil && !here {
		return nil, errNobody
	}
	ctx, over := context.WithCancel(ctx)
	defer over()
	type answer struct {
		likely map[string]float64
		err    error
	}
	all, asked := make(chan answer, 2), 0
	asks := func(f *far[understand.Model]) {
		asked++
		go func() {
			began := time.Now()
			var a answer
			if f != nil {
				a.likely, a.err = m.far(ctx, f, state, q)
			} else {
				a.likely, a.err = m.own.Model.Ask(ctx, state, q)
			}
			if a.err == nil && ctx.Err() == nil {
				m.done(Decides, began)
			}
			all <- a
		}()
	}
	var late <-chan time.Time
	asks(f)
	if f != nil {
		wait := farMost
		if until, is := ctx.Deadline(); is {
			wait = min(wait, time.Until(until)/3)
		}
		late = time.After(wait)
	}
	stepped := f == nil
	stepsIn := func() {
		if !stepped && here {
			asks(nil)
		}
		stepped = true
	}
	for {
		select {
		case a := <-all:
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

// far asks one that is somewhere else, and notes whether it works. That goes on once whoever
// asks waits no longer: one that is only slower than they are has not failed.
func (m model) far(ctx context.Context, f *far[understand.Model], state understand.Facts, q understand.Question) (map[string]float64, error) {
	if !m.once {
		ctx = context.WithoutCancel(ctx)
	}
	ctx, over := m.farFor(ctx)
	defer over()
	likely, err := f.by.Ask(ctx, state, q)
	worked(m.Set, f, err)
	return likely, err
}
