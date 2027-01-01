package shell

import (
	"context"
	"fmt"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/watch"
)

const (
	// pauses is how long nobody touches the computer for them to have paused: then something may begin there
	// without taking it from under their hands. looks is how often that is looked at.
	pauses = 2 * time.Minute
	looks  = 5 * time.Second
	// stale is after how long the server takes a time for missed.
	stale = 24 * time.Hour
)

// atTime is their side of what begins here at a time (watch.Person).
type atTime struct{ *Shell }

var _ watch.Person = atTime{}

// Ready waits while the computer is locked, or no agent may use it. It begins at once where nobody is at it,
// and else they are asked. What they leave open, or put off, begins once they pause.
func (t atTime) Ready(ctx context.Context, is agents.Scheduled) (watch.Answer, error) {
	late := false // whether they put it off
	for time.Now().Round(0).Sub(is.Next) < stale {
		switch locked, since := t.o.Away(); {
		case locked, !t.lent():
		case since >= pauses:
			return watch.Begin, nil
		case !late:
			a, err := t.offers(ctx, is)
			switch {
			case ctx.Err() != nil:
				return watch.Skip, ctx.Err()
			case err != nil: // they paused, or left
				continue
			case a.Yes:
				return watch.Begin, nil
			case !a.Later:
				return watch.Skip, nil
			}
			late = true
		}
		select {
		case <-ctx.Done():
			return watch.Skip, ctx.Err()
		case <-time.After(looks):
		}
	}
	return watch.Lapsed, nil
}

// lent is whether agents may use this computer.
func (s *Shell) lent() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now.Linked != nil && s.now.May && s.now.Allowed
}

// offers asks them whether something shall begin now, until they paused or it is locked: then nobody is there
// to answer.
func (t atTime) offers(ctx context.Context, is agents.Scheduled) (act.Answer, error) {
	ctx, over := context.WithCancel(ctx)
	defer over()
	done, err := t.turns(ctx)
	if err != nil {
		return act.Answer{}, err
	}
	defer done()
	go func() {
		for ctx.Err() == nil {
			if locked, since := t.o.Away(); locked || since >= pauses || !t.lent() {
				over()
			}
			select {
			case <-ctx.Done():
			case <-time.After(looks):
			}
		}
	}()
	q := act.Question{Text: fmt.Sprintf("Time for “%s”", Clean(is.Name)), Yes: "Start now", Later: "When I pause", No: "Skip it"}
	as := asks(q)
	as.Small = t.named(fmt.Sprintf("%s does it on this computer. It waits as long as you use it.", orAgent(is.Agent)))
	return t.puts(ctx, as, q, nil)
}

func orAgent(name string) string {
	if name = Clean(name); name == "" {
		return "Your agent"
	}
	return name
}

// Lends is the leave to work this computer, for a run that they said nothing for (watch.Lender). No window goes along,
// as none is what this is about: the agent opens what it needs, and looks.
func (s *Shell) Lends(_ context.Context, of string) (c agents.Computer, began func(run string)) {
	on, _, _ := s.session()
	if on == nil {
		return c, func(string) {}
	}
	on.Unasked(of)
	return c, func(run string) { on.Began(of, run) }
}

// Began tells them that something began, or why it did not.
func (t atTime) Began(is agents.Scheduled, b agents.Begun, why error) {
	name := "“" + Clean(is.Name) + "”"
	switch {
	case why != nil:
		t.note(Entry{Title: name + " did not begin", Text: sentence(Clean(why.Error())) + "."})
	case b.Run == "":
		t.note(Entry{Title: name + " did not begin", Text: notBegun(b.Outcome)})
	default:
		t.note(Entry{Text: name + " began."})
	}
}

// notBegun is why the server began nothing, in words.
func notBegun(outcome string) string {
	switch outcome {
	case "skipped_cap":
		return "Your team’s agents have done as much as they may in an hour. It is tried again at its next time."
	case "skipped_target":
		return "Its agent is not there any more."
	case "skipped_maker":
		return "You may not start agents in this team any more."
	case "skipped_busy":
		return "Its agent was at work until its time was over."
	}
	return "Its time was over."
}
