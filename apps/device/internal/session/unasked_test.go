package session

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
)

// Work that began at a time was asked for by nobody just then, nor was what another agent was handed of it. Its
// questions say so, until they speak. What they ask for themselves meanwhile is theirs as ever.
func TestWorkThatNobodySpokeFor(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		begins func(ctx context.Context, b *brain, s *Session)
		want   []bool
	}{
		"it began at a time": {func(ctx context.Context, b *brain, s *Session) {
			s.Unasked()
			clocked(ctx, b, "clock")
		}, []bool{true}},
		"it was handed on": {func(ctx context.Context, b *brain, s *Session) {
			s.Unasked()
			clocked(ctx, b, "clock")
			time.Sleep(5 * time.Second)
			clocked(ctx, b, "handed")
		}, []bool{true, true}},
		"they asked for it": {func(ctx context.Context, _ *brain, s *Session) { _ = s.Say(ctx, "Clear the board") }, []bool{false}},
		"they spoke since": {func(ctx context.Context, b *brain, s *Session) {
			s.Unasked()
			clocked(ctx, b, "clock")
			time.Sleep(5 * time.Second)
			_ = s.Say(ctx, "Clear it again")
		}, []bool{true, false}},
		"handed on, and not from a time": {func(ctx context.Context, b *brain, _ *Session) {
			clocked(ctx, b, "handed")
		}, []bool{false}},
	} {
		synctest.Test(t, func(t *testing.T) {
			var got []bool
			no := func(_ context.Context, q act.Question) act.Answer {
				got = append(got, q.Unasked)
				return act.Answer{Of: q}
			}
			b := newBrain(func(r *run) {
				r.does(`press "Delete"`)
				_, _ = r.sees()
				r.writes("Done.")
			})
			s := New(b, mac, pretend.New(board("Board", "Delete")), &person{answers: []func(context.Context, act.Question) act.Answer{no, no}}, nil, nil)
			s.Allow(true)
			ctx, stop := context.WithCancel(t.Context())
			over := make(chan struct{})
			go func() { defer close(over); _ = s.Listen(ctx) }()
			time.Sleep(time.Second)
			c.begins(ctx, b, s)
			time.Sleep(time.Minute)
			stop()
			<-over
			if !slices.Equal(got, c.want) {
				t.Errorf("%s: nobody spoke for the questions %v, want %v", name, got, c.want)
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
