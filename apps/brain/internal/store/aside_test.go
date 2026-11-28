package store

import (
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A run's steers are read beside its loop without being taken, after the
// last one answered and only its own; one marked answered is read so by the
// loop, and one the loop took first is marked nowhere.
func TestSteersAreReadBesideTheLoopAndMarked(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "aside-steers")
	r, err := c.startRun(t, s.Queries, nil, "hello")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	elsewhere := newConversation(t, s, "aside-steers-elsewhere")
	other, err := elsewhere.startRun(t, s.Queries, nil, "another")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	for _, text := range []string{"first", "second"} {
		if err := s.AddSteer(t.Context(), db.AddSteerParams{RunID: r.ID, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddSteer(t.Context(), db.AddSteerParams{RunID: other.ID, Text: "not yours"}); err != nil {
		t.Fatal(err)
	}

	unread := func(after int64) []db.UnreadSteersRow {
		t.Helper()
		got, err := s.UnreadSteers(t.Context(), db.UnreadSteersParams{RunID: r.ID, After: after})
		if err != nil {
			t.Fatalf("UnreadSteers: %v", err)
		}
		return got
	}
	got := unread(0)
	if len(got) != 2 || got[0].Text != "first" || got[1].Text != "second" {
		t.Fatalf("UnreadSteers = %+v, want [first second]", got)
	}
	if again := unread(0); len(again) != 2 {
		t.Fatalf("read again = %+v: reading took them", again)
	}
	if after := unread(got[0].ID); len(after) != 1 || after[0].Text != "second" {
		t.Errorf("after the first = %+v, want [second]", after)
	}

	if n, err := s.AnnotateSteer(t.Context(), db.AnnotateSteerParams{ID: got[0].ID, Suffix: " [answered]"}); err != nil || n != 1 {
		t.Fatalf("AnnotateSteer = %d, %v", n, err)
	}
	taken, err := s.TakeLeftoverSteers(t.Context(), r.ID)
	if err != nil || len(taken) != 2 || taken[0].Text != "first [answered]" || taken[1].Text != "second" {
		t.Fatalf("the loop took %+v, %v; want the first marked", taken, err)
	}
	if n, err := s.AnnotateSteer(t.Context(), db.AnnotateSteerParams{ID: got[1].ID, Suffix: " [answered]"}); err != nil || n != 0 {
		t.Errorf("marking a steer the loop took = %d, %v; want nothing", n, err)
	}
}

// A tree's latest work is read across its runs, newest first, only the
// kinds that read as news of the work, and no more than asked.
func TestATreesLatestWorkIsReadAcrossItsRuns(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "aside-tail")
	root := c.working(t, s, "m1")
	child := delegateOf(t, s, root, "billing")
	write := func(run db.Run, kind, payload string) {
		t.Helper()
		if _, err := s.AppendRunEvent(t.Context(), db.AppendRunEventParams{RunID: run.ID, Kind: kind, Payload: []byte(payload), Worker: "w-1"}); err != nil {
			t.Fatalf("AppendRunEvent(%s): %v", kind, err)
		}
	}
	write(root, "delegated", `{"agent":"billing"}`)
	childRun, err := s.GetRun(t.Context(), child)
	if err != nil {
		t.Fatal(err)
	}
	write(childRun, "tool_result", `{"name":"stripe__refund","output":"secret"}`)
	write(childRun, "tool_call", `{"name":"stripe__refund"}`)

	got, err := s.ListTreeEventsTail(t.Context(), db.ListTreeEventsTailParams{RootRunID: root.ID, Lines: 30})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Kind != "tool_call" || got[0].AgentName != "billing" || !got[0].Delegated ||
		got[1].Kind != "delegated" || got[1].Delegated {
		t.Fatalf("ListTreeEventsTail = %+v, want the call then the delegation, and no result", got)
	}
	if one, err := s.ListTreeEventsTail(t.Context(), db.ListTreeEventsTailParams{RootRunID: root.ID, Lines: 1}); err != nil ||
		len(one) != 1 || one[0].Kind != "tool_call" {
		t.Errorf("one line = %+v, %v; want the newest", one, err)
	}
}
