// Package watch keeps the time of what is to be done on this computer. When it comes it says so to the
// server, which begins the work. It knows no system, and what the times are is the server's to say.
package watch

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// Brain is the team's server.
type Brain interface {
	Schedules(ctx context.Context) ([]agents.Scheduled, error)
	ItIsTime(ctx context.Context, id string, d agents.Due) (agents.Begun, error)
}

// Person is whose computer it is.
type Person interface {
	// Knows is told of all that is to begin here, also of what is paused, as it is read.
	Knows(all []agents.Scheduled)
	// Ready waits until something may begin, and tells whether it shall. They are asked where they use the
	// computer just then. It is an error once ctx ends.
	Ready(ctx context.Context, s agents.Scheduled) (begin bool, err error)
	// Window is the leave to work this computer, with what is in front.
	Window(ctx context.Context) agents.Computer
	// Began is told what came of one, or why the server refused it for good.
	Began(s agents.Scheduled, b agents.Begun, why error)
}

const (
	// ticks is how often it looks at the clock on the wall: a timer stands still while a computer sleeps.
	ticks = 10 * time.Second
	// reads is how often it asks for the list, where nothing told it to (Changed), and again how long after it
	// was not answered.
	reads = 5 * time.Minute
	again = time.Minute
)

// Times begins what is to begin on this computer, one after the other.
type Times struct {
	brain   Brain
	who     Person
	changed chan struct{}
	wall    func() time.Time
}

// New keeps the time for a person at their computer.
func New(b Brain, who Person) *Times {
	return &Times{brain: b, who: who, changed: make(chan struct{}, 1), wall: func() time.Time { return time.Now().Round(0) }}
}

// Changed is that there may be another list, as an agent was at work.
func (t *Times) Changed() {
	select {
	case t.changed <- struct{}{}:
	default: // it is to be read already
	}
}

// Run goes on until ctx ends, or this computer is signed out.
func (t *Times) Run(ctx context.Context) error {
	var list []agents.Scheduled
	var read time.Time // when the list is to be asked for
	for ctx.Err() == nil {
		if !t.wall().Before(read) {
			now, err := t.brain.Schedules(ctx)
			if out := new(agents.SignedOutError); errors.As(err, &out) {
				return err
			}
			if read = t.wall().Add(again); err == nil {
				t.who.Knows(slices.Clone(now))
				list, read = slices.DeleteFunc(now, func(s agents.Scheduled) bool { return s.Paused || s.Next.IsZero() }), t.wall().Add(reads)
			}
		}
		if len(list) > 0 && !list[0].Next.After(t.wall()) {
			if err := t.begins(ctx, list[0]); err != nil {
				return err
			}
			list, read = nil, time.Time{} // it has another time now, or none
			continue
		}
		select {
		case <-ctx.Done():
		case <-t.changed:
			read = time.Time{}
		case <-time.After(ticks):
		}
	}
	return ctx.Err()
}

// begins has one begin, or leaves it out as they say. They are asked once, however often the server has to be.
func (t *Times) begins(ctx context.Context, s agents.Scheduled) error {
	begin, err := t.who.Ready(ctx, s)
	if err != nil {
		return err
	}
	for {
		d := agents.Due{For: s.Next, Skip: !begin}
		if begin {
			window := t.who.Window(ctx)
			d.Computer = &window
		}
		got, err := t.brain.ItIsTime(ctx, s.ID, d)
		no, out := new(agents.RefusedError), new(agents.SignedOutError)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.As(err, &out):
			return err
		case err == nil:
			if begin {
				t.who.Began(s, got, nil)
			}
			return nil
		case errors.As(err, &no) && (no.Status == http.StatusNotFound || no.Status == http.StatusConflict):
			return t.rests(ctx) // it was changed, or the clocks differ: the list tells, and they are not asked at once again
		case errors.As(err, &no) && no.Status/100 == 4:
			t.who.Began(s, agents.Begun{}, err)
			return t.rests(ctx)
		}
		if err := t.rests(ctx); err != nil { // its agent is at work, or the server is away
			return err
		}
	}
}

func (t *Times) rests(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(again):
		return nil
	}
}
