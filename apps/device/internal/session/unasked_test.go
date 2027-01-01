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
)

// Work that began at a time was asked for by nobody just then, and the server says so with each step. Its questions say
// so too, also where that changes while it goes on, whatever they say meanwhile. What they ask for is theirs as ever.
func TestWorkThatNobodySpokeFor(t *testing.T) {
	t.Parallel()
	const sec = time.Second
	// turns is that the server says another thing of a run from now on.
	turns := func(b *brain, run string, unasked bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.unasked[run] = unasked
	}
	for name, c := range map[string]struct {
		does   func(ctx context.Context, b *brain, s *Session)
		silent bool
		want   string // which runs ask, and ! where they said nothing for it
	}{
		"it began at a time": {func(ctx context.Context, b *brain, _ *Session) {
			turns(b, "clock", true)
			clocked(ctx, b, "clock")
		}, false, "clock!"},
		"they say something else meanwhile": {func(ctx context.Context, b *brain, s *Session) {
			turns(b, "clock", true)
			clocked(ctx, b, "clock")
			time.Sleep(sec)
			_ = s.Say(ctx, "What is the time?")
		}, false, "clock!"},
		"they say something else to its agent": {func(ctx context.Context, b *brain, s *Session) {
			b.to = func(agents.Words) []agents.Taken {
				return []agents.Taken{{Agent: "Max", RunID: "clock", Steered: true}}
			}
			turns(b, "clock", true)
			clocked(ctx, b, "clock")
			time.Sleep(sec)
			_ = s.Say(ctx, "What is the time?")
		}, false, "clock!"},
		"they ask for something beside it": {func(ctx context.Context, b *brain, s *Session) {
			turns(b, "clock", true)
			clocked(ctx, b, "clock")
			time.Sleep(sec)
			_ = s.Say(ctx, "Clear the board")
		}, false, "clock! run2"},
		"what they asked for was handed on": {func(ctx context.Context, b *brain, s *Session) {
			_ = s.Say(ctx, "Clear the board")
			clocked(ctx, b, "handed")
		}, false, "run1 handed"},
		"one at work for them is handed it": {func(ctx context.Context, b *brain, s *Session) {
			go func() { _ = s.Say(ctx, "Clear the board") }()
			time.Sleep(sec)
			turns(b, "run1", true)
		}, false, "run1!"},
		"the server does not tell": {func(ctx context.Context, _ *brain, s *Session) { _ = s.Say(ctx, "Clear the board") }, true, "run1!"},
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
			b.unasked, b.silent = map[string]bool{}, c.silent
			s := New(b, mac, pretend.New(board("Board", "Delete clock", "Delete handed", "Delete run1", "Delete run2")), p, nil, nil)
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
			over := make(chan struct{})
			go func() { defer close(over); _ = s.Listen(ctx) }()
			time.Sleep(sec)
			c.does(ctx, b, s)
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

// Where the last steps were not done, an agent is told to go on, by a word that begins its work anew as theirs does.
// That is not said for work that nobody asked for: they are told. So it is where theirs was handed some of that.
func TestWhatNobodyAskedForIsNotBegunAnew(t *testing.T) {
	t.Parallel()
	for _, unasked := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			p := &person{}
			b := newBrain(func(r *run) {
				if strings.HasPrefix(r.text, notDone) {
					return
				}
				r.does(`press "nothing like it"`)
				r.writes("Done.")
			})
			b.unasked = map[string]bool{"run1": unasked}
			s := New(b, mac, pretend.New(board("Board", "one")), p, nil, nil)
			s.Allow(true)
			if err := s.Say(t.Context(), "Clear the board"); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Minute)
			again := slices.ContainsFunc(b.said, func(w agents.Words) bool { return strings.HasPrefix(w.Text, notDone) })
			if again == unasked || len(p.untold) != 1 {
				t.Errorf("nobody asked for it: %v; its agent is told to go on: %v, and they are told %q", unasked, again, p.untold)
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
