package main

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// screen writes what is heard of a chat as it comes: who speaks, once, and what
// they say beneath and beside it. What an agent writes for another is not
// written: that one says what comes of it.
type screen struct {
	t terminal
	// said is what each run has said of late, which its end would only repeat.
	said map[string]string
	// at is the message that is being written; none between two. in is how far
	// its lines are set in, to stand beside the name.
	at, in string
	// asks is a request that waits for the person's yes, who the agent that made
	// it, and last the number of the last thing heard.
	asks *stream.ApprovalRequested
	who  string
	last int64
}

// hear writes a chat until it ends, and puts to the person what an agent may not
// do without them.
func (t terminal) hear(ctx context.Context, l keys.Link, c *agents.Client, heard agents.Heard) error {
	for heard != nil {
		s := &screen{t: t, said: map[string]string{}}
		var failed error
		for e, err := range heard {
			if err != nil {
				failed = err
				break
			}
			s.show(e)
			if s.asks != nil && over(e.Event) {
				break // it waits for them, so that is next
			}
		}
		s.close()
		if failed != nil {
			return ended(l, failed)
		}
		heard = nil
		if s.asks != nil {
			yes, answered := t.leave(s.who, *s.asks)
			if !answered {
				return nil
			}
			heard = c.Decide(ctx, s.asks.ApprovalID, s.last, yes, "")
		}
	}
	return nil
}

// over is whether a run stops at this for the person's yes.
func over(e stream.Event) bool {
	w, ok := e.(stream.RunWaiting)
	return ok && w.Reason == "approval"
}

func (s *screen) show(e agents.Event) {
	s.last = e.Seq
	switch is := e.Event.(type) {
	case stream.TextMessageChunk:
		if !e.Part {
			s.write(e.RunID, is.MessageID, e.Agent, is.Delta)
		}
	case stream.RunFinished:
		if !e.Part {
			s.finished(e.RunID, e.Agent, is)
		}
	case stream.Said:
		s.line(is.Agent, is.Text)
	case stream.Asked:
		s.line(is.Agent, is.Question)
	case stream.ApprovalRequested:
		s.asks, s.who = &is, e.Agent
	case stream.ApprovalDecided:
		s.asks = nil
	case stream.FileSent:
		s.line(e.Agent, "Here is "+is.File.Filename+": open it on the dashboard. "+is.Caption)
	case stream.Custom:
		if is.Name != agents.Delivered {
			return
		}
		for _, to := range agents.To(is) {
			if to.Unanswered != "" {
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
		s.line(who, "could not finish: "+e.Error)
	case strings.TrimSpace(s.said[run]) != strings.TrimSpace(e.Output):
		s.line(who, e.Output)
	}
}

// write adds to the message that is being written, or begins it.
func (s *screen) write(run, message, who, text string) {
	if s.at != message {
		s.close()
		s.name(who)
		s.at, s.said[run] = message, ""
	}
	s.said[run] += text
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

// tame leaves out what a terminal would act on: an agent's words may hold what
// someone else wrote.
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

// leave asks the person whether an agent may do something. answered is false
// where they cannot be asked here, or say nothing that is a yes or a no.
func (t terminal) leave(who string, a stream.ApprovalRequested) (yes, answered bool) {
	in := t.name(who)
	fmt.Fprintln(t.out, "May I? "+clean(a.Tool+": "+a.Summary))
	if !t.asks {
		fmt.Fprintln(t.out, in+"It waits for a yes on the dashboard.")
		return false, false
	}
	fmt.Fprint(t.out, in+"yes or no: ")
	line, _ := t.in.ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, true
	case "n", "no":
		return false, true
	}
	fmt.Fprintln(t.out, in+"Not answered. It waits, here or on the dashboard.")
	return false, false
}
