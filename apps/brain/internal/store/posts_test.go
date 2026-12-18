package store

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// postsOf counts the posts a run kept.
func postsOf(t *testing.T, s *Store, run uuid.UUID) int {
	t.Helper()
	return scalar[int](t, s, `SELECT count(*) FROM posts WHERE run_id = $1`, run)
}

// finishCancelled ends a run as cancelled with words in its output, as a
// worker stopped mid-answer would, and returns the follow-up it carried on
// with, if any.
func finishCancelled(t *testing.T, s *Store, run uuid.UUID, worker string) uuid.UUID {
	t.Helper()
	half := "B is cheaper, but"
	n, followUp, err := s.FinishRunWithEvent(t.Context(),
		db.FinishRunParams{ID: run, Worker: worker, Status: "cancelled", Output: &half},
		db.AppendRunEventParams{RunID: run, Kind: "finished", Payload: []byte(`{"status":"cancelled"}`), Worker: worker})
	if err != nil || n != 1 {
		t.Fatalf("FinishRunWithEvent(cancelled) = %d, %v; want the run ended", n, err)
	}
	return followUp
}

func posted(t *testing.T, s *Store, run db.Run, worker, kind, text string) int32 {
	t.Helper()
	seq, err := s.AppendPostEvent(t.Context(), db.AppendRunEventParams{
		RunID: run.ID, Worker: worker, Kind: "said", Payload: []byte(`{"text":"` + text + `"}`),
	}, kind, text)
	if err != nil {
		t.Fatalf("AppendPostEvent: %v", err)
	}
	return seq
}

// A post is written with its event and carries the event's place in the
// session's order and the run's agent, so the conversation and the stream
// agree on where it was said.
func TestAPostIsKeptWithItsEventUnderItsNumber(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.say(t, s, "is the export late?", false)
	r := createRun(t, s, f.runFixture)
	claim(t, s, r.ID, "w1")

	seq := posted(t, s, r, "w1", "said", "looking into it")

	posts, err := s.ListSessionPosts(t.Context(), f.session)
	if err != nil {
		t.Fatalf("ListSessionPosts: %v", err)
	}
	if len(posts) != 1 {
		t.Fatalf("posts = %+v; want the one", posts)
	}
	p := posts[0]
	at := scalar[int64](t, s, `SELECT session_seq FROM run_events WHERE run_id = $1 AND seq = $2`, r.ID, seq)
	if p.SessionSeq != at || p.EventSeq != seq || p.RunID != r.ID {
		t.Errorf("post at %d for event %d of %s; want %d for event %d of %s", p.SessionSeq, p.EventSeq, p.RunID, at, seq, r.ID)
	}
	if p.Kind != "said" || p.Text != "looking into it" || p.AgentName != r.AgentName || p.AgentID == nil || *p.AgentID != f.agent {
		t.Errorf("post = %+v; want what the run's agent said", p)
	}
	if got := scalar[int64](t, s, `SELECT event_seq FROM sessions WHERE id = $1`, f.session); got != at {
		t.Errorf("the session's counter is %d after the post; want %d, moved once for the event", got, at)
	}
}

// A worker that lost its run writes neither the event nor its post, as for
// any event: the caller is told the run is gone.
func TestAWorkerThatLostItsRunWritesNoPost(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	r := createRun(t, s, f.runFixture)
	claim(t, s, r.ID, "w1")

	_, err := s.AppendPostEvent(t.Context(), db.AppendRunEventParams{
		RunID: r.ID, Worker: "w2", Kind: "said", Payload: []byte(`{"text":"stale"}`),
	}, "said", "stale")
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("err = %v; want no row, a run this worker does not hold", err)
	}
	if n := postsOf(t, s, r.ID); n != 0 {
		t.Errorf("%d posts from a worker that lost the run", n)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'said'`, r.ID); n != 0 {
		t.Errorf("%d said events from a worker that lost the run", n)
	}
}

// The answer is a post numbered as the run's finished event; an answer that
// is only [silent] says nothing, and is none.
func TestAnAnswerIsAPostAndASilentOneIsNot(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	answers := createRun(t, s, f.runFixture)
	claim(t, s, answers.ID, "w1")
	f.ended(t, s, answers, "w1", "succeeded", "B is cheaper")
	quiet := createRun(t, s, f.runFixture)
	claim(t, s, quiet.ID, "w1")
	f.ended(t, s, quiet, "w1", "succeeded", "  [silent]\n")

	posts, err := s.ListSessionPosts(t.Context(), f.session)
	if err != nil {
		t.Fatalf("ListSessionPosts: %v", err)
	}
	if len(posts) != 1 || posts[0].RunID != answers.ID || posts[0].Kind != "answer" || posts[0].Text != "B is cheaper" {
		t.Fatalf("posts = %+v; want the one answer, and nothing for the silent run", posts)
	}
	finished := scalar[int64](t, s, `SELECT session_seq FROM run_events WHERE run_id = $1 AND kind = 'finished'`, answers.ID)
	if posts[0].SessionSeq != finished {
		t.Errorf("the answer is at %d; want %d, its finished event's place", posts[0].SessionSeq, finished)
	}
}

// A run that ends cancelled keeps no answer, even with words in its output:
// it was stopped on purpose and answers nothing. With no cancel asked for
// first, everything it was sent is dropped and ended as read by it, and that
// comes before its finished event.
func TestACancelledRunKeepsNoAnswer(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "cancelled-answer")
	root := c.working(t, s, "m1")
	sent := c.says(t, s, "m2", "stop that")
	if err := s.MarkMessageAsks(t.Context(), db.MarkMessageAsksParams{MessageID: sent, RunID: root.ID}); err != nil {
		t.Fatal(err)
	}
	steerTree(t, s, root, "stop that")

	followUp := finishCancelled(t, s, root.ID, "w-1")
	if followUp != uuid.Nil {
		t.Fatalf("follow-up %v; want nothing carried on", followUp)
	}
	if got := postsOf(t, s, root.ID); got != 0 {
		t.Errorf("a cancelled run kept %d posts; want none", got)
	}
	if by := readerOf(t, s, sent); by == nil || *by != root.ID {
		t.Errorf("the message is read by %v, want the cancelled run", by)
	}
	kinds := eventKinds(t, s, root.ID)
	if len(kinds) < 2 || kinds[len(kinds)-2] != "consumed" || kinds[len(kinds)-1] != "finished" {
		t.Errorf("the run's last events are %q, want consumed then finished", kinds)
	}
}

// A message sent after the cancel was asked for goes to a follow-up, and the
// cancelled run still keeps no answer: the follow-up answers in its place.
func TestACancelledRunThatCarriesOnKeepsNoAnswer(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "cancelled-carry-on")
	root := c.working(t, s, "m1")
	if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	backdateCancel(t, s, root.ID, cancelledAgo)
	after := c.says(t, s, "m2", "do the summary instead")
	if err := s.MarkMessageAsks(t.Context(), db.MarkMessageAsksParams{MessageID: after, RunID: root.ID}); err != nil {
		t.Fatal(err)
	}
	key := steerTree(t, s, root, "do the summary instead")

	followUp := finishCancelled(t, s, root.ID, "w-1")
	if followUp == uuid.Nil {
		t.Fatal("no follow-up for the later message")
	}
	if got := postsOf(t, s, root.ID); got != 0 {
		t.Errorf("the cancelled run kept %d posts; want none", got)
	}
	if got := postsOf(t, s, followUp); got != 0 {
		t.Errorf("the follow-up holds %d posts before it has run; want none", got)
	}
	if by := readerOf(t, s, after); by == nil || *by != followUp {
		t.Errorf("the later message is read by %v, want the follow-up", by)
	}
	if r := statusOf(t, s, followUp); r.Input != "do the summary instead" {
		t.Errorf("the follow-up's input is %q, want the later message", r.Input)
	}
	if replies := repliesOf(t, s, root.ID); replies != 0 {
		t.Errorf("the cancelled run wrote %d replies, want none", replies)
	}
	// The run has no delegate, so the message was steered to the run itself,
	// under its transcript's key.
	if got := steersAt(t, s, key); len(got) != 0 {
		t.Errorf("%s still holds %q", key, got)
	}
}

// Outside a channel the same holds: a run cancelled with a delegate's later
// message unread carries on in a follow-up of its own kind, and neither keeps
// an answer. Its delegate ends first, as a cancel ends a tree, and hands the
// message up. Outside a channel FinishRunWithEvent carries on a cancelled run
// by the same call as any other ended run, so this pins the outcome (a
// follow-up, and no answer kept), not the branch that led to it.
func TestACancelledRunThatCarriesOnOutsideAChannelKeepsNoAnswer(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	root := createRun(t, s, f.runFixture)
	claim(t, s, root.ID, "w1")
	child := mustStartChild(t, s, root, f.agent, "c1")
	if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	backdateCancel(t, s, root.ID, cancelledAgo)
	addSteer(t, s, child.ID, "do the summary instead")
	if followUp := endRun(t, s, child.ID, "cancelled"); followUp != uuid.Nil {
		t.Fatalf("the delegate started follow-up %s; a delegate hands its messages up", followUp)
	}

	followUp := finishCancelled(t, s, root.ID, "w1")
	if followUp == uuid.Nil {
		t.Fatal("no follow-up for the later message")
	}
	if got := postsOf(t, s, root.ID); got != 0 {
		t.Errorf("the cancelled run kept %d posts; want none", got)
	}
	if got := postsOf(t, s, followUp); got != 0 {
		t.Errorf("the follow-up holds %d posts before it has run; want none", got)
	}
	r := statusOf(t, s, followUp)
	if r.Input != "do the summary instead" || r.ReplyToChannel || r.Transcript == nil || *r.Transcript != *root.Transcript {
		t.Errorf("the follow-up is %q (channel %v, transcript %s), want the later message, in the same transcript",
			r.Input, r.ReplyToChannel, deref(r.Transcript))
	}
	for _, k := range []string{child.ID.String(), *root.Transcript} {
		if got := steersAt(t, s, k); len(got) != 0 {
			t.Errorf("%s still holds %q", k, got)
		}
	}
}

// A run that succeeds with a delegate's message still unread keeps its
// answer at its finished event and carries on: a follow-up answers the
// message.
func TestAnAnswerIsKeptWhenTheRunCarriesOn(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	root := createRun(t, s, f.runFixture)
	claim(t, s, root.ID, "w1")
	child := mustStartChild(t, s, root, f.agent, "c1")
	addSteer(t, s, child.ID, "and the refund?")

	answer := "B is cheaper"
	n, followUp, err := s.FinishRunWithEvent(t.Context(),
		db.FinishRunParams{ID: root.ID, Worker: "w1", Status: "succeeded", Output: &answer},
		db.AppendRunEventParams{RunID: root.ID, Kind: "finished", Payload: []byte(`{"status":"succeeded"}`), Worker: "w1"})
	if err != nil || n != 1 {
		t.Fatalf("FinishRunWithEvent = %d, %v", n, err)
	}
	if followUp == uuid.Nil {
		t.Fatal("no follow-up run for the delegate's unread message")
	}
	posts, err := s.ListSessionPosts(t.Context(), f.session)
	if err != nil {
		t.Fatalf("ListSessionPosts: %v", err)
	}
	if len(posts) != 1 || posts[0].RunID != root.ID || posts[0].Kind != db.PostAnswer || posts[0].Text != answer {
		t.Fatalf("posts = %+v; want the run's answer", posts)
	}
	finished := scalar[int64](t, s, `SELECT session_seq FROM run_events WHERE run_id = $1 AND kind = 'finished'`, root.ID)
	if posts[0].SessionSeq != finished {
		t.Errorf("the answer is at %d; want %d, its finished event's place", posts[0].SessionSeq, finished)
	}
	if r := statusOf(t, s, followUp); !strings.Contains(r.Input, "and the refund?") {
		t.Errorf("the follow-up's input is %q, want the message", r.Input)
	}
}

// What agents do in a conversation does not move it up the list: a post, an
// answer, the follow-up it carries on with, and a run started into it later
// all leave last_message_at where a person last put it.
func TestAgentsLeaveASessionWhereItWas(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.say(t, s, "is the export late?", false)
	before := backdateSession(t, s, f.session, aDay)

	root := createRun(t, s, f.runFixture)
	claim(t, s, root.ID, "w1")
	child := mustStartChild(t, s, root, f.agent, "c1")
	addSteer(t, s, child.ID, "and the refund?")
	posted(t, s, root, "w1", db.PostSaid, "looking into it")
	f.ended(t, s, root, "w1", "succeeded", "B is cheaper")
	later := beside(t, s, f.runFixture)
	claim(t, s, later.ID, "w2")
	posted(t, s, later, "w2", db.PostSaid, "and again")

	if n := scalar[int](t, s, `SELECT count(*) FROM runs WHERE session_id = $1 AND parent_run_id IS NULL`, f.session); n != 3 {
		t.Fatalf("%d top-level runs; want 3, the follow-up among them", n)
	}
	if got := scalar[time.Time](t, s, `SELECT last_message_at FROM sessions WHERE id = $1`, f.session); !got.Equal(before) {
		t.Errorf("last_message_at = %v; want %v, unmoved by what agents did", got, before)
	}
}

// The conversation read back names who said each line: a person, the run's
// own agent, and a delegate under its own agent's name.
func TestHistoryNamesEveryAgentThatPosted(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "Priya", "", "compare A and B")
	root := createRun(t, s, f.runFixture)
	claim(t, s, root.ID, "w1")
	posted(t, s, root, "w1", "said", "asking pricing")
	pricing := insertAgent(t, s, f.team, "pricing")
	child := mustStartChild(t, s, root, pricing, "c1")
	posted(t, s, child, "w1", "said", "B by 12%")
	f.ended(t, s, child, "w1", "succeeded", "CHILD'S OUTPUT")
	f.ended(t, s, root, "w1", "succeeded", "B is cheaper")

	rows, err := s.ListSessionHistory(t.Context(), db.ListSessionHistoryParams{SessionID: f.session, Before: 1 << 62, PageSize: 10})
	if err != nil {
		t.Fatalf("ListSessionHistory: %v", err)
	}
	var got []string
	for _, r := range rows {
		got = append(got, r.Agent+"|"+r.Who+"|"+r.Text)
	}
	want := []string{
		root.AgentName + "|" + root.AgentName + "|B is cheaper",
		child.AgentName + "|" + child.AgentName + "|B by 12%",
		root.AgentName + "|" + root.AgentName + "|asking pricing",
		"|Priya|compare A and B",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("history =\n%q\nwant\n%q", got, want)
	}
	if child.AgentName == root.AgentName {
		t.Fatal("the delegate must be another agent for this test to mean anything")
	}
	if rows[0].AgentID == nil || root.AgentID == nil || *rows[0].AgentID != *root.AgentID || rows[3].AgentID != nil {
		t.Errorf("agent ids = %v, %v; want the root's agent on its answer and none on a person's message", rows[0].AgentID, rows[3].AgentID)
	}
}

// A post longer than MaxPost keeps MaxPost bytes at most, cut on a
// character, and the run keeps the whole answer.
func TestALongPostIsCutOnACharacter(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	r := createRun(t, s, f.runFixture)
	claim(t, s, r.ID, "w1")
	long := strings.Repeat("x", MaxPost-1) + strings.Repeat("é", 2000)
	f.ended(t, s, r, "w1", "succeeded", long)

	posts, err := s.ListSessionPosts(t.Context(), f.session)
	if err != nil {
		t.Fatalf("ListSessionPosts: %v", err)
	}
	if len(posts) != 1 {
		t.Fatalf("posts = %d; want the answer", len(posts))
	}
	got := posts[0].Text
	if len(got) > MaxPost || !utf8.ValidString(got) || !strings.HasPrefix(long, got) || len(got) < MaxPost-1 {
		t.Errorf("the post kept %d bytes (valid %v); want the most of %d that ends on a character",
			len(got), utf8.ValidString(got), MaxPost)
	}
	if n := scalar[int](t, s, `SELECT length(output) FROM runs WHERE id = $1`, r.ID); n != utf8.RuneCountInString(long) {
		t.Errorf("the run kept %d characters of its answer; want all %d", n, utf8.RuneCountInString(long))
	}
}

// A post for an event that is not there is an error, never a post quietly
// lost while its event commits.
func TestAPostWithNoEventIsAnError(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	r := createRun(t, s, f.runFixture)

	err := s.InTx(t.Context(), func(q *db.Queries) error {
		return insertPost(t.Context(), q, r.ID, 999, db.PostSaid, "nowhere")
	})
	if err == nil {
		t.Fatal("a post for no event was written without an error")
	}
	if n := postsOf(t, s, r.ID); n != 0 {
		t.Errorf("%d posts for no event", n)
	}
}

// The kinds the brain writes are the kinds the table allows, all of them.
func TestPostKindsAreTheTablesKinds(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	def := scalar[string](t, s, `SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = 'posts_kind_known'`)
	if n := strings.Count(def, "'"); n != 2*len(db.PostKinds) {
		t.Errorf("the CHECK names %d kinds; the brain names %d: %s", n/2, len(db.PostKinds), def)
	}
	for _, k := range db.PostKinds {
		if !strings.Contains(def, "'"+k+"'") {
			t.Errorf("kind %q is not in the CHECK: %s", k, def)
		}
	}
}

// The sessions list takes only as much of a long post as its preview shows.
func TestTheListTakesAPreviewOfALongPost(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	r := createRun(t, s, f.runFixture)
	claim(t, s, r.ID, "w1")
	f.ended(t, s, r, "w1", "succeeded", strings.Repeat("é", 70_000))

	rows, err := s.ListSessionsByTeam(t.Context(), db.ListSessionsByTeamParams{TeamID: f.team, PageSize: 10, Moderator: true})
	if err != nil {
		t.Fatalf("ListSessionsByTeam: %v", err)
	}
	if len(rows) != 1 || rows[0].LastPostSeq == nil || utf8.RuneCountInString(rows[0].LastPost) != 141 {
		t.Fatalf("rows = %d; want the session, with 141 characters of its post", len(rows))
	}
}

// A conversation's posts leave with it.
func TestPostsLeaveWithTheirSession(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	r := createRun(t, s, f.runFixture)
	claim(t, s, r.ID, "w1")
	posted(t, s, r, "w1", "said", "hello")

	if _, err := s.pool.Exec(t.Context(), `DELETE FROM sessions WHERE id = $1`, f.session); err != nil {
		t.Fatalf("deleting the session: %v", err)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM posts WHERE session_id = $1`, f.session); n != 0 {
		t.Errorf("%d posts outlived their session", n)
	}
}

// 20261231090000_add_posts.sql and its backfill; indexRepliesSession is the
// migration before.
const (
	indexRepliesSession = 20261230090000
	addPosts            = 20261231090000
	backfillPosts       = 20261231090100
)

// What agents said before the table is recovered where the event holds it:
// a reply, a question, and a top-level answer that said something. A
// delegate's answer, a silent one, a blank reply and a shown block are not.
// Run again, the backfill adds only what is missing. Rolled back, the table
// and the view go; migrated again, the same posts come back.
func TestPostsAreBackfilledAndRollBack(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), indexRepliesSession); err != nil {
		t.Fatalf("UpTo(%d): %v", indexRepliesSession, err)
	}
	f := rawStreamFixture(t, s)
	root := rawRun(t, s, f.runFixture, "session:"+f.session.String())
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET status = 'running', worker = 'w1',
		heartbeat_at = now(), started_at = now() WHERE id = $1`, root); err != nil {
		t.Fatal(err)
	}
	child := f.child(root, "c1")
	child.status, child.worker, child.heartbeat = "running", ptr("w1"), true
	mustInsertRun(t, s, child)
	quiet := rawRun(t, s, f.runFixture, "session:"+f.session.String())
	event := func(run uuid.UUID, kind, payload string) {
		t.Helper()
		if _, err := s.pool.Exec(t.Context(), `INSERT INTO run_events (run_id, seq, kind, payload)
			SELECT $1, coalesce(max(seq), 0) + 1, $2, $3 FROM run_events WHERE run_id = $1`, run, kind, payload); err != nil {
			t.Fatalf("event %s: %v", kind, err)
		}
	}
	event(root, "said", `{"text":"on it"}`)
	event(root, "said", `{"text":"  \n"}`)
	event(root, "asked", `{"question":"which region?"}`)
	event(root, "ui", `{"spec":{}}`)
	event(child.id, "finished", `{"status":"succeeded"}`)
	event(root, "finished", `{"status":"succeeded"}`)
	event(quiet, "finished", `{"status":"succeeded"}`)
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET status = 'succeeded', finished_at = now(), output = 'eu-west' WHERE id = $1`, root); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET status = 'succeeded', finished_at = now(), output = 'CHILD' WHERE id = $1`, child.id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET status = 'succeeded', finished_at = now(), output = '[silent]' WHERE id = $1`, quiet); err != nil {
		t.Fatal(err)
	}

	want := []string{"said:on it", "asked:which region?", "answer:eu-west"}
	read := func() []string {
		t.Helper()
		rows, err := s.pool.Query(t.Context(), `SELECT kind || ':' || text FROM posts ORDER BY session_seq`)
		if err != nil {
			t.Fatalf("reading posts: %v", err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if _, err := p.UpTo(t.Context(), backfillPosts); err != nil {
		t.Fatalf("UpTo(%d): %v", backfillPosts, err)
	}
	if got := read(); !slices.Equal(got, want) {
		t.Fatalf("backfilled = %q; want %q", got, want)
	}

	// An older brain's event written after the backfill, with no post: the
	// backfill run again finds it and adds nothing else.
	if _, err := s.pool.Exec(t.Context(), `DELETE FROM posts WHERE kind = 'asked'`); err != nil {
		t.Fatal(err)
	}
	downTo(t, s, addPosts)
	if _, err := p.UpTo(t.Context(), backfillPosts); err != nil {
		t.Fatalf("running the backfill again: %v", err)
	}
	if got := read(); !slices.Equal(got, want) {
		t.Fatalf("backfilled again = %q; want %q", got, want)
	}

	downTo(t, s, indexRepliesSession)
	if n := scalar[int](t, s, `SELECT count(*) FROM information_schema.tables
		WHERE table_name IN ('posts', 'conversation')`); n != 0 {
		t.Errorf("%d of the table and view are left after the rollback", n)
	}

	if _, err := p.UpTo(t.Context(), backfillPosts); err != nil {
		t.Fatalf("migrating again: %v", err)
	}
	if got := read(); !slices.Equal(got, want) {
		t.Errorf("migrated again = %q; want %q", got, want)
	}
}

// rawStreamFixture is newStreamFixture for a migration test at an older
// schema: the dashboard channel and the conversation are read and written
// without the generated queries, which name every column of the newest one.
func rawStreamFixture(t *testing.T, s *Store) streamFixture {
	t.Helper()
	team := mustCreate(t, s, "platform "+uuid.NewString()[:8])
	ch := scalar[uuid.UUID](t, s, `SELECT id FROM channels WHERE team_id = $1 AND provider = 'dashboard'`, team.ID)
	session := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind)
		VALUES ($1, $2, 'u:k', 'direct') RETURNING id`, team.ID, ch)
	return streamFixture{
		runFixture: runFixture{team: team.ID, session: session, agent: insertAgent(t, s, team.ID, "triage")},
		channel:    ch,
	}
}
