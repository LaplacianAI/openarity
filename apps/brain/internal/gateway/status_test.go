package gateway

import (
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// editor is a relay that edits a run's status: a status posted is "post:"
// and its lines, landed as "M1"; an edit is "edit <ref>:" and its lines,
// refused as not editable when the receiver answers 409. full makes a status
// of more lines than that too long for one message; a message opened before
// stale is past its time, refused by EditStatus itself.
type editor struct {
	*relay
	full  int
	stale time.Time
	edits []string
	ats   []time.Time
}

func (*editor) Name() string { return "relay" }

func linesOf(st *Status) string {
	ls := make([]string, len(st.Lines))
	for i, l := range st.Lines {
		ls[i] = l.Text
		if l.By != "" {
			ls[i] = l.By + ">" + l.Text
		}
	}
	return strings.Join(ls, "|")
}

func (e *editor) Reply(ch Channel, out Outbound, creds Credentials, now time.Time) ([]OutboundRequest, error) {
	whole := out.Status != nil && (e.full == 0 || len(out.Status.Lines) <= e.full)
	if whole {
		out.Text = "post:" + linesOf(out.Status)
	}
	reqs, err := e.relay.Reply(ch, out, creds, now)
	for i := range reqs {
		reqs[i].Posted = func([]byte) string { return "M1" }
	}
	if whole && len(reqs) > 0 {
		reqs[0].StatusDrawn = true
	}
	return reqs, err
}

func (e *editor) EditStatus(ch Channel, open OpenMessage, out Outbound, _ Credentials, _ time.Time) (OutboundRequest, error) {
	e.ats = append(e.ats, open.At)
	if open.At.Before(e.stale) {
		return OutboundRequest{}, ErrNotEditable
	}
	if e.full > 0 && len(out.Status.Lines) > e.full {
		return OutboundRequest{}, ErrStatusFull
	}
	e.edits = append(e.edits, open.Ref)
	return OutboundRequest{
		URL: ch.ReplyURL, Body: []byte("edit " + open.Ref + ":" + linesOf(out.Status)),
		Refused: func(status int, _ []byte) error {
			if status == http.StatusConflict {
				return ErrNotEditable
			}
			return errors.New("refused")
		},
	}, nil
}

func newEditing(t *testing.T) (*sending, *editor) {
	t.Helper()
	ed := &editor{relay: &relay{}}
	s := newSending(t, ed)
	return s, ed
}

// statusRow is a step queued at id, as the sender claims it.
func statusRow(url string, id int64) db.ClaimDueRepliesRow {
	row := dueEvent(url, 1, int32(id))
	row.ID = id
	return row
}

// A run's first line posts its status message, with every line queued
// after it: those rows go with it, sent as the message it landed in.
func TestAStatusStartsAsAPostCarryingWhatIsQueued(t *testing.T) {
	t.Parallel()

	s, ed := newEditing(t)
	rcv := newReceiver(t, http.StatusOK)
	s.store.due = []db.ClaimDueRepliesRow{statusRow(rcv.URL, 10)}
	s.store.lines = map[[2]int64][]db.StatusLinesRow{{10, 10}: {
		{ID: 10, Text: "I'll look at the disk.", Status: "pending"},
		{ID: 11, Text: "Using `Bash`…", Status: "pending", Step: true},
		{ID: 12, Text: "researcher: found it", Detail: []byte(`{"by":"researcher"}`), Status: "pending"},
	}}
	if _, err := s.sender.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := rcv.bodies; !slices.Equal(got, []string{"post:I'll look at the disk.|Using `Bash`…|researcher>found it"}) {
		t.Errorf("sent %q, want one post of every line", got)
	}
	if len(ed.edits) != 0 {
		t.Errorf("edited %v with no message open", ed.edits)
	}
	if p := s.store.parts; len(p) != 1 || p[0].PostedRef == nil || *p[0].PostedRef != "M1" {
		t.Errorf("parts %+v, want one landed at M1", p)
	}
	if c := s.store.statusSent; len(c) != 1 || !slices.Equal(c[0].Ids, []int64{11, 12}) || c[0].PostedRef == nil || *c[0].PostedRef != "M1" {
		t.Errorf("carried %+v, want 11 and 12 sent as M1", c)
	}
	if len(s.store.sent) != 1 || s.store.sent[0].ID != 10 {
		t.Errorf("sent marks %+v, want the row itself", s.store.sent)
	}
}

// A line with a message open edits it to show every line from its first,
// landed where the message is: nothing new is posted.
func TestALaterLineEditsTheOpenStatus(t *testing.T) {
	t.Parallel()

	s, ed := newEditing(t)
	rcv := newReceiver(t, http.StatusOK)
	s.store.due = []db.ClaimDueRepliesRow{statusRow(rcv.URL, 12)}
	s.store.open = map[int64]db.OpenStatusRow{12: {Ref: "M1", FirstID: 10, OpenMs: 90_000}}
	s.store.lines = map[[2]int64][]db.StatusLinesRow{{12, 10}: {
		{ID: 10, Text: "I'll look at the disk.", Status: "sent"},
		{ID: 11, Text: "Using `Bash`…", Status: "sent", Step: true},
		{ID: 12, Text: "Using `read_logs`…", Status: "pending", Step: true},
	}}
	if _, err := s.sender.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := rcv.bodies; !slices.Equal(got, []string{"edit M1:I'll look at the disk.|Using `Bash`…|Using `read_logs`…"}) {
		t.Errorf("sent %q, want one edit of M1 with every line", got)
	}
	if p := s.store.parts; len(p) != 1 || p[0].PostedRef == nil || *p[0].PostedRef != "M1" {
		t.Errorf("parts %+v, want the edit landed at M1", p)
	}
	if len(s.store.statusSent) != 0 {
		t.Errorf("carried %+v, want nothing: no row was queued after it", s.store.statusSent)
	}
	if len(ed.outs) != 0 {
		t.Errorf("posted %d messages, want none", len(ed.outs))
	}
	// Posted 90 s ago by the store's clock is 90 s before now on this one.
	if len(ed.ats) != 1 || time.Since(ed.ats[0]) < 90*time.Second || time.Since(ed.ats[0]) > 100*time.Second {
		t.Errorf("edit told the message opened at %v, want 90 s ago", ed.ats)
	}
}

// An edit the platform refuses, the message gone or past editing, one the
// provider knows is past its time, or a status past one message, posts a new
// message of the lines from this row.
func TestAStatusThatCannotBeEditedStartsAnew(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		answers []int
		full    int
		stale   bool
		want    []string
	}{
		"refused":       {answers: []int{http.StatusConflict}, want: []string{"edit M1:one|two", "post:two"}},
		"full":          {full: 1, want: []string{"post:two"}},
		"past its time": {stale: true, want: []string{"post:two"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, ed := newEditing(t)
			ed.full = tc.full
			open := db.OpenStatusRow{Ref: "M1", FirstID: 10}
			if tc.stale {
				// Posted a minute ago: before the editor's line.
				open.OpenMs, ed.stale = 60_000, time.Now()
			}
			rcv := newReceiver(t, http.StatusOK)
			rcv.answers = tc.answers
			s.store.due = []db.ClaimDueRepliesRow{statusRow(rcv.URL, 11)}
			s.store.open = map[int64]db.OpenStatusRow{11: open}
			s.store.lines = map[[2]int64][]db.StatusLinesRow{
				{11, 10}: {{ID: 10, Text: "one", Status: "sent"}, {ID: 11, Text: "two", Status: "pending"}},
				{11, 11}: {{ID: 11, Text: "two", Status: "pending"}},
			}
			if _, err := s.sender.Drain(t.Context()); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(rcv.bodies, tc.want) {
				t.Errorf("sent %q, want %q", rcv.bodies, tc.want)
			}
			if len(s.store.sent) != 1 || len(s.store.retried) != 0 {
				t.Errorf("sent %+v, retried %+v; want sent once", s.store.sent, s.store.retried)
			}
		})
	}
}

// Any other failure of an edit is retried as any reply is, not posted anew.
func TestAFailedEditIsRetried(t *testing.T) {
	t.Parallel()

	s, _ := newEditing(t)
	rcv := newReceiver(t, http.StatusInternalServerError)
	s.store.due = []db.ClaimDueRepliesRow{statusRow(rcv.URL, 11)}
	s.store.open = map[int64]db.OpenStatusRow{11: {Ref: "M1", FirstID: 10}}
	s.store.lines = map[[2]int64][]db.StatusLinesRow{{11, 10}: {{ID: 11, Text: "two", Status: "pending"}}}
	if _, err := s.sender.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(rcv.bodies) != 1 || len(s.store.retried) != 1 || len(s.store.sent) != 0 {
		t.Errorf("sent %q, retried %d, marked %d; want one edit, retried", rcv.bodies, len(s.store.retried), len(s.store.sent))
	}
}

// What is not a status row, or a provider that edits nothing, is sent as a
// message a row, as before.
func TestOnlyAStatusRowOnAnEditorIsAStatus(t *testing.T) {
	t.Parallel()

	t.Run("a surface", func(t *testing.T) {
		t.Parallel()
		s, ed := newEditing(t)
		rcv := newReceiver(t, http.StatusOK)
		row := statusRow(rcv.URL, 10)
		row.Detail = []byte(`{"surface":{"version":"v0.9"}}`)
		s.store.due = []db.ClaimDueRepliesRow{row}
		s.store.open = map[int64]db.OpenStatusRow{10: {Ref: "M1", FirstID: 9}}
		if _, err := s.sender.Drain(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(ed.edits) != 0 || len(ed.outs) != 1 || ed.outs[0].Status != nil {
			t.Errorf("edits %v, outs %+v; want one message of its own", ed.edits, ed.outs)
		}
	})
	t.Run("a provider that edits nothing", func(t *testing.T) {
		t.Parallel()
		s := newSending(t)
		rcv := newReceiver(t, http.StatusOK)
		s.store.due = []db.ClaimDueRepliesRow{statusRow(rcv.URL, 10)}
		s.store.open = map[int64]db.OpenStatusRow{10: {Ref: "M1", FirstID: 9}}
		if _, err := s.sender.Drain(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(s.relay.outs) != 1 || s.relay.outs[0].Status != nil || rcv.bodies[0] != "Using `read_logs`…" {
			t.Errorf("outs %+v, sent %q; want the row's own line", s.relay.outs, rcv.bodies)
		}
	})
}

// A status post cut short, its first part sent, resumes posting: it is not
// turned into an edit of some other message.
func TestAStatusPostCutShortResumesAsAPost(t *testing.T) {
	t.Parallel()

	s, ed := newEditing(t)
	ed.parts = 2
	rcv := newReceiver(t, http.StatusOK)
	row := statusRow(rcv.URL, 11)
	row.PartsSent = 1
	s.store.due = []db.ClaimDueRepliesRow{row}
	s.store.open = map[int64]db.OpenStatusRow{11: {Ref: "M0", FirstID: 9}}
	// Queued since the first part went: drawn by nothing yet.
	s.store.lines = map[[2]int64][]db.StatusLinesRow{{11, 11}: {
		{ID: 11, Text: "two", Status: "pending"}, {ID: 12, Text: "three", Status: "pending"},
	}}
	if _, err := s.sender.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(ed.edits) != 0 || !slices.Equal(rcv.bodies, []string{"post:two|three #2"}) {
		t.Errorf("edits %v, sent %q; want the second part alone", ed.edits, rcv.bodies)
	}
	if len(s.store.statusSent) != 0 || len(s.store.sent) != 1 {
		t.Errorf("carried %+v, sent %+v; want the row alone sent, the row queued since left to send itself", s.store.statusSent, s.store.sent)
	}
}

// A status past one message is posted as this row's line alone, so the rows
// queued after it, whose lines it does not carry, are left to send
// themselves.
func TestAStatusPastOnePostLeavesItsBurstPending(t *testing.T) {
	t.Parallel()

	s, ed := newEditing(t)
	ed.full = 1
	rcv := newReceiver(t, http.StatusOK)
	s.store.due = []db.ClaimDueRepliesRow{statusRow(rcv.URL, 10)}
	s.store.lines = map[[2]int64][]db.StatusLinesRow{{10, 10}: {
		{ID: 10, Text: "Using `read_logs`…", Status: "pending", Step: true},
		{ID: 11, Text: "two", Status: "pending"},
		{ID: 12, Text: "three", Status: "pending"},
	}}
	if _, err := s.sender.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rcv.bodies, []string{"Using `read_logs`…"}) {
		t.Errorf("sent %q, want the row's own line", rcv.bodies)
	}
	if len(s.store.statusSent) != 0 {
		t.Errorf("carried %+v, want none: their lines were not drawn", s.store.statusSent)
	}
}

// A status names its last steps and counts the earlier ones; what the run
// said stays whole and in order.
func TestAStatusNamesItsLastSteps(t *testing.T) {
	t.Parallel()

	st := Status{Lines: []StatusLine{
		{Text: "a", Step: true},
		{Text: "I'll look."},
		{Text: "b", Step: true},
		{Text: "c", Step: true},
		{Text: "d", Step: true},
		{By: "researcher", Text: "found it"},
		{Text: "e", Step: true},
	}}
	if got := st.Steps(); got != "+2 steps · c · d · e" {
		t.Errorf("Steps = %q", got)
	}
	if got := st.Said(); !reflect.DeepEqual(got, []StatusLine{{Text: "I'll look."}, {By: "researcher", Text: "found it"}}) {
		t.Errorf("Said = %+v", got)
	}
	for _, tc := range []struct {
		n    int
		want string
	}{{0, ""}, {1, "s"}, {3, "s · s · s"}, {4, "+1 step · s · s · s"}} {
		var ls []StatusLine
		for range tc.n {
			ls = append(ls, StatusLine{Text: "s", Step: true})
		}
		if got := (Status{Lines: ls}).Steps(); got != tc.want {
			t.Errorf("%d steps = %q, want %q", tc.n, got, tc.want)
		}
	}
}

// A status row is a step or words, never a surface; a delegate's line is
// its name and its words, and only rows queued after this one are carried.
func TestStatusRowsAndTheirLines(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		kind   string
		detail string
		want   bool
	}{
		{"event", "", true},
		{"event", `{"by":"researcher"}`, true},
		{"event", `{"surface":{"version":"v0.9"}}`, false},
		{"answer", "", false},
		{"approval", "", false},
	} {
		if got := isStatus(tc.kind, []byte(tc.detail)); got != tc.want {
			t.Errorf("isStatus(%s, %s) = %v", tc.kind, tc.detail, got)
		}
	}
	lines, carried := statusLines([]db.StatusLinesRow{
		{ID: 9, Text: "x", Status: "pending"},
		{ID: 10, Text: "researcher: found it", Detail: []byte(`{"by":"researcher"}`), Status: "sent"},
		{ID: 11, Text: "y", Status: "pending", Step: true},
		{ID: 12, Text: "z", Status: "failed"},
	}, 10)
	want := []StatusLine{{Text: "x"}, {By: "researcher", Text: "found it"}, {Text: "y", Step: true}, {Text: "z"}}
	if !reflect.DeepEqual(lines, want) || !slices.Equal(carried, []int64{11}) {
		t.Errorf("lines %+v carried %v; want %+v and [11]", lines, carried, want)
	}
}
