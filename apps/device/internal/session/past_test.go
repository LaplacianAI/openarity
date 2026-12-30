package session

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
)

// was is what was on their screen, where they say "before".
type was struct{ asked int }

func (w *was) Of(_ context.Context, said string) (string, []byte, bool) {
	w.asked++
	return "Export, in Builder", []byte("a picture"), strings.Contains(said, "before")
}

// They speak of what they saw before, and an agent gets that picture. It is told that nothing in it
// can be clicked any more. What this computer says by itself is about now.
func TestWhatTheySawBeforeGoesAlong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(*run) {})
		s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
		s.Allow(true)
		p := &was{}
		s.Remembers(p)
		for said, want := range map[string]bool{"what was that before": true, "what is this": false} {
			if err := s.Say(t.Context(), said); err != nil {
				t.Fatal(err)
			}
			last := b.said[len(b.said)-1].Computer
			told := last != nil && strings.HasPrefix(last.Screen, "(They speak of what was on their screen before. The picture is of that: Export, in Builder.") && bytes.Equal(last.Picture, []byte("a picture"))
			if told != want {
				t.Errorf("%q goes along with %+v", said, last)
			}
		}
		n := p.asked
		w := &words{ours: true, first: true, theirs: "before"}
		if window, picture := s.remembers(t.Context(), w, "as it is", nil); window != "as it is" || picture != nil || p.asked != n {
			t.Error("what this computer says itself is about the past")
		}
		w = &words{on: &words{}, theirs: "show me that, as it was before"} // whose first words said nothing of it
		if window, picture := s.remembers(t.Context(), w, "as it is", nil); window == "as it is" || picture == nil {
			t.Error("the rest of what they say is not about the past")
		}
		w = &words{theirs: "before"}
		if window, _ := s.remembers(t.Context(), w, "as it is", nil); window != "as it is" {
			t.Error("what they say in place of a yes is about the past")
		}
		w = &words{first: true, theirs: "before"}
		w.saw = act.New(s.on, onlooker{s.who}, nil, act.App{}, "")
		if s.remembers(t.Context(), w, "", nil); w.saw != nil {
			t.Error("its agent may click in what is gone")
		}
	})
}
