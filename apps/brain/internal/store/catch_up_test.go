package store

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func catchUpOf(t *testing.T, s *Store, run uuid.UUID) ([]string, int64) {
	t.Helper()
	rows, err := s.CatchUp(t.Context(), db.CatchUpParams{RunID: run, MaxRows: 400})
	if err != nil {
		t.Fatalf("CatchUp: %v", err)
	}
	var got []string
	var total int64
	for _, r := range rows {
		mark := ""
		if r.Mine {
			mark = " (mine)"
		}
		got = append(got, r.Who+mark+": "+r.Text)
		total = r.Total
	}
	return got, total
}

// worked claims a run and gives it its place in its transcript, as a run
// that starts work does: only such a run is a previous run to a catch-up.
func worked(t *testing.T, s *Store, id uuid.UUID, worker string) {
	t.Helper()
	claim(t, s, id, worker)
	if err := s.SetTranscriptFrom(t.Context(), db.SetTranscriptFromParams{ID: id, Position: 0}); err != nil {
		t.Fatalf("SetTranscriptFrom: %v", err)
	}
}

// A run is caught up on what was said since its agent last worked in the
// conversation: other people's messages and other agents' posts since its
// agent's previous run there was made, never what that run already saw. An
// agent new to the conversation reads it from the start.
func TestACatchUpIsWhatWasSaidSinceTheAgentLastWorkedHere(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "Priya", "", "compare A and B")
	first := createRun(t, s, f.runFixture)
	worked(t, s, first.ID, "w1")
	posted(t, s, first, "w1", "said", "looking")
	f.ended(t, s, first, "w1", "succeeded", "A is cheaper")
	f.sayAs(t, s, "Raj", "", "over a year?")
	other := beside(t, s, f.runFixture)
	worked(t, s, other.ID, "w2")
	f.ended(t, s, other, "w2", "succeeded", "B over a year")
	f.sayAs(t, s, "Priya", "", "so which?")

	next := createRun(t, s, f.runFixture)
	got, total := catchUpOf(t, s, next.ID)
	want := []string{"Priya: so which?", other.AgentName + ": B over a year", "Raj: over a year?"}
	if !slices.Equal(got, want) || total != 3 {
		t.Errorf("catch-up = %q (total %d), want %q: since the agent's last run, newest first", got, total, want)
	}

	stranger := runOf(t, s, f.runFixture, insertAgent(t, s, f.team, "auditor"))
	got, total = catchUpOf(t, s, stranger.ID)
	if total != 6 || len(got) != 6 || got[5] != "Priya: compare A and B" {
		t.Errorf("a new agent's catch-up = %q (total %d); want the whole conversation", got, total)
	}
}

// channelRunFor starts a channel run in the fixture's conversation for a
// message said there.
func channelRunFor(t *testing.T, s *Store, f streamFixture, message uuid.UUID) db.Run {
	t.Helper()
	r, err := s.CreateChannelRun(t.Context(), db.CreateChannelRunParams{
		ID: uuid.New(), TeamID: f.team, SessionID: f.session, Input: "the question", MessageID: &message,
	})
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	return r
}

// A run's own message is its input, not its catch-up.
func TestACatchUpLeavesOutTheRunsOwnMessage(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "Priya", "", "earlier")
	r := channelRunFor(t, s, f, f.say(t, s, "the question", true))

	if got, total := catchUpOf(t, s, r.ID); !slices.Equal(got, []string{"Priya: earlier"}) || total != 1 {
		t.Errorf("catch-up = %q (total %d), want only what came before it", got, total)
	}
}

// A message the run took as its input is its input; one another agent's run
// took is not this one's, so it stays.
func TestACatchUpLeavesOutWhatTheRunTook(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	other := beside(t, s, f.runFixture)
	theirs := f.say(t, s, "for the other agent", true)
	if _, err := s.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: other.ID, Only: &theirs}); err != nil {
		t.Fatal(err)
	}
	taken := f.say(t, s, "and this too", true)
	r := channelRunFor(t, s, f, f.say(t, s, "the question", true))
	if _, err := s.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: r.ID, Only: &taken}); err != nil {
		t.Fatal(err)
	}

	if got, total := catchUpOf(t, s, r.ID); len(got) != 1 || !strings.HasSuffix(got[0], ": for the other agent") || total != 1 {
		t.Errorf("catch-up = %q (total %d), want only the message the other agent took", got, total)
	}
}

// A message after the run was made reaches it as a steer, so its catch-up
// leaves it out.
func TestACatchUpLeavesOutWhatCameAfterTheRunWasMade(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "Priya", "", "before")
	r := createRun(t, s, f.runFixture)
	f.sayAs(t, s, "Raj", "", "a steer, later")

	if got, total := catchUpOf(t, s, r.ID); !slices.Equal(got, []string{"Priya: before"}) || total != 1 {
		t.Errorf("catch-up = %q (total %d), want only what came before it", got, total)
	}
}

// What was said while the agent's previous run worked, and never reached it,
// is in its next catch-up: chatter nobody asked anything of, and another
// agent's post. What that run took as a steer, and what it posted, are in
// its transcript and not.
func TestACatchUpHasWhatThePreviousRunNeverRead(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	first := createRun(t, s, f.runFixture)
	worked(t, s, first.ID, "w1")
	f.sayAs(t, s, "Raj", "", "chatter while it worked")
	steer := f.say(t, s, "a steer it read", true)
	if _, err := s.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: first.ID, Only: &steer}); err != nil {
		t.Fatal(err)
	}
	other := beside(t, s, f.runFixture)
	worked(t, s, other.ID, "w2")
	posted(t, s, other, "w2", "said", "another agent meanwhile")
	posted(t, s, first, "w1", "said", "its own post")
	f.ended(t, s, first, "w1", "succeeded", "its answer")

	got, total := catchUpOf(t, s, createRun(t, s, f.runFixture).ID)
	want := []string{other.AgentName + ": another agent meanwhile", "Raj: chatter while it worked"}
	if !slices.Equal(got, want) || total != 2 {
		t.Errorf("catch-up = %q (total %d), want %q", got, total, want)
	}
}

// A run resumed after a crash is caught up again without what it posted
// itself before the crash, nor what its delegates did.
func TestACatchUpLeavesOutTheRunsOwnTree(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "Priya", "", "before")
	r := createRun(t, s, f.runFixture)
	worked(t, s, r.ID, "w1")
	posted(t, s, r, "w1", "said", "on it")
	child := mustStartChild(t, s, r, insertAgent(t, s, f.team, "pricing"), "c1")
	posted(t, s, child, "w1", "said", "B by 12%")

	if got, _ := catchUpOf(t, s, r.ID); !slices.Equal(got, []string{"Priya: before"}) {
		t.Errorf("catch-up = %q, want none of the run's own tree", got)
	}
}

// runBefore makes a top-level run of f's agent on the session's own
// transcript, the shape runs had before each run kept its own, and reads it
// back.
func runBefore(t *testing.T, s *Store, f runFixture) db.Run {
	t.Helper()
	id := rawRun(t, s, f, "session:"+f.session.String())
	r, err := s.GetRun(t.Context(), id)
	if err != nil {
		t.Fatalf("GetRun(%s): %v", id, err)
	}
	return r
}

// legacy makes a run one from before transcripts were kept: it has none.
func legacy(t *testing.T, s *Store, r db.Run) {
	t.Helper()
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET transcript = NULL WHERE id = $1`, r.ID); err != nil {
		t.Fatalf("make run %s a legacy one: %v", r.ID, err)
	}
}

// legacyDone is legacy for a run that has ended.
func legacyDone(t *testing.T, s *Store, r db.Run) {
	t.Helper()
	legacy(t, s, r)
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE id = $1`, r.ID); err != nil {
		t.Fatalf("end legacy run %s: %v", r.ID, err)
	}
}

// A run with no transcript, from before they were kept, is caught up on the
// whole conversation: it has no run before it on its transcript.
func TestACatchUpWithNoTranscriptIsTheWholeConversation(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "Priya", "", "first")
	old := runBefore(t, s, f.runFixture)
	legacyDone(t, s, old)
	f.sayAs(t, s, "Raj", "", "second")
	r := runBefore(t, s, f.runFixture)
	legacy(t, s, r)

	if got, total := catchUpOf(t, s, r.ID); !slices.Equal(got, []string{"Raj: second", "Priya: first"}) || total != 2 {
		t.Errorf("catch-up = %q (total %d), want the whole conversation", got, total)
	}
}

// Another run with no transcript is not on this one's: what it took and
// what it posted stay in the catch-up.
func TestACatchUpWithNoTranscriptKeepsWhatOtherSuchRunsRead(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	old := runBefore(t, s, f.runFixture)
	claim(t, s, old.ID, "w1")
	took := f.say(t, s, "the old run's question", true)
	if _, err := s.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: old.ID, Only: &took}); err != nil {
		t.Fatal(err)
	}
	posted(t, s, old, "w1", "said", "the old run's post")
	legacyDone(t, s, old)
	r := runBefore(t, s, f.runFixture)
	legacy(t, s, r)

	got, total := catchUpOf(t, s, r.ID)
	if total != 2 || len(got) != 2 || !strings.HasSuffix(got[0], ": the old run's post") || !strings.HasSuffix(got[1], ": the old run's question") {
		t.Errorf("catch-up = %q (total %d), want the old run's question and post", got, total)
	}
}

// What was sent to a run that was cancelled before it read it is ended
// with the run, so no run answers it; the agent's next run is still caught
// up on it.
func TestACatchUpHasWhatACancelledRunNeverRead(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	first := createRun(t, s, f.runFixture)
	worked(t, s, first.ID, "w1")
	f.say(t, s, "one more thing", true)
	if _, err := s.RequestRunCancel(t.Context(), first.ID); err != nil {
		t.Fatalf("RequestRunCancel: %v", err)
	}
	f.ended(t, s, first, "w1", "cancelled", "")
	var taker *uuid.UUID
	if err := s.pool.QueryRow(t.Context(), `SELECT consumed_by FROM messages WHERE session_id = $1 AND text = 'one more thing'`, f.session).Scan(&taker); err != nil || taker == nil || *taker != first.ID {
		t.Fatalf("the message's taker = %v (%v), want the cancelled run", taker, err)
	}

	got, total := catchUpOf(t, s, createRun(t, s, f.runFixture).ID)
	if len(got) != 1 || !strings.HasSuffix(got[0], ": one more thing") || total != 1 {
		t.Errorf("catch-up = %q (total %d), want what the cancelled run never read", got, total)
	}
}

// A steer the cancelled run read before it stopped is in its transcript and
// in the next catch-up too: shown twice rather than lost with the ones it
// never read.
func TestACatchUpShowsASteerACancelledRunReadAgain(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	first := createRun(t, s, f.runFixture)
	worked(t, s, first.ID, "w1")
	read := f.say(t, s, "a steer it read", true)
	if _, err := s.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: first.ID, Only: &read}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RequestRunCancel(t.Context(), first.ID); err != nil {
		t.Fatalf("RequestRunCancel: %v", err)
	}
	f.ended(t, s, first, "w1", "cancelled", "")

	got, _ := catchUpOf(t, s, createRun(t, s, f.runFixture).ID)
	if len(got) != 1 || !strings.HasSuffix(got[0], ": a steer it read") {
		t.Errorf("catch-up = %q, want the steer the cancelled run read", got)
	}
}

// A run that failed started, so it is the previous run: what came before it
// was its catch-up's.
func TestACatchUpCountsAFailedRunAsThePreviousOne(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "Raj", "", "before the failed run")
	first := createRun(t, s, f.runFixture)
	worked(t, s, first.ID, "w1")
	f.sayAs(t, s, "Priya", "", "while it worked")
	f.ended(t, s, first, "w1", "failed", "")

	got, total := catchUpOf(t, s, createRun(t, s, f.runFixture).ID)
	if !slices.Equal(got, []string{"Priya: while it worked"}) || total != 1 {
		t.Errorf("catch-up = %q (total %d), want only what came after the failed run was made", got, total)
	}
}

// A run cancelled while queued never read anything, so it is no previous
// run: the next one is caught up since the run before it.
func TestACatchUpSkipsARunCancelledWhileQueued(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	first := createRun(t, s, f.runFixture)
	worked(t, s, first.ID, "w1")
	f.ended(t, s, first, "w1", "succeeded", "done")
	f.sayAs(t, s, "Raj", "", "before the cancelled run")
	queued := createRun(t, s, f.runFixture)
	cancelled, err := s.RequestRunCancel(t.Context(), queued.ID)
	if err != nil {
		t.Fatalf("RequestRunCancel: %v", err)
	}
	if cancelled.Status != "cancelled" || cancelled.TranscriptFrom != nil {
		t.Fatalf("the queued run is %s with a place %v; want cancelled with none", cancelled.Status, cancelled.TranscriptFrom)
	}
	f.sayAs(t, s, "Priya", "", "after it")

	got, total := catchUpOf(t, s, createRun(t, s, f.runFixture).ID)
	if want := []string{"Priya: after it", "Raj: before the cancelled run"}; !slices.Equal(got, want) || total != 2 {
		t.Errorf("catch-up = %q (total %d), want %q", got, total, want)
	}
}

// A post made after a run was made, while it waited, is the next run's to be
// caught up on, not this one's too.
func TestACatchUpLeavesOutPostsAfterTheRunWasMade(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	r := createRun(t, s, f.runFixture)
	other := beside(t, s, f.runFixture)
	claim(t, s, other.ID, "w2")
	posted(t, s, other, "w2", "said", "while it waited")
	if got, total := catchUpOf(t, s, r.ID); len(got) != 0 || total != 0 {
		t.Errorf("catch-up = %q (total %d), want nothing made after the run", got, total)
	}

	worked(t, s, r.ID, "w1")
	f.ended(t, s, r, "w1", "succeeded", "done")
	if got, _ := catchUpOf(t, s, createRun(t, s, f.runFixture).ID); !slices.Equal(got, []string{other.AgentName + ": while it waited"}) {
		t.Errorf("next catch-up = %q, want the post", got)
	}
}

// The window is closed at the previous run's making and open at this run's:
// a line made the moment the previous run was is this catch-up's, one made
// the moment this run was is not, and a microsecond either side of each
// falls as it should, a message by when it was received and a post by when
// it was made.
func TestACatchUpWindowsToTheMicrosecond(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	prev := createRun(t, s, f.runFixture)
	worked(t, s, prev.ID, "w1")
	f.ended(t, s, prev, "w1", "succeeded", "done")
	other := beside(t, s, f.runFixture)
	claim(t, s, other.ID, "w2")
	edges := map[string]string{
		"before prev": "-1 microsecond", "at prev": "0", "after prev": "1 microsecond",
		"before run": "1 hour - 1 microsecond", "at run": "1 hour", "after run": "1 hour 1 microsecond",
	}
	for edge := range edges {
		f.sayAs(t, s, "Priya", "", "m "+edge)
		posted(t, s, other, "w2", "said", "p "+edge)
	}
	next := createRun(t, s, f.runFixture)

	const t0 = "2030-01-01 00:00:00+00"
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET created_at = $2::timestamptz WHERE id = $1`, prev.ID, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET created_at = $2::timestamptz + interval '1 hour' WHERE id = $1`, next.ID, t0); err != nil {
		t.Fatal(err)
	}
	for edge, off := range edges {
		if _, err := s.pool.Exec(t.Context(), `UPDATE messages SET received_at = $2::timestamptz + $3::interval WHERE session_id = $1 AND text = 'm ' || $4`, f.session, t0, off, edge); err != nil {
			t.Fatal(err)
		}
		if _, err := s.pool.Exec(t.Context(), `UPDATE posts SET created_at = $2::timestamptz + $3::interval WHERE session_id = $1 AND text = 'p ' || $4`, f.session, t0, off, edge); err != nil {
			t.Fatal(err)
		}
	}

	got, total := catchUpOf(t, s, next.ID)
	slices.Sort(got)
	want := []string{
		other.AgentName + ": p after prev", other.AgentName + ": p at prev", other.AgentName + ": p before run",
		"Priya: m after prev", "Priya: m at prev", "Priya: m before run",
	}
	slices.Sort(want)
	if !slices.Equal(got, want) || total != 6 {
		t.Errorf("catch-up = %q (total %d), want %q", got, total, want)
	}
}

// A run that is not there has no catch-up, and asking is no error.
func TestACatchUpOfNoRunIsNothing(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	if got, total := catchUpOf(t, s, uuid.New()); len(got) != 0 || total != 0 {
		t.Errorf("catch-up = %q (total %d), want nothing", got, total)
	}
}

// Two runs of the agent made at the same instant are ordered by id: the
// later is caught up since the earlier, which is a window of nothing, and
// the earlier has none before it.
func TestACatchUpOrdersRunsMadeAtOneInstantById(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "Priya", "", "before both")
	a := createRun(t, s, f.runFixture)
	worked(t, s, a.ID, "w1")
	f.ended(t, s, a, "w1", "succeeded", "done")
	b := createRun(t, s, f.runFixture)
	worked(t, s, b.ID, "w2")
	f.ended(t, s, b, "w2", "succeeded", "done")
	if _, err := s.pool.Exec(t.Context(), `
		UPDATE runs SET created_at = '2030-01-01 00:00:00+00' WHERE id = ANY($1::uuid[]);
	`, []uuid.UUID{a.ID, b.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `
		UPDATE messages SET received_at = '2029-12-31 23:59:59+00' WHERE session_id = $1`, f.session); err != nil {
		t.Fatal(err)
	}
	first, later := a, b
	if later.ID.String() < first.ID.String() {
		first, later = later, first
	}
	if got, total := catchUpOf(t, s, later.ID); len(got) != 0 || total != 0 {
		t.Errorf("the later run's catch-up = %q (total %d), want nothing", got, total)
	}
	if got, _ := catchUpOf(t, s, first.ID); !slices.Equal(got, []string{"Priya: before both"}) {
		t.Errorf("the earlier run's catch-up = %q, want the whole conversation", got)
	}
}

// A run that is not there has nobody in its conversation, and asking is no
// error.
func TestParticipantsOfNoRunIsNobody(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	rows, err := s.Participants(t.Context(), db.ParticipantsParams{RunID: uuid.New(), PerKind: 20, Window: 5000})
	if err != nil || len(rows) != 0 {
		t.Errorf("Participants = %v, %v; want none and no error", rows, err)
	}
}

// A name keeps how it was written through the store: the catch-up and who
// is here read it back with its non-joiner.
func TestACatchUpReadsANameAsItWasStored(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "نیم\u200cرخ", "", "salaam")
	r := createRun(t, s, f.runFixture)
	if got, _ := catchUpOf(t, s, r.ID); !slices.Equal(got, []string{"نیم\u200cرخ: salaam"}) {
		t.Errorf("catch-up = %q, want the name with its non-joiner", got)
	}
	rows, err := s.Participants(t.Context(), db.ParticipantsParams{RunID: r.ID, PerKind: 20, Window: 5000})
	if err != nil || len(rows) != 1 || rows[0].Name != "نیم\u200cرخ" {
		t.Errorf("Participants = %+v, %v; want the name with its non-joiner", rows, err)
	}
}

// At most 400 rows come back, the newest, and total says how many there are.
func TestACatchUpReturnsTheNewest400AndHowManyThereAre(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	user := mustUser(t, s)
	if _, err := s.pool.Exec(t.Context(), `
		INSERT INTO messages (channel_id, session_id, user_id, external_id, text, sender_name, received_at)
		SELECT $1, $2, $3, 'bulk-' || g, 'line ' || g, 'Raj', now() - make_interval(secs => 1000 - g)
		FROM generate_series(1, 450) g`, f.channel, f.session, user); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BackfillSession(t.Context(), f.session); err != nil {
		t.Fatalf("BackfillSession: %v", err)
	}
	r := createRun(t, s, f.runFixture)

	got, total := catchUpOf(t, s, r.ID)
	if len(got) != 400 || total != 450 || got[0] != "Raj: line 450" || got[399] != "Raj: line 51" {
		t.Errorf("catch-up: %d rows (total %d), newest %q, oldest %q; want 400 of 450, line 450 down to 51",
			len(got), total, firstText(got), lastText(got))
	}
}

func firstText(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func lastText(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[len(s)-1]
}

// What the run's own agent posted, as a delegate in another agent's run, is
// marked its own.
func TestACatchUpMarksTheAgentsOwnPosts(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	root := beside(t, s, f.runFixture)
	claim(t, s, root.ID, "w1")
	child := mustStartChild(t, s, root, f.agent, "c1")
	posted(t, s, child, "w1", "said", "from me, delegated")
	posted(t, s, root, "w1", "said", "from the other")

	got, _ := catchUpOf(t, s, createRun(t, s, f.runFixture).ID)
	want := []string{root.AgentName + ": from the other", child.AgentName + " (mine): from me, delegated"}
	if !slices.Equal(got, want) {
		t.Errorf("catch-up = %q, want %q", got, want)
	}
}

// Who is here: the people who wrote and the agents that posted, newest
// first, at most as many of each as asked with how many there are, and the
// run's own agent marked, the built-in orchestrator by what it is rather
// than by its name.
func TestParticipantsAreWhoWroteAndPosted(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	for _, name := range []string{"Asha", "Priya", "Raj"} {
		f.sayAs(t, s, name, "", "hello from "+name)
	}
	hub := hubRun(t, s, f.runFixture)
	claim(t, s, hub.ID, "w1")
	posted(t, s, hub, "w1", "said", "on it")
	f.ended(t, s, hub, "w1", "succeeded", "done")
	named := insertAgent(t, s, f.team, "orchestrator")
	impostor := runOf(t, s, f.runFixture, named)
	claim(t, s, impostor.ID, "w2")
	f.ended(t, s, impostor, "w2", "succeeded", "me too")

	next := hubRun(t, s, f.runFixture)
	rows, err := s.Participants(t.Context(), db.ParticipantsParams{RunID: next.ID, PerKind: 2, Window: 5000})
	if err != nil {
		t.Fatalf("Participants: %v", err)
	}
	var got []string
	for _, r := range rows {
		mark := ""
		if r.Mine {
			mark = "*"
		}
		got = append(got, r.Kind+":"+r.Name+mark+":"+string(rune('0'+r.Total)))
	}
	want := []string{"person:Raj:3", "person:Priya:3", "agent:orchestrator:2", "agent:orchestrator*:2"}
	if !slices.Equal(got, want) {
		t.Errorf("participants = %q, want %q: newest first, two of each, the built-in marked and the namesake not", got, want)
	}
}

// Who is here names at most per_kind of each kind and counts them all, and
// leaves out someone who last wrote before the newest 5,000 stream numbers.
func TestParticipantsAreCappedAndRecent(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "Long Gone", "", "hello, long ago")
	if _, err := s.pool.Exec(t.Context(), `UPDATE sessions SET event_seq = event_seq + 5000 WHERE id = $1`, f.session); err != nil {
		t.Fatal(err)
	}
	for i := range 25 {
		f.sayAs(t, s, fmt.Sprintf("person %02d", i), "", "hi")
		other := beside(t, s, f.runFixture)
		claim(t, s, other.ID, "w")
		posted(t, s, other, "w", "said", "hi")
	}

	rows, err := s.Participants(t.Context(), db.ParticipantsParams{RunID: createRun(t, s, f.runFixture).ID, PerKind: 20, Window: 5000})
	if err != nil {
		t.Fatalf("Participants: %v", err)
	}
	kinds := map[string]int{}
	for _, r := range rows {
		kinds[r.Kind]++
		if r.Total != 25 || r.Name == "Long Gone" {
			t.Errorf("participant %s %q of %d; want one of the 25 recent of each kind", r.Kind, r.Name, r.Total)
		}
	}
	if kinds["person"] != 20 || kinds["agent"] != 20 {
		t.Errorf("participants = %v, want 20 of each", kinds)
	}
}

// Lately is a half-open range: someone whose last line is the window's
// oldest stream number is out, and one a number newer is in.
func TestParticipantsWindowEdge(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "Out", "", "on the edge")
	f.sayAs(t, s, "In", "", "just inside")
	r := createRun(t, s, f.runFixture)
	if _, err := s.pool.Exec(t.Context(), `
		UPDATE sessions SET event_seq = (SELECT session_seq FROM messages WHERE session_id = $1 AND text = 'on the edge') + 5000
		WHERE id = $1`, f.session); err != nil {
		t.Fatal(err)
	}

	rows, err := s.Participants(t.Context(), db.ParticipantsParams{RunID: r.ID, PerKind: 20, Window: 5000})
	if err != nil {
		t.Fatalf("Participants: %v", err)
	}
	var names []string
	for _, p := range rows {
		names = append(names, p.Name)
	}
	if !slices.Equal(names, []string{"In"}) {
		t.Errorf("participants = %q, want only the one a number inside the window", names)
	}
}

// The queries read what they are asked for: max_rows lines, still counting
// them all, and who wrote within the newest window stream numbers.
func TestTheCatchUpQueriesHonourTheirLimits(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	for i := range 10 {
		f.sayAs(t, s, fmt.Sprintf("person %d", i), "", "line "+strconv.Itoa(i))
	}
	r := createRun(t, s, f.runFixture)

	rows, err := s.CatchUp(t.Context(), db.CatchUpParams{RunID: r.ID, MaxRows: 3})
	if err != nil {
		t.Fatalf("CatchUp: %v", err)
	}
	if len(rows) != 3 || rows[0].Total != 10 || rows[0].Text != "line 9" {
		t.Errorf("CatchUp with max_rows 3 = %d rows of %d, newest %q; want the newest 3 of 10", len(rows), rowsTotal(rows), newestText(rows))
	}

	who, err := s.Participants(t.Context(), db.ParticipantsParams{RunID: r.ID, PerKind: 20, Window: 3})
	if err != nil {
		t.Fatalf("Participants: %v", err)
	}
	var names []string
	for _, p := range who {
		names = append(names, p.Name)
	}
	if want := []string{"person 9", "person 8", "person 7"}; !slices.Equal(names, want) {
		t.Errorf("Participants with a window of 3 = %q, want %q", names, want)
	}
}

func rowsTotal(rows []db.CatchUpRow) int64 {
	if len(rows) == 0 {
		return 0
	}
	return rows[0].Total
}

func newestText(rows []db.CatchUpRow) string {
	if len(rows) == 0 {
		return ""
	}
	return rows[0].Text
}
