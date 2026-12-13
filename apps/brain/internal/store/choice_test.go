package store

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// What show drew is kept on its reply, and found again by its name, a run
// and a sequence, only in the conversation it was shown in and only when it
// is a surface: a tap cannot name another conversation's, or words.
func TestAShownSurfaceIsFoundOnlyWhereItWasShown(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "shown")
	other := newConversation(t, s, "elsewhere")

	root := c.working(t, s, "m1")
	detail := []byte(`{"surface": {"version": "1.0"}, "by": "billing"}`)
	if n, err := s.InsertSaidReply(t.Context(), db.InsertSaidReplyParams{RunID: root.ID, EventSeq: 4, Text: "x", Detail: detail}); err != nil || n != 1 {
		t.Fatalf("InsertSaidReply = %d, %v", n, err)
	}
	say(t, s, root.ID, 5, "words, no surface")

	got, err := s.GetShownReply(t.Context(), db.GetShownReplyParams{RunID: root.ID, EventSeq: 4, SessionID: c.session.ID})
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		By string `json:"by"`
	}
	if got.RunID != root.ID || json.Unmarshal(got.Detail, &d) != nil || d.By != "billing" {
		t.Errorf("found %+v", got)
	}
	for name, arg := range map[string]db.GetShownReplyParams{
		"another conversation": {RunID: root.ID, EventSeq: 4, SessionID: other.session.ID},
		"words":                {RunID: root.ID, EventSeq: 5, SessionID: c.session.ID},
		"no such sequence":     {RunID: root.ID, EventSeq: 6, SessionID: c.session.ID},
	} {
		if _, err := s.GetShownReply(t.Context(), arg); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s: %v, want no row", name, err)
		}
	}
}

// One answer per surface in a conversation: a second message choosing on it
// is refused by the index, while the same surface's name in another
// conversation, and messages with no choice, are not held to it.
func TestOneChoicePerSurfaceInAConversation(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "choice")
	other := newConversation(t, s, "choice-elsewhere")

	choose := func(conv conversation, ext, text, surface string) error {
		m := message(conv.channel, conv.session, conv.user, ext, text)
		if surface != "" {
			m.Choice = []byte(`{"surface":"` + surface + `","values":["y"]}`)
		}
		_, err := s.InsertMessage(t.Context(), m)
		return err
	}
	if err := choose(c, "t1", "Pause Digest? → Yes", "r:4"); err != nil {
		t.Fatal(err)
	}
	if err := choose(c, "t2", "Pause Digest? → No", "r:4"); !isUniqueViolation(err) {
		t.Errorf("a second choice on one surface: %v, want a unique violation", err)
	}
	for name, err := range map[string]error{
		"another surface":      choose(c, "t3", "x", "r:5"),
		"another conversation": choose(other, "t1", "x", "r:4"),
		"no choice":            choose(c, "t4", "hello", ""),
		"no choice again":      choose(c, "t5", "hello", ""),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	text, err := s.GetSurfaceChoice(t.Context(), db.GetSurfaceChoiceParams{SessionID: c.session.ID, Surface: "r:4"})
	if err != nil || text != "Pause Digest? → Yes" {
		t.Errorf("GetSurfaceChoice = %q, %v; want the first", text, err)
	}
	if _, err := s.GetSurfaceChoice(t.Context(), db.GetSurfaceChoiceParams{SessionID: c.session.ID, Surface: "r:9"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("an unanswered surface: %v, want no row", err)
	}
}

// Two taps on one surface at once, each in its own transaction: one is
// stored, and the other fails on the index by name, which is how the inbox
// knows to deliver it again.
func TestTwoTapsAtOnceOneIsStored(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "race")

	errs := make(chan error, 2)
	var start sync.WaitGroup
	start.Add(1)
	for _, ext := range []string{"t1", "t2"} {
		go func() {
			start.Wait()
			m := message(c.channel, c.session, c.user, ext, "x")
			m.Choice = []byte(`{"surface":"r:4","values":["y"]}`)
			_, err := s.InsertMessage(t.Context(), m)
			errs <- err
		}()
	}
	start.Done()
	var ok, lost int
	for range 2 {
		var pg *pgconn.PgError
		switch err := <-errs; {
		case err == nil:
			ok++
		case errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "messages_one_choice_per_surface":
			lost++
		default:
			t.Errorf("unexpected: %v", err)
		}
	}
	if ok != 1 || lost != 1 {
		t.Errorf("%d stored and %d lost, want one each", ok, lost)
	}
}

// A conversation read on its stream posts no reply for what show drew: the
// run's ui event is found by the same name, a run and a sequence, only in
// the conversation it was shown in and only when it is a surface.
func TestAStreamedSurfaceIsFoundByItsEventOnlyWhereItWasShown(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "streamed")
	other := newConversation(t, s, "streamed-elsewhere")
	r := newStatusRun(t, s, c)

	for seq, e := range map[int]struct{ kind, payload string }{
		4: {"ui", `{"tool_call_id":"call-1","agent":"billing","spec":{"version":"1.0"}}`},
		5: {"said", `{"tool_call_id":"call-2","agent":"billing","text":"words"}`},
	} {
		if _, err := s.pool.Exec(t.Context(),
			`INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, $2, $3, $4)`, r.run, seq, e.kind, e.payload); err != nil {
			t.Fatal(err)
		}
	}

	spec, err := s.GetShownEvent(t.Context(), db.GetShownEventParams{RunID: r.run, Seq: 4, SessionID: c.session.ID})
	var got struct {
		Version string `json:"version"`
	}
	if err != nil || json.Unmarshal(spec, &got) != nil || got.Version != "1.0" {
		t.Fatalf("GetShownEvent = %s, %v; want the spec", spec, err)
	}
	for name, arg := range map[string]db.GetShownEventParams{
		"another conversation": {RunID: r.run, Seq: 4, SessionID: other.session.ID},
		"words":                {RunID: r.run, Seq: 5, SessionID: c.session.ID},
		"no such sequence":     {RunID: r.run, Seq: 6, SessionID: c.session.ID},
	} {
		if _, err := s.GetShownEvent(t.Context(), arg); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s: %v, want no row", name, err)
		}
	}

	// The stream names the surface by the same sequence, and a tap's
	// message carries its choice.
	m := message(c.channel, c.session, c.user, "tap-1", "Pause Digest? → Yes")
	m.Choice = []byte(`{"surface":"` + r.run.String() + `:4","values":["y"]}`)
	if _, err := s.InsertMessage(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	var ui, tap bool
	for _, row := range sessionEvents(t, s, c.session.ID, 0) {
		switch {
		case row.Kind == "ui":
			ui = row.RunSeq != nil && *row.RunSeq == 4
		case row.Kind == "message" && strings.Contains(string(row.Payload), `"values": ["y"]`):
			tap = strings.Contains(string(row.Payload), r.run.String()+`:4`)
		}
	}
	if !ui || !tap {
		t.Errorf("the stream: ui numbered %v, the tap's choice carried %v; want both", ui, tap)
	}
}
