package session

import (
	"bytes"
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
)

// While an agent thinks, a window pops up. It is told at once, with a picture, and goes on by it:
// but only if that matters, if it did not do that itself, and not again and again.
func TestAnAgentIsToldWhatIsNew(t *testing.T) {
	t.Parallel()
	is := Stir{App: "Board", Title: "Error", Screen: "the disk is full", Picture: []byte("a picture")}
	for name, c := range map[string]struct {
		after   time.Duration // since its last step
		matters bool
		takes   time.Duration // for that to be known
		before  func(s *Session)
		told    bool
		asked   int
	}{
		"it matters":                 {after: 3 * time.Second, matters: true, told: true, asked: 1},
		"it does not":                {after: 3 * time.Second, asked: 1},
		"it did that itself":         {after: time.Second, matters: true},
		"it is over by then":         {after: 3 * time.Second, matters: true, takes: 20 * time.Second, asked: 1},
		"it was told a moment ago":   {after: 3 * time.Second, matters: true, before: func(s *Session) { s.stirred = time.Now() }},
		"agents may use nothing":     {after: 3 * time.Second, matters: true, before: func(s *Session) { s.leave = false }},
		"two agents work here":       {after: 3 * time.Second, matters: true, before: func(s *Session) { s.jobs["other"] = &job{s: s, run: "other", bot: "b"} }},
		"another one is only thanks": {after: 3 * time.Second, matters: true, before: func(s *Session) { s.jobs["other"] = &job{s: s, run: "other", bot: "b", last: true} }, told: true, asked: 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			on := pretend.New(board("Board", "one"))
			b := newBrain(func(r *run) {
				r.does(`press "one"`)
				_, _ = r.sees()
				time.Sleep(12 * time.Second) // it thinks
				r.reads()
				r.writes("Done.")
			})
			s := New(b, mac, on, &person{}, nil, nil)
			s.Allow(true)
			over := make(chan error, 1)
			go func() { over <- s.Say(t.Context(), "export it") }()
			time.Sleep(time.Second)
			for {
				s.mu.Lock()
				since := time.Since(s.stepped)
				s.mu.Unlock()
				if len(on.Did()) > 0 && since >= c.after {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if c.before != nil {
				s.mu.Lock()
				c.before(s)
				s.mu.Unlock()
			}
			asked, wish := 0, ""
			matters := func(_ context.Context, said string) bool {
				asked, wish = asked+1, said
				time.Sleep(c.takes)
				return c.matters
			}
			told := s.Stirs(t.Context(), is, matters)
			s.mu.Lock()
			delete(s.jobs, "other")
			s.mu.Unlock()
			if err := <-over; err != nil {
				t.Fatal(err)
			}
			if told != c.told || asked != c.asked || asked > 0 && wish != "export it" {
				t.Errorf("%s: it is told %v, and asked %d times about %q", name, told, asked, wish)
			}
			last := b.said[len(b.said)-1]
			if got := last.Notice && last.BotID != "" && last.Computer != nil && last.Computer.Screen == is.Screen && bytes.Equal(last.Computer.Picture, is.Picture); got != c.told {
				t.Errorf("%s: the brain gets %+v", name, last)
			}
		})
	}
	synctest.Test(t, func(t *testing.T) {
		s := New(newBrain(func(*run) {}), mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
		s.Allow(true)
		if s.Stirs(t.Context(), is, func(context.Context, string) bool { t.Error("nobody works, and it is asked"); return true }) {
			t.Error("nobody works, and somebody is told")
		}
	})
}
