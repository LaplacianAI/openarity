package session

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// Work that began at a time was asked for by nobody just then, nor was what another agent was handed of it. Its
// questions say so until it is over, whatever they say meanwhile. What they ask for themselves is theirs as ever.
func TestWorkThatNobodySpokeFor(t *testing.T) {
	t.Parallel()
	const sec = time.Second
	// begins is a run at a time, of which it is known which it is so long after, if ever.
	begins := func(ctx context.Context, b *brain, s *Session, known time.Duration) {
		s.Unasked("the clock")
		clocked(ctx, b, "clock")
		if known >= 0 {
			time.Sleep(known)
			s.Began("the clock", "clock")
		}
	}
	for name, c := range map[string]struct {
		begins func(ctx context.Context, b *brain, s *Session)
		before bool   // whether a run was at work before this app was
		want   string // which runs ask, and ! where they said nothing for it
	}{
		"it began at a time":       {func(ctx context.Context, b *brain, s *Session) { begins(ctx, b, s, 0) }, false, "clock!"},
		"which one is known late":  {func(ctx context.Context, b *brain, s *Session) { begins(ctx, b, s, 30*sec) }, false, "clock!"},
		"which one is never known": {func(ctx context.Context, b *brain, s *Session) { begins(ctx, b, s, -1) }, false, "clock!"},
		"it is known before it is heard of": {func(ctx context.Context, b *brain, s *Session) {
			s.Unasked("the clock")
			s.Began("the clock", "clock")
			clocked(ctx, b, "clock")
		}, false, "clock!"},
		"they say something else meanwhile": {func(ctx context.Context, b *brain, s *Session) {
			begins(ctx, b, s, 0)
			time.Sleep(sec)
			_ = s.Say(ctx, "What is the time?")
		}, false, "clock!"},
		"they say something else to its agent": {func(ctx context.Context, b *brain, s *Session) {
			b.to = func(agents.Words) []agents.Taken {
				return []agents.Taken{{Agent: "Max", RunID: "clock", Steered: true}}
			}
			begins(ctx, b, s, 0)
			time.Sleep(sec)
			_ = s.Say(ctx, "What is the time?")
		}, false, "clock!"},
		"it is handed on": {func(ctx context.Context, b *brain, s *Session) {
			begins(ctx, b, s, 0)
			time.Sleep(sec)
			clocked(ctx, b, "handed")
		}, false, "clock! handed!"},
		"it is handed on, and they said something else": {func(ctx context.Context, b *brain, s *Session) {
			begins(ctx, b, s, 0)
			time.Sleep(sec)
			_ = s.Say(ctx, "What is the time?")
			clocked(ctx, b, "handed")
		}, false, "clock! handed!"},
		"it is handed to one that is at work for them": {func(ctx context.Context, b *brain, s *Session) {
			go func() { _ = s.Say(ctx, "Clear the board") }()
			time.Sleep(sec)
			begins(ctx, b, s, 0)
			time.Sleep(sec)
			b.mu.Lock()
			b.put("run1", stream.MessageConsumed{MessageIDs: []string{"of the clock"}})
			b.mu.Unlock()
		}, false, "run1! clock!"},
		"it was at work before this app was": {func(ctx context.Context, b *brain, s *Session) {
			s.Began("the clock", "")
		}, true, "before!"},
		"they ask for something meanwhile": {func(ctx context.Context, b *brain, s *Session) {
			begins(ctx, b, s, 0)
			time.Sleep(sec)
			_ = s.Say(ctx, "Clear the board")
		}, false, "clock! run2"},
		"two begin, and of one it is known late": {func(ctx context.Context, b *brain, s *Session) {
			s.Unasked("another clock")
			begins(ctx, b, s, 0)
			clocked(ctx, b, "handed") // which is the other one
			time.Sleep(20 * sec)
			s.Began("another clock", "handed")
		}, false, "clock! handed!"},
		"they asked for it": {func(ctx context.Context, _ *brain, s *Session) { _ = s.Say(ctx, "Clear the board") }, false, "run1"},
		"they asked for it, and it is handed on": {func(ctx context.Context, b *brain, s *Session) {
			_ = s.Say(ctx, "Clear the board")
			clocked(ctx, b, "handed")
		}, false, "run1 handed"},
		"it is over, and then they ask": {func(ctx context.Context, b *brain, s *Session) {
			begins(ctx, b, s, 0)
			time.Sleep(20 * sec)
			_ = s.Say(ctx, "Clear it again")
			clocked(ctx, b, "handed")
		}, false, "clock! run2 handed"},
		"it is over before it is known which it was": {func(ctx context.Context, b *brain, s *Session) {
			begins(ctx, b, s, 20*sec)
			_ = s.Say(ctx, "Clear it again")
			clocked(ctx, b, "handed")
		}, false, "clock! run2 handed"},
		"nothing began": {func(ctx context.Context, b *brain, s *Session) {
			s.Unasked("the clock")
			s.Began("the clock", "")
			clocked(ctx, b, "handed")
		}, false, "handed"},
	} {
		synctest.Test(t, func(t *testing.T) {
			var mu sync.Mutex
			var got []string
			p := &person{}
			b := newBrain(func(r *run) {
				if r.text == "What is the time?" {
					return
				}
				if name == "they say something else to its agent" {
					r.awaits()
				}
				time.Sleep(5 * sec) // it thinks
				r.does(`press "Delete ` + r.id + `"`)
				_, _ = r.sees()
				r.writes("Done.")
			})
			s := New(b, mac, pretend.New(board("Board", "Delete clock", "Delete handed", "Delete before", "Delete run1", "Delete run2")), p, nil, nil)
			for range 9 {
				p.answers = append(p.answers, func(_ context.Context, q act.Question) act.Answer {
					mu.Lock()
					defer mu.Unlock()
					_, of, _ := strings.Cut(strings.Trim(q.Text, "“”?."), "Delete ")
					of, _, _ = strings.Cut(of, "”")
					if q.Unasked {
						of += "!"
					}
					got = append(got, of)
					return act.Answer{Of: q}
				})
			}
			s.Allow(true)
			ctx, stop := context.WithCancel(t.Context())
			if c.before {
				clocked(ctx, b, "before")
			}
			over := make(chan struct{})
			go func() { defer close(over); _ = s.Listen(ctx) }()
			time.Sleep(sec)
			c.begins(ctx, b, s)
			time.Sleep(time.Minute)
			stop()
			<-over
			want := strings.Fields(c.want)
			slices.Sort(want)
			if slices.Sort(got); !slices.Equal(got, want) {
				t.Errorf("%s: %q ask, want %q", name, got, want)
			}
		})
	}
}

// clocked is a run in the chat that nobody's words are known of.
func clocked(ctx context.Context, b *brain, id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.begins(ctx, id, message{"", "Clear the board"})
}

// What began with their words is theirs, whichever is heard first: that, or that it began. So is no other that
// begins while something is in doubt.
func TestWhatIsInDoubt(t *testing.T) {
	t.Parallel()
	d := newDoubts()
	d.is("clock")
	d.began("theirs")
	d.begins("theirs")
	d.begins("late")
	d.began("late")
	d.begins("handed")
	for run, want := range map[string]bool{"clock": true, "theirs": false, "late": false, "handed": true} {
		if d.runs[run] != want {
			t.Errorf("%s is in doubt: %v", run, !want)
		}
	}
	for _, run := range []string{"clock", "theirs", "late", "handed"} {
		d.over(run)
	}
	if d.begins("next"); len(d.runs)+len(d.theirs) != 0 {
		t.Errorf("all is over, and in doubt are %v, and theirs %v", d.runs, d.theirs)
	}
}
