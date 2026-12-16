package store

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// statusRun is a channel run whose replies a test writes by hand: what a
// run's steps and words are once queued.
type statusRun struct {
	s    *Store
	c    conversation
	run  uuid.UUID
	seq  int32
	root uuid.UUID
}

func newStatusRun(t *testing.T, s *Store, c conversation) *statusRun {
	t.Helper()
	m := c.says(t, s, "m-"+uuid.NewString(), "look at the disk")
	r, err := c.startRun(t, s.Queries, &m, "look at the disk")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	running(t, s, r.ID)
	return &statusRun{s: s, c: c, run: r.ID, root: r.ID}
}

// delegate is a run under r, in its tree.
func (r *statusRun) delegate(t *testing.T) *statusRun {
	t.Helper()
	id := uuid.New()
	if _, err := r.s.pool.Exec(t.Context(), `
		INSERT INTO runs (id, team_id, session_id, root_run_id, parent_run_id, depth, parent_tool_call, agent_name, input)
		VALUES ($1, $2, $3, $4, $4, 1, 'call-1', 'researcher', 'find it')`, id, r.c.team, r.c.session.ID, r.root); err != nil {
		t.Fatalf("insert a delegate: %v", err)
	}
	return &statusRun{s: r.s, c: r.c, run: id, root: r.root}
}

// queue writes a reply of the run, its event of kind eventKind first, and
// returns its id.
func (r *statusRun) queue(t *testing.T, kind, eventKind, text, detail string) int64 {
	t.Helper()
	r.seq++
	if _, err := r.s.pool.Exec(t.Context(),
		`INSERT INTO run_events (run_id, seq, kind) VALUES ($1, $2, $3)`, r.run, r.seq, eventKind); err != nil {
		t.Fatalf("insert an event: %v", err)
	}
	var d any
	if detail != "" {
		d = detail
	}
	var id int64
	if err := r.s.pool.QueryRow(t.Context(), `
		INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, event_seq, detail)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb) RETURNING id`,
		r.c.team, r.run, r.c.session.ID, r.c.channel.ID, kind, text, r.seq, d).Scan(&id); err != nil {
		t.Fatalf("insert a reply: %v", err)
	}
	return id
}

func (r *statusRun) step(t *testing.T, text string) int64 {
	return r.queue(t, "event", "tool_call", text, "")
}

func (r *statusRun) said(t *testing.T, text, detail string) int64 {
	return r.queue(t, "event", "said", text, detail)
}

// sent marks a reply sent, where it landed.
func sent(t *testing.T, s *Store, id int64, ref string) {
	t.Helper()
	var posted any
	if ref != "" {
		posted = ref
	}
	if _, err := s.pool.Exec(t.Context(),
		`UPDATE replies SET status = 'sent', sent_at = now(), posted_ref = $2 WHERE id = $1`, id, posted); err != nil {
		t.Fatalf("mark %d sent: %v", id, err)
	}
}

func openOf(t *testing.T, s *Store, id int64) (db.OpenStatusRow, bool) {
	t.Helper()
	row, err := s.OpenStatus(t.Context(), id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return db.OpenStatusRow{}, false
	case err != nil:
		t.Fatalf("OpenStatus(%d): %v", id, err)
	}
	return row, true
}

// A run's status message is open to its next line while the reply before
// that line is one of its own status rows, sent and landed somewhere.
func TestAStatusIsOpenWhileItIsTheNewestMessage(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "status")
	r := newStatusRun(t, s, c)

	first := r.said(t, "I'll look at the disk.", "")
	if _, ok := openOf(t, s, first); ok {
		t.Error("the first line found a message open")
	}
	sent(t, s, first, "M1")
	second := r.step(t, "Using `Bash`…")
	if got, ok := openOf(t, s, second); !ok || got.Ref != "M1" || got.FirstID != first {
		t.Errorf("open = %+v, %v; want M1 from %d", got, ok, first)
	}
	sent(t, s, second, "M1")
	// A delegate's words are the same tree's.
	third := r.delegate(t).said(t, "researcher: found it", `{"by":"researcher"}`)
	if got, ok := openOf(t, s, third); !ok || got.Ref != "M1" || got.FirstID != first {
		t.Errorf("a delegate's line: open = %+v, %v; want M1 from %d", got, ok, first)
	}
	// A line given up is passed over: the one before it is the newest.
	sent(t, s, third, "M1")
	failed := r.step(t, "Using `read_logs`…")
	if _, err := s.pool.Exec(t.Context(), `UPDATE replies SET status = 'failed', last_error = 'gone' WHERE id = $1`, failed); err != nil {
		t.Fatal(err)
	}
	if got, ok := openOf(t, s, r.step(t, "Using `Bash`…")); !ok || got.Ref != "M1" {
		t.Errorf("past a failed line: open = %+v, %v; want M1", got, ok)
	}
}

// A status message is as old as its first row's send, not its newest's: a
// platform that takes edits only for a while counts from the post. The age
// is the database's own, never a time another clock compares.
func TestAStatusIsAsOldAsItsFirstRowsSend(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "status-opened")
	r := newStatusRun(t, s, c)

	first := r.said(t, "I'll look at the disk.", "")
	sent(t, s, first, "M1")
	second := r.step(t, "Using `Bash`…")
	sent(t, s, second, "M1")
	if _, err := s.pool.Exec(t.Context(),
		`UPDATE replies SET sent_at = now() - interval '10 minutes' WHERE id = $1`, first); err != nil {
		t.Fatal(err)
	}
	third := r.step(t, "Using `read_logs`…")
	got, ok := openOf(t, s, third)
	tenMinutes := (10 * time.Minute).Milliseconds()
	if !ok || got.FirstID != first || got.OpenMs < tenMinutes || got.OpenMs > tenMinutes+10_000 {
		t.Errorf("open = %+v, %v; want from %d, ten minutes old", got, ok, first)
	}
	// A send stamped ahead of the database's clock is no younger than new.
	if _, err := s.pool.Exec(t.Context(),
		`UPDATE replies SET sent_at = now() + interval '1 minute' WHERE id = $1`, first); err != nil {
		t.Fatal(err)
	}
	if got, ok := openOf(t, s, third); !ok || got.OpenMs != 0 {
		t.Errorf("stamped ahead: open = %+v, %v; want 0 ms old", got, ok)
	}
}

// Anything posted or written after the status closes it: an approval, a
// surface, another run's line, the person's own message, a line that landed
// nowhere.
func TestAStatusClosesWhenAnythingElseComesAfterIt(t *testing.T) {
	t.Parallel()

	for name, after := range map[string]func(t *testing.T, s *Store, r *statusRun) int64{
		"an approval": func(t *testing.T, s *Store, r *statusRun) int64 {
			id := r.queue(t, "approval", "step", "May I?", `{"requests":[]}`)
			sent(t, s, id, "M2")
			return r.step(t, "Using `Bash`…")
		},
		"a surface": func(t *testing.T, s *Store, r *statusRun) int64 {
			id := r.queue(t, "event", "ui", "a table", `{"surface":{"version":"v0.9"}}`)
			sent(t, s, id, "M2")
			return r.step(t, "Using `Bash`…")
		},
		"another run's line": func(t *testing.T, s *Store, r *statusRun) int64 {
			anotherAgent(t, s, r.c) // another agent's run, beside this one
			other := newStatusRun(t, s, r.c)
			sent(t, s, other.step(t, "Using `Bash`…"), "M2")
			return r.step(t, "Using `Bash`…")
		},
		"the person writing": func(t *testing.T, s *Store, r *statusRun) int64 {
			r.c.says(t, s, "m-later", "also check /tmp")
			return r.step(t, "Using `Bash`…")
		},
		"a line that landed nowhere": func(t *testing.T, s *Store, r *statusRun) int64 {
			sent(t, s, r.step(t, "Using `Bash`…"), "")
			return r.step(t, "Using `Bash`…")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := queryStore(t)
			r := newStatusRun(t, s, newConversation(t, s, "closes"))
			sent(t, s, r.said(t, "I'll look at the disk.", ""), "M1")
			if got, ok := openOf(t, s, after(t, s, r)); ok {
				t.Errorf("open = %+v, want none", got)
			}
		})
	}
}

// A status's lines are its tree's steps and words from its first, up to the
// newest queued before anything else, each marked as a step or words.
func TestAStatusesLinesStopAtAnythingElse(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	r := newStatusRun(t, s, newConversation(t, s, "lines"))
	first := r.said(t, "I'll look at the disk.", "")
	sent(t, s, first, "M1")
	self := r.step(t, "Using `Bash`…")
	r.queue(t, "event", "ui", "a table", `{"surface":{"version":"v0.9"}}`)
	r.step(t, "after the surface")

	rows, err := s.StatusLines(t.Context(), db.StatusLinesParams{ID: self, FromID: first})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != first || rows[0].Step || rows[0].Status != "sent" ||
		rows[1].ID != self || !rows[1].Step || rows[1].Status != "pending" {
		t.Errorf("lines %+v, want the words then the step, stopping at the surface", rows)
	}

	// Queued after it, a delegate's words and a step go with it.
	s2 := queryStore(t)
	r2 := newStatusRun(t, s2, newConversation(t, s2, "burst"))
	a := r2.step(t, "Using `Bash`…")
	b := r2.delegate(t).said(t, "researcher: found it", `{"by":"researcher"}`)
	c := r2.step(t, "Using `read_logs`…")
	rows, err = s2.StatusLines(t.Context(), db.StatusLinesParams{ID: a, FromID: a})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].ID != a || rows[1].ID != b || rows[2].ID != c || string(rows[1].Detail) != `{"by": "researcher"}` {
		t.Errorf("lines %+v, want %d, %d, %d", rows, a, b, c)
	}
}

// The rows another's send carried are sent as its message; one already
// sent is left as it was.
func TestCarriedRowsAreSentAsTheirMessage(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	r := newStatusRun(t, s, newConversation(t, s, "carried"))
	done := r.step(t, "Using `Bash`…")
	sent(t, s, done, "M0")
	a, b := r.step(t, "a"), r.step(t, "b")
	ref := "M1"
	n, err := s.StatusSent(t.Context(), db.StatusSentParams{Ids: []int64{done, a, b}, PostedRef: &ref})
	if err != nil || n != 2 {
		t.Fatalf("StatusSent = %d, %v; want the two pending", n, err)
	}
	for id, want := range map[int64]string{done: "M0", a: "M1", b: "M1"} {
		var status, posted string
		if err := s.pool.QueryRow(t.Context(), `SELECT status, posted_ref FROM replies WHERE id = $1`, id).Scan(&status, &posted); err != nil {
			t.Fatal(err)
		}
		if status != "sent" || posted != want {
			t.Errorf("row %d: %s at %s, want sent at %s", id, status, posted, want)
		}
	}
	c := r.step(t, "c")
	if n, err := s.StatusSent(t.Context(), db.StatusSentParams{Ids: []int64{c}}); err != nil || n != 1 {
		t.Fatalf("StatusSent with nowhere = %d, %v", n, err)
	}
	var posted *string
	if err := s.pool.QueryRow(t.Context(), `SELECT posted_ref FROM replies WHERE id = $1`, c).Scan(&posted); err != nil || posted != nil {
		t.Errorf("a row carried to nowhere landed at %v, %v; want none", posted, err)
	}
}

// A reply given up between a status's first line and this one reached
// nobody: the status stays open past it, and its words are no line.
func TestAStatusesLinesPassOverGivenUpRows(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	r := newStatusRun(t, s, newConversation(t, s, "given-up"))
	first := r.said(t, "I'll look at the disk.", "")
	sent(t, s, first, "M1")
	for _, id := range []int64{
		r.queue(t, "approval", "step", "May I?", `{"requests":[]}`),
		r.queue(t, "event", "ui", "a table", `{"surface":{"version":"v0.9"}}`),
	} {
		if _, err := s.pool.Exec(t.Context(), `UPDATE replies SET status = 'failed', last_error = 'gone' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	self := r.step(t, "Using `Bash`…")

	open, ok := openOf(t, s, self)
	if !ok || open.Ref != "M1" || open.FirstID != first {
		t.Fatalf("open = %+v, %v; want M1 from %d", open, ok, first)
	}
	rows, err := s.StatusLines(t.Context(), db.StatusLinesParams{ID: self, FromID: open.FirstID})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != first || rows[1].ID != self {
		t.Errorf("lines %+v, want %d and %d alone", rows, first, self)
	}
}

// givenUp marks a reply given up, after parts of it went out.
func givenUp(t *testing.T, s *Store, id int64, parts int) {
	t.Helper()
	if _, err := s.pool.Exec(t.Context(),
		`UPDATE replies SET status = 'failed', last_error = 'gone', parts_sent = $2 WHERE id = $1`, id, parts); err != nil {
		t.Fatal(err)
	}
}

// A status row of the tree given up is still a line of its status: the next
// edit draws it. Another tree's, which reached nobody, is no line.
func TestAGivenUpStatusRowIsStillALine(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "kept")
	r := newStatusRun(t, s, c)
	// Started first: its person's message would close the status. Another
	// agent's, beside it.
	anotherAgent(t, s, c)
	other := newStatusRun(t, s, c)
	first := r.said(t, "I'll look at the disk.", "")
	sent(t, s, first, "M1")
	mine := r.step(t, "Using `Bash`…")
	givenUp(t, s, mine, 0)
	theirs := other.step(t, "Using `read_logs`…")
	givenUp(t, s, theirs, 0)
	self := r.step(t, "Using `Bash`…")

	open, ok := openOf(t, s, self)
	if !ok || open.Ref != "M1" || open.FirstID != first {
		t.Fatalf("open = %+v, %v; want M1 from %d", open, ok, first)
	}
	rows, err := s.StatusLines(t.Context(), db.StatusLinesParams{ID: self, FromID: open.FirstID})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].ID != first || rows[1].ID != mine || rows[2].ID != self {
		t.Errorf("lines %+v, want %d, %d and %d", rows, first, mine, self)
	}
}

// A reply given up after a part of it went out reached the person: the
// status above it is closed, as by any message after it.
func TestAPartlySentReplyClosesTheStatus(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	r := newStatusRun(t, s, newConversation(t, s, "partly"))
	sent(t, s, r.said(t, "I'll look at the disk.", ""), "M1")
	givenUp(t, s, r.queue(t, "approval", "step", "May I?", `{"requests":[]}`), 1)
	if got, ok := openOf(t, s, r.step(t, "Using `Bash`…")); ok {
		t.Errorf("open = %+v, want none: part of the approval reached the person", got)
	}
}
