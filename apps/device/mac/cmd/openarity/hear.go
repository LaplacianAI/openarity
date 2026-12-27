package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// screen writes what is heard of a chat as it comes: who speaks, once, and what
// they say beneath and beside it. What an agent writes for another is not
// written: that one says what comes of it.
type screen struct {
	t terminal
	c *agents.Client
	// said is the last message of each run, as far as it was heard: the run's
	// end would only repeat it.
	said map[string]message
	// at is the message that is being written; none between two. in is how far
	// its lines are set in, to stand beside the name.
	at, in string
	// asks are the requests that wait for the person's yes, the oldest first.
	asks []request
	last int64 // the number of the last thing heard; stream.Start is none
	// short is that something they asked for is not done: an agent failed, or
	// waits for a yes they did not give, or may not.
	short bool
}

type message struct{ id, text string }

// request is what an agent may not do without the person, and which agent, in
// which run.
type request struct {
	who, run string
	stream.ApprovalRequested
}

func (t terminal) screen(c *agents.Client) *screen {
	s := &screen{t: t, c: c, said: map[string]message{}, last: stream.Start}
	c.Lost = s.lost
	return s
}

// follow writes what comes in a chat to its end. Where an agent waits for the
// person's yes it is put to them, and the chat goes on from there; a request
// that still waits at the end is put to them too, as nobody else asks it here.
// open gives the chat after an event.
func (s *screen) follow(ctx context.Context, open func(after int64) agents.Heard) error {
	for {
		over, err := s.hear(open(s.last))
		if err != nil {
			return err
		}
		for len(s.asks) > 0 {
			a := s.asks[0]
			s.asks = s.asks[1:]
			if err := s.put(ctx, a); err != nil {
				return err
			}
		}
		if over {
			return nil
		}
	}
}

// put asks the person about one request, and writes what comes of their answer.
// One whose time is over, as while this Mac was asleep, is only told of. What
// became of it the dashboard knows: they may have answered there in time.
func (s *screen) put(ctx context.Context, a request) error {
	if !a.ExpiresAt.IsZero() && time.Now().After(a.ExpiresAt) {
		s.line(a.who, "asked for a yes to "+clean(a.Tool)+". The time to answer is over: what became of it is on the dashboard.")
		s.short = true
		return nil
	}
	yes, answered := s.t.leave(ctx, a)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !answered {
		s.short = true
		return nil
	}
	err := s.follow(ctx, func(after int64) agents.Heard { return s.c.Decide(ctx, a.ApprovalID, after, yes, "") })
	if no := new(agents.RefusedError); errors.As(err, &no) && no.Status/100 == 4 {
		s.line(a.who, no.Why) // it was answered elsewhere, or is not theirs to answer
		s.short = true
		return nil
	}
	return err
}

// hear writes what comes until the chat is over, or an agent stands still for
// the person's yes.
func (s *screen) hear(heard agents.Heard) (over bool, err error) {
	defer s.close()
	for e, err := range heard {
		if err != nil {
			return false, err
		}
		s.show(e)
		if s.waits(e) {
			return false, nil
		}
	}
	return true, nil
}

// waits is whether an event says that an agent stands still for a yes that is
// not given yet. One in the background says so in the name of the agent it
// works for, which goes on.
func (s *screen) waits(e agents.Event) bool {
	switch is := e.Event.(type) {
	case stream.RunWaiting:
		return is.Reason == "approval" && len(s.asks) > 0
	case stream.Custom:
		return is.Name == "approval_prompted" && len(s.asks) > 0
	}
	return false
}

func (s *screen) show(e agents.Event) {
	s.last = max(s.last, e.Seq)
	switch is := e.Event.(type) {
	case stream.TextMessageChunk:
		if e.Whole == e.RunID {
			s.write(e.RunID, is.MessageID, e.Agent, is.Delta)
		}
	case stream.RunFinished:
		// Nobody waits any more for what a run asked that is over, as one that
		// was stopped.
		s.asks = slices.DeleteFunc(s.asks, func(a request) bool { return a.run == e.RunID })
		if e.Whole == e.RunID {
			s.finished(e.RunID, e.Agent, is)
		}
	case stream.Said:
		s.line(is.Agent, is.Text)
	case stream.Asked:
		s.line(is.Agent, is.Question)
	case stream.ApprovalRequested:
		s.asks = append(s.asks, request{e.Agent, e.RunID, is})
	case stream.ApprovalDecided:
		s.asks = slices.DeleteFunc(s.asks, func(a request) bool { return a.ApprovalID == is.ApprovalID })
	case stream.FileSent:
		s.line(e.Agent, "Here is "+is.File.Filename+": open it on the dashboard. "+is.Caption)
	case stream.Custom:
		if is.Name != agents.Delivered {
			return
		}
		for _, to := range agents.ReachOf(is).To {
			if to.Unanswered != "" {
				s.short = true
				s.line(to.Agent, "does not answer: "+to.Unanswered)
			}
		}
	}
}

// finished says how a run ended, where what it wrote does not.
func (s *screen) finished(run, who string, e stream.RunFinished) {
	switch {
	case e.Status == stream.StatusCancelled:
		s.line(who, "stopped.")
	case e.Status == stream.StatusFailed:
		s.short = true
		s.line(who, "could not finish: "+e.Error)
	case strings.TrimSpace(s.said[run].text) != strings.TrimSpace(e.Output):
		s.line(who, e.Output)
	}
}

// write adds to a message, or begins it. One that others spoke into goes on
// under its name.
func (s *screen) write(run, id, who, text string) {
	m := s.said[run]
	if m.id != id {
		m = message{id: id}
	}
	if m.text == "" { // some begin with a blank, or say nothing else before they work
		if text = strings.TrimLeftFunc(text, unicode.IsSpace); text == "" {
			return
		}
	}
	if s.at != id {
		s.close()
		s.name(who)
		s.at = id
	}
	m.text += text
	s.said[run] = m
	fmt.Fprint(s.t.out, beside(text, s.in))
}

// line says one whole thing.
func (s *screen) line(who, text string) {
	if text = strings.TrimSpace(text); text == "" {
		return
	}
	s.close()
	s.name(who)
	fmt.Fprintln(s.t.out, beside(text, s.in))
}

func (s *screen) name(who string) { s.in = s.t.name(who) }

// name writes who speaks, and gives how far what they say is set in beneath
// its first line.
func (t terminal) name(who string) string {
	who = cmp.Or(clean(who), "An agent")
	fmt.Fprint(t.out, who, "  ")
	return strings.Repeat(" ", utf8.RuneCountInString(who)+2)
}

// close ends the message that is being written.
func (s *screen) close() {
	if s.at != "" {
		fmt.Fprintln(s.t.out)
		s.at = ""
	}
}

// beside is a text beside the name of who says it, each line set in as far.
func beside(text, in string) string { return strings.ReplaceAll(tame(text), "\n", "\n"+in) }

// tame leaves out what a terminal would act on: an agent's words, and a
// server's, may hold what someone else wrote.
func tame(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) && !unicode.Is(unicode.Bidi_Control, r) {
			return r
		}
		return -1
	}, s)
}

// clean is a name on one line.
func clean(s string) string { return strings.Join(strings.Fields(tame(s)), " ") }

// shortened is what the server writes where it says what a value is like, and
// not what it is.
var shortened = regexp.MustCompile(`…|\b\d+ characters\b|\{\d+ fields?\}|\[\d+ items?\]|, not an object\b`)

// leave asks the person whether an agent may do something. answered is false
// where they cannot be asked here, or say nothing that is a yes or a no.
//
// Each part of it has a line of its own, and is set in further than anything
// this command says: a value can hold what looks like another part, or like the
// question.
func (t terminal) leave(ctx context.Context, a request) (yes, answered bool) {
	in := t.name(a.who)
	fmt.Fprintln(t.out, "May I? "+clean(a.Tool))
	for part := range strings.Lines(a.Summary) {
		if part = clean(part); part != "" {
			fmt.Fprintln(t.out, in+"  "+part)
		}
	}
	if shortened.MatchString(a.Summary) {
		fmt.Fprintln(t.out, in+"Some of it is shortened. All of it is on the dashboard.")
	}
	if t.typed == nil {
		fmt.Fprintln(t.out, in+"It waits for a yes on the dashboard.")
		return false, false
	}
	t.typed.forget()
	fmt.Fprint(t.out, in+"yes or no: ")
	line, ok := t.typed.next(ctx)
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, true
	case "n", "no":
		return false, true
	}
	if !ok {
		fmt.Fprintln(t.out) // they ended the line in no other way
	}
	if ctx.Err() == nil {
		fmt.Fprintln(t.out, in+"Not answered. It waits on the dashboard.")
	}
	return false, false
}
