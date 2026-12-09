package store

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A run's steers are read beside its loop without being taken, after the
// last one answered and only its own; marked answered together, they are
// read so by the loop, and marked or unmarked only in the run's own
// transcript. One the loop took first is marked nowhere, and counted out.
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

	ids := []int64{got[0].ID, got[1].ID}
	mark := func(run uuid.UUID, ids []int64) int64 {
		t.Helper()
		n, err := s.AnnotateSteers(t.Context(), db.AnnotateSteersParams{RunID: run, Ids: ids, Suffix: " [answered]"})
		if err != nil {
			t.Fatalf("AnnotateSteers: %v", err)
		}
		return n
	}
	unmark := func(run uuid.UUID, ids []int64) int64 {
		t.Helper()
		n, err := s.UnannotateSteers(t.Context(), db.UnannotateSteersParams{RunID: run, Ids: ids, Suffix: " [answered]"})
		if err != nil {
			t.Fatalf("UnannotateSteers: %v", err)
		}
		return n
	}
	if n := mark(other.ID, ids); n != 0 {
		t.Errorf("another run marked %d of this run's steers", n)
	}
	if n := mark(r.ID, ids); n != 2 {
		t.Fatalf("marked %d, want both", n)
	}
	if n := unmark(other.ID, ids); n != 0 {
		t.Errorf("another run unmarked %d", n)
	}
	if n := unmark(r.ID, ids[1:]); n != 1 {
		t.Errorf("unmarked %d, want the second", n)
	}
	if n := unmark(r.ID, ids[1:]); n != 0 {
		t.Errorf("unmarked %d again: a steer without the mark was cut", n)
	}

	taken, err := s.TakeLeftoverSteers(t.Context(), r.ID)
	if err != nil || len(taken) != 2 || taken[0].Text != "first [answered]" || taken[1].Text != "second" {
		t.Fatalf("the loop took %+v, %v; want the first marked", taken, err)
	}
	if n := mark(r.ID, ids); n != 0 {
		t.Errorf("marked %d steers the loop took; want none", n)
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
	write(childRun, "tool_call", `{"name":"stripe__refund","arguments":"{\"card\":\"4242\"}"}`)
	write(childRun, "ui", `{"tool_call_id":"c2","agent":"billing","spec":{"version":"1.0","createSurface":{"surfaceId":"IBAN-77"}}}`)

	got, err := s.ListTreeEventsTail(t.Context(), db.ListTreeEventsTailParams{RootRunID: root.ID, Lines: 30})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Kind != "ui" || got[1].Kind != "tool_call" || got[1].AgentName != "billing" || got[2].Kind != "delegated" {
		t.Fatalf("ListTreeEventsTail = %+v, want the surface, the call, then the delegation, and no result", got)
	}
	if strings.Contains(string(got[0].Payload), "IBAN-77") {
		t.Errorf("the surface reads %s: want that it was shown, never its spec", got[0].Payload)
	}
	if strings.Contains(string(got[1].Payload), "4242") || !strings.Contains(string(got[1].Payload), "stripe__refund") {
		t.Errorf("the call reads %s: want its name, never its arguments", got[1].Payload)
	}
	if one, err := s.ListTreeEventsTail(t.Context(), db.ListTreeEventsTailParams{RootRunID: root.ID, Lines: 1}); err != nil ||
		len(one) != 1 || one[0].Kind != "ui" {
		t.Errorf("one line = %+v, %v; want the newest", one, err)
	}
}
