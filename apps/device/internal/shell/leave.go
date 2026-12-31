package shell

import (
	"cmp"
	"context"
	"regexp"
	"slices"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// leave is what an agent may not do in the team without them, until that is answered,
// here or elsewhere.
type leave struct {
	id, run string
	end     context.CancelFunc
}

// wants asks them for leave. The lock is held.
func (s *Shell) wants(who, run string, is stream.ApprovalRequested) {
	ctx, end := context.WithCancel(context.Background())
	if !is.ExpiresAt.IsZero() {
		ctx, end = context.WithDeadline(context.Background(), is.ExpiresAt)
	}
	s.leaves = append(s.leaves, leave{is.ApprovalID, run, end})
	go func() {
		defer s.change(func() { s.over(func(l leave) bool { return l.id == is.ApprovalID }) })
		s.asksLeave(ctx, who, is)
	}()
}

func (s *Shell) asksLeave(ctx context.Context, who string, is stream.ApprovalRequested) {
	over, err := s.turns(ctx)
	if err != nil {
		return
	}
	q := act.Question{Text: cmp.Or(who, "An agent") + " asks: may I? " + Clean(is.Tool), Yes: "Yes", Holds: is.Summary}
	ask := asks(q)
	if Shortened(is.Summary) {
		ask.Small = ShortenedNote
	}
	a, err := s.puts(ctx, ask, q, nil)
	over()
	if on, team, _ := s.session(); err == nil && on != nil {
		// What it is allowed to do may go on here for long after nobody waits for this answer.
		s.wentWrong(team, on.Decide(team, is.ApprovalID, a.Yes, a.Said))
	}
}

// shortened is what the server writes where it says what a value is like, and not what
// it is.
var shortened = regexp.MustCompile(`…|\b\d+ characters\b|\{\d+ fields?\}|\[\d+ items?\]|, not an object\b`)

// Shortened is whether some of what an agent asks leave for is left out. ShortenedNote
// tells them so.
func Shortened(summary string) bool { return shortened.MatchString(summary) }

const ShortenedNote = "Some of it is shortened. All of it is on the dashboard."

// over is that nobody waits for some of what they were asked leave for. The lock is held.
func (s *Shell) over(which func(leave) bool) {
	s.leaves = slices.DeleteFunc(s.leaves, func(l leave) bool {
		if which(l) {
			l.end()
			return true
		}
		return false
	})
}
