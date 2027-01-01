// Package watch is what this computer does without a word of theirs: it keeps the time of what is to begin here
// (Times), and looks for what they wait for in a window or a folder (Looks). It says so to the server, which has
// both lists and begins the work. It knows no system.
package watch

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// Brain is the team's server.
type Brain interface {
	Schedules(ctx context.Context) ([]agents.Scheduled, error)
	ItIsTime(ctx context.Context, id string, d agents.Due) (agents.Begun, error)
}

// Lender lends this computer to work that they said nothing for. began is to be told which run that is, or none
// where nothing began. It is not told where nobody knows, as where the connection broke. of is what the work is
// of, and lent again for the same it is the same work.
type Lender interface {
	Lends(ctx context.Context, of string) (c agents.Computer, began func(run string))
}

// Person is whose computer it is.
type Person interface {
	Lender
	// Knows is told of all that is to begin here, also of what is paused, as it is read.
	Knows(all []agents.Scheduled)
	// Ready waits until something may begin, and tells whether it shall. They are asked where they use the
	// computer just then. It is an error once ctx ends. Several may wait at a time.
	Ready(ctx context.Context, s agents.Scheduled) (Answer, error)
	// Began is told what came of one, or why the server refused it for good.
	Began(s agents.Scheduled, b agents.Begun, why error)
}

// Answer is what comes of one whose time has come.
type Answer int

const (
	Skip   Answer = iota // they do not want it this time
	Begin                // it shall begin
	Lapsed               // its time is over, and nobody said no
)

const (
	// ticks is how often it looks at the clock on the wall: a timer stands still while a computer sleeps.
	ticks = 10 * time.Second
	// reads is how often it asks for the list, where nothing told it to (Changed), and again how long after it
	// was not answered.
	reads = 5 * time.Minute
	again = time.Minute
)

// Times begins what is to begin on this computer. One does not wait for another.
type Times struct {
	brain   Brain
	who     Person
	changed chan struct{}
	wall    func() time.Time
}

// waiting is one whose time has come, and leave that it is not to begin any more.
type waiting struct {
	next  time.Time
	leave context.CancelFunc
}

// came is what came of one.
type came struct {
	id     string
	lapsed bool
	err    error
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
	ctx, stop := context.WithCancel(ctx)
	var all sync.WaitGroup
	defer all.Wait()
	defer stop()
	var list []agents.Scheduled
	var read time.Time // when the list is to be asked for
	on, lapsed, over := map[string]waiting{}, map[string]time.Time{}, make(chan came)
	for ctx.Err() == nil {
		if !t.wall().Before(read) {
			now, err := t.brain.Schedules(ctx)
			if out := new(agents.SignedOutError); errors.As(err, &out) {
				return err
			}
			if read = t.wall().Add(again); err == nil {
				t.who.Knows(slices.Clone(now))
				list, read = slices.DeleteFunc(now, func(s agents.Scheduled) bool { return s.Paused || s.Next.IsZero() }), t.wall().Add(reads)
				for id, w := range on { // it was switched off, or has another time
					if !slices.ContainsFunc(list, func(s agents.Scheduled) bool { return s.ID == id && s.Next.Equal(w.next) }) {
						w.leave()
					}
				}
			}
		}
		for _, s := range list {
			if _, waits := on[s.ID]; waits || s.Next.After(t.wall()) || lapsed[s.ID].Equal(s.Next) {
				continue
			}
			left, leave := context.WithCancel(ctx)
			on[s.ID] = waiting{s.Next, leave}
			all.Go(func() {
				defer leave()
				gone, err := t.begins(ctx, left, s)
				select {
				case over <- came{s.ID, gone, err}:
				case <-ctx.Done():
				}
			})
		}
		select {
		case <-ctx.Done():
		case c := <-over:
			if c.err != nil {
				return c.err
			}
			if c.lapsed {
				lapsed[c.id] = on[c.id].next
			}
			delete(on, c.id)
			list, read = slices.DeleteFunc(list, func(s agents.Scheduled) bool { return s.ID == c.id }), time.Time{} // it has another time now, or none
		case <-t.changed:
			read = time.Time{}
		case <-time.After(ticks):
		}
	}
	return ctx.Err()
}

// begins has one begin, or leaves it out as they say, until left ends. They are asked once, however often the
// server has to be.
func (t *Times) begins(ctx, left context.Context, s agents.Scheduled) (lapsed bool, err error) {
	is, err := t.who.Ready(left, s)
	if err != nil {
		return false, ctx.Err()
	}
	if is == Lapsed { // the server knows that by itself, and nobody skipped it
		t.who.Began(s, agents.Begun{}, nil)
		return true, nil
	}
	for left.Err() == nil {
		d, began := agents.Due{For: s.Next, Skip: is == Skip}, func(string) {}
		if is == Begin {
			c, did := t.who.Lends(ctx, "the schedule "+s.ID)
			d.Computer, began = &c, did
		}
		got, err := t.brain.ItIsTime(ctx, s.ID, d)
		no, out := new(agents.RefusedError), new(agents.SignedOutError)
		if err == nil || errors.As(err, &no) {
			began(got.Run)
		}
		switch {
		case ctx.Err() != nil:
			return false, ctx.Err()
		case errors.As(err, &out):
			return false, err
		case err == nil:
			if is == Begin {
				t.who.Began(s, got, nil)
			}
			return false, nil
		case errors.As(err, &no) && (no.Status == http.StatusNotFound || no.Status == http.StatusConflict):
			rests(left) // it was changed, or the clocks differ: the list tells, and they are not asked at once again
			return false, ctx.Err()
		case errors.As(err, &no) && no.Status/100 == 4:
			t.who.Began(s, agents.Begun{}, err)
			rests(left)
			return false, ctx.Err()
		}
		rests(left) // its agent is at work, or the server is away
	}
	return false, ctx.Err()
}

func rests(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(again):
	}
}
