package runtime

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A person who may approve their own is asked in the conversation, in the
// agent's words and the brain's footer, keyed by the waiting event.
func TestAWaitingRunAsksItsPersonInTheirConversation(t *testing.T) {
	a := waitingIn(t, "member", false)

	seq := a.park(t, "I'd like to open an issue about the full disk. OK?")
	if seq == 0 {
		t.Fatal("no prompt was queued")
	}

	got := a.prompts(t)
	if len(got) != 1 {
		t.Fatalf("%d prompts, want 1", len(got))
	}
	p := got[0]
	if p.seq == nil || *p.seq != seq {
		t.Errorf("the prompt is keyed %v, want the waiting event %d", p.seq, seq)
	}
	if !strings.HasPrefix(p.text, "I'd like to open an issue about the full disk. OK?\n\n") {
		t.Errorf("the prompt does not begin with the agent's words: %q", p.text)
	}
	if !strings.Contains(p.text, "create_issue on github · reply yes 7K2F or no 7K2F") {
		t.Errorf("the footer does not say how to answer: %q", p.text)
	}
	want := approval.PromptRequest{ID: a.req.ID.String(), Code: "7K2F", Tool: "github__create_issue", Summary: "title: Disk full", Ask: true}
	if r := p.detail.Requests; len(r) != 1 || r[0].ID != want.ID || r[0].Code != want.Code || !r[0].Ask || r[0].Summary != want.Summary {
		t.Errorf("the prompt's requests are %+v, want %+v", r, want)
	}
	// The agent's words apart from the footer, for a platform to draw them.
	if p.detail.Said != "I'd like to open an issue about the full disk. OK?" {
		t.Errorf("the prompt's words are %q, want the agent's alone", p.detail.Said)
	}
	// A tap that answers the request finds the prompt the tapped message
	// showed, by where it was posted, to redraw it.
	// Posted as the sender posts it: claimed, then its first part marked sent
	// with where it landed, as the provider's Posted read it.
	claimed, err := a.store.ClaimDueReplies(t.Context(), db.ClaimDueRepliesParams{LeaseSeconds: 60, BatchSize: 10})
	if err != nil {
		t.Fatalf("claim the prompt: %v", err)
	}
	var channel uuid.UUID
	for _, r := range claimed {
		if r.Kind != "approval" {
			continue
		}
		posted := "C1:1.000001"
		if n, err := a.store.ReplyPartSent(t.Context(), db.ReplyPartSentParams{ID: r.ID, Attempts: r.Attempts, PartsSent: 1, PostedRef: &posted}); err != nil || n != 1 {
			t.Fatalf("mark the prompt sent: %d, %v", n, err)
		}
		channel = r.ChannelID
	}
	if channel == uuid.Nil {
		t.Fatalf("claimed %d replies, none the prompt", len(claimed))
	}
	// A later prompt lists the request again, posted as another message.
	if _, err := a.raw.Exec(t.Context(), `
		INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, detail, posted_ref, event_seq)
		SELECT team_id, run_id, session_id, channel_id, kind, 'asked again', detail, 'C1:2.000002', event_seq + 1
		FROM replies WHERE run_id = $1 AND kind = 'approval'`, a.run.RootRunID); err != nil {
		t.Fatalf("ask again: %v", err)
	}
	lookup := func(channel uuid.UUID, posted, approvalID string) (db.GetApprovalPromptRow, error) {
		return a.store.GetApprovalPrompt(t.Context(), db.GetApprovalPromptParams{
			ChannelID: channel, PostedRef: posted, RunID: a.run.RootRunID, ApprovalID: approvalID,
		})
	}
	for posted, want := range map[string]string{"C1:1.000001": p.text, "C1:2.000002": "asked again"} {
		if row, err := lookup(channel, posted, a.req.ID.String()); err != nil || row.Text != want {
			t.Errorf("the prompt posted as %s = %q, %v; want %q", posted, row.Text, err, want)
		}
	}
	// Two prompts kept as one message, which Slack never does, give the
	// newest, not either.
	if _, err := a.raw.Exec(t.Context(), `
		INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, detail, posted_ref, event_seq)
		SELECT team_id, run_id, session_id, channel_id, kind, 'newest', detail, posted_ref, event_seq + 1
		FROM replies WHERE run_id = $1 AND kind = 'approval' AND posted_ref = 'C1:2.000002'`, a.run.RootRunID); err != nil {
		t.Fatalf("keep a third: %v", err)
	}
	if row, err := lookup(channel, "C1:2.000002", a.req.ID.String()); err != nil || row.Text != "newest" {
		t.Errorf("two prompts as one message = %q, %v; want the newest", row.Text, err)
	}
	for name, miss := range map[string]func() error{
		"another request": func() error { _, err := lookup(channel, "C1:1.000001", uuid.NewString()); return err },
		"another message": func() error { _, err := lookup(channel, "C1:3.000003", a.req.ID.String()); return err },
		"another channel": func() error { _, err := lookup(uuid.New(), "C1:1.000001", a.req.ID.String()); return err },
	} {
		if err := miss(); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s: %v, want no prompt", name, err)
		}
	}
}

// An agent that says nothing before a call that asks still has its prompt
// laid out: the line the text opens with is kept as its words.
func TestAPromptWithNoWordsIsStillLaidOut(t *testing.T) {
	a := waitingIn(t, "member", false)
	a.park(t, "  ")

	p := a.prompts(t)[0]
	if p.detail.Said != approval.Said("") || !strings.HasPrefix(p.text, approval.Said("")+"\n\n") {
		t.Errorf("said %q, text %q; want the text's opening line as its words", p.detail.Said, p.text)
	}
}

// Someone who may not approve their own, or a request a rule wants someone
// else to answer, is told an approver was asked: no code reaches the chat.
func TestARequestForAnApproverIsOnlySaidToHaveGoneToOne(t *testing.T) {
	for name, c := range map[string]struct {
		role         string
		requireOther bool
	}{
		"a guest":            {role: "guest"},
		"someone else's eye": {role: "admin", requireOther: true},
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, c.role, c.requireOther)
			a.park(t, "I need an approver's OK to open the issue.")

			p := a.prompts(t)[0]
			if strings.Contains(p.text, "7K2F") || !strings.Contains(p.text, "sent to an approver") {
				t.Errorf("the prompt says %q", p.text)
			}
			if r := p.detail.Requests[0]; r.Ask || r.Code != "" {
				t.Errorf("the request carries %+v, want no code and not asked here", r)
			}
		})
	}
}

// A run whose requests were all answered before it parked goes straight back
// to the queue: there is nothing to ask, so no prompt.
func TestARunAnsweredBeforeItParksAsksNothing(t *testing.T) {
	a := waitingIn(t, "member", false)
	a.exec(t, `UPDATE approvals SET status = 'approved', decided_at = now(), decided_via = 'dashboard', decided_by = $2, decision_scope = 'once' WHERE id = $1`,
		a.req.ID, a.user)
	said := "I'd like to open an issue."
	mustPark(t, a.store, a.parking(said), true)
	if got := a.prompts(t); len(got) != 0 {
		t.Errorf("%d prompts for a run with nothing to ask", len(got))
	}
}

// A delegate's words are its report to the agent that asked it, never a
// message in the conversation: a delegate parks and stays parked for its
// parent, and only the top of the tree asks.
func TestADelegateThatParksAsksNothing(t *testing.T) {
	a := waitingIn(t, "member", false)
	child := a.delegate(t)
	if _, err := a.store.InsertApproval(t.Context(), db.InsertApprovalParams{
		TeamID: a.run.TeamID, RunID: child, RootRunID: a.run.ID, CallID: "c2", Tool: "mail__send", Class: "write",
		Arguments: []byte(`{}`), Code: "9ABC", RequestedFor: &a.user, ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("InsertApproval: %v", err)
	}

	said := "the refund needs an OK"
	if err := parkChild(t.Context(), a.store, a.parkingOf(child, said)); err != nil {
		t.Fatalf("a delegate's park: %v", err)
	}
	if got := a.runStatus(t, child); got != "waiting" {
		t.Errorf("the delegate is %s; want waiting for its parent", got)
	}
	if got := a.output(t, child); got == nil || *got != said {
		t.Errorf("the delegate's output %v; want what it said, %q", got, said)
	}
	if got := a.waitingEvents(t, child); got != 1 {
		t.Errorf("%d waiting events; want one", got)
	}
	if got := a.prompts(t); len(got) != 0 {
		t.Errorf("%d prompts from a delegate", len(got))
	}
	if got := a.replies(t, child); got != 0 {
		t.Errorf("%d replies queued for the delegate itself; want none", got)
	}
}

// A run that answers no channel (the dashboard's, the API's) parks as before
// and writes no prompt.
func TestARunThatAnswersNoChannelAsksNothingInOne(t *testing.T) {
	a := waitingIn(t, "member", false)
	a.exec(t, `UPDATE runs SET reply_to_channel = false WHERE id = $1`, a.run.ID)
	if seq := a.park(t, "OK to open it?"); seq != 0 {
		t.Errorf("a run that answers no channel queued prompt %d", seq)
	}
	if got := a.prompts(t); len(got) != 0 {
		t.Errorf("%d prompts", len(got))
	}
}

// A custom channel with no reply URL has nowhere to post a prompt: the run
// parks and nothing is queued to be given up.
func TestARunOnAChannelWithNowhereToReplyAsksNothingInIt(t *testing.T) {
	a := waitingIn(t, "member", false)
	a.exec(t, `
		UPDATE channels SET provider = 'custom', reply_url = NULL
		WHERE id = (SELECT channel_id FROM sessions WHERE id = $1)`, a.run.SessionID)
	if seq := a.park(t, "OK to open it?"); seq != 0 {
		t.Errorf("a channel with nowhere to post queued prompt %d", seq)
	}
	if got := a.prompts(t); len(got) != 0 {
		t.Errorf("%d prompts", len(got))
	}
}

// The final answer is still the run's one answer: a prompt does not take its
// place, and a run that asks twice asks twice.
func TestAPromptIsNotTheRunsAnswer(t *testing.T) {
	a := waitingIn(t, "member", false)
	first := a.park(t, "OK to open it?")
	a.exec(t, `
		UPDATE runs SET status = 'running', worker = $2, heartbeat_at = now(), waiting_since = NULL WHERE id = $1`,
		a.run.ID, worker)
	second := a.park(t, "Still waiting on that OK.")
	if second == 0 || second == first {
		t.Fatalf("the second park's prompt is named by event %d after %d; want one of its own", second, first)
	}
	if got := a.prompts(t); len(got) != 2 {
		t.Fatalf("%d prompts, want 2", len(got))
	}
	a.exec(t, `
		INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text)
		SELECT r.team_id, r.id, r.session_id, s.channel_id, 'answer', 'Done.'
		FROM runs r JOIN sessions s ON s.id = r.session_id WHERE r.id = $1`, a.run.ID)
}

// A prompt is sent as soon as the park commits, kicked by its waiting event
// as a step is: kicked by the run, it would take the run's own kick, and the
// answer that follows would wait for the sweep.
func TestAParkKicksItsPromptByItsWaitingEvent(t *testing.T) {
	a := waitingIn(t, "member", false)
	e := a.executor(nil)

	if err := e.park(t.Context(), a.run, Lineage{Worker: worker}, "OK to open the issue?", waitsForPerson); err != nil {
		t.Fatalf("park: %v", err)
	}

	p := a.prompts(t)
	if len(p) != 1 || p[0].seq == nil {
		t.Fatalf("prompts %+v", p)
	}
	if seqs := e.kicked(); len(seqs) != 1 || seqs[0] != *p[0].seq {
		t.Errorf("kicked %v, want the waiting event %d", seqs, *p[0].seq)
	}
}

// A run that asks with nothing to say sends its requests under the brain's
// opening line, never the line saying it waits for room, and keeps no
// output.
func TestARunThatSaysNothingAsItAsksSendsOnlyTheRequests(t *testing.T) {
	a := waitingIn(t, "member", false)
	if seq := a.park(t, " "); seq == 0 {
		t.Fatal("asked nothing; want the request asked")
	}
	p := a.prompts(t)
	if len(p) != 1 || len(p[0].detail.Requests) != 1 || p[0].detail.Requests[0].ID != a.req.ID.String() {
		t.Fatalf("prompts %+v; want one carrying the request", p)
	}
	if strings.Contains(p[0].text, waitingQuietly) {
		t.Errorf("the prompt %q says it waits for room; want only the requests", p[0].text)
	}
	if out := a.output(t, a.run.ID); out != nil {
		t.Errorf("the run's output %q; want none, it said nothing", *out)
	}
}
