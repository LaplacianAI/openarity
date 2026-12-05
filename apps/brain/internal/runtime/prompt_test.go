package runtime

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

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
	parked, again, _, err := parkAndReply(t.Context(), a.store, parking{runID: a.run.ID, worker: worker, why: waitsForPerson, said: said})
	if err != nil || !parked || again == nil {
		t.Fatalf("park = parked %v, queued %v, %v; want queued again", parked, again, err)
	}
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
	if err := parkChild(t.Context(), a.store, parking{runID: child, worker: worker, why: waitsForPerson, said: said}); err != nil {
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

// A run whose every request was answered before it parked is queued again
// at once, asking nothing; what it said still reaches its conversation,
// whatever the channel's reply mode, keyed by the waiting event and returned
// so it is kicked. The turn it resumes with takes those words as read: in
// the incident they were the summary the person was waiting for.
func TestARunQueuedAgainAtItsParkStillSaysWhatItSaid(t *testing.T) {
	for name, setup := range map[string]func(*testing.T, waitingRun){
		"final":  func(t *testing.T, a waitingRun) { a.replyMode(t, "final") },
		"events": func(t *testing.T, a waitingRun) { a.replyMode(t, "events") },
		"custom with a reply url": func(t *testing.T, a waitingRun) {
			a.channel(t, `provider = 'custom', reply_url = 'https://example.com/hook'`)
		},
		"a schedule's conversation": func(t *testing.T, a waitingRun) { a.scheduled(t) },
		"a watcher's conversation":  func(t *testing.T, a waitingRun) { a.watched(t) },
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			setup(t, a)
			a.answered(t)

			said := "Here is the summary, and a draft reply for you to check."
			parked, again, replied, err := parkAndReply(t.Context(), a.store, parking{runID: a.run.ID, worker: worker, why: waitsForPerson, said: said})
			if err != nil || !parked || again == nil {
				t.Fatalf("park = parked %v, queued %v, %v; want parked and queued again", parked, again, err)
			}
			if replied == 0 {
				t.Error("replied 0; want the waiting event's seq, so the reply is kicked")
			}
			got := a.stepReplies(t)
			if len(got) != 1 {
				t.Fatalf("step replies %+v; want one", got)
			}
			if got[0].text != said {
				t.Errorf("sent %q; want what it said, %q", got[0].text, said)
			}
			if got[0].seq != replied {
				t.Errorf("the reply is named by event %d; want the seq returned, %d", got[0].seq, replied)
			}
			if p := a.prompts(t); len(p) != 0 {
				t.Errorf("%d prompts for a run that waits for nobody", len(p))
			}
		})
	}
}

// What it said that cannot be written fails the park whole: the run is not
// queued without its words, and stays as the worker held it, for the sweep
// to take over.
func TestARunWhoseWordsCannotBeWrittenIsNotQueuedWithoutThem(t *testing.T) {
	const refused = "refused"
	a := waitingIn(t, "member", false)
	a.refuseReplies(t, refused)
	a.answered(t)

	parked, again, replied, err := parkAndReply(t.Context(), a.store, parking{runID: a.run.ID, worker: worker, why: waitsForPerson, said: refused})
	if err == nil {
		t.Fatal("the park succeeded though what it said could not be written")
	}
	if parked || again != nil || replied != 0 {
		t.Errorf("parked %v, queued %v, replied %d with the error; want nothing claimed of a park rolled back", parked, again, replied)
	}
	if got := a.runStatus(t, a.run.ID); got != "running" {
		t.Errorf("the run is %s; want it still running", got)
	}
	if got := a.waitingEvents(t, a.run.ID); got != 0 {
		t.Errorf("%d waiting events kept; want none", got)
	}
	if got := a.replies(t, a.run.ID); got != 0 {
		t.Errorf("%d replies kept; want none", got)
	}
	if got := a.approvalStatus(t); got != "approved" {
		t.Errorf("the request is %s; want it still approved", got)
	}
}

// The executor's park names the run once in what it fails with, so a log
// line reads "parking run <id>: …" and not the id twice: a top-level run
// queued again whose words are refused, one that asks and whose prompt is
// refused, and a delegate whose output is refused.
func TestAParkThatFailsNamesItsRunOnce(t *testing.T) {
	const refused = "refused"
	for name, setup := range map[string]func(*testing.T, waitingRun) db.Run{
		"queued again": func(t *testing.T, a waitingRun) db.Run {
			a.refuseReplies(t, refused)
			a.answered(t)
			return a.run
		},
		"asking": func(t *testing.T, a waitingRun) db.Run {
			a.refuseReplies(t, refused)
			return a.run
		},
		"delegate": func(t *testing.T, a waitingRun) db.Run {
			a.exec(t, `ALTER TABLE runs ADD CONSTRAINT refuse_for_test CHECK (output IS DISTINCT FROM '`+refused+`')`)
			row, err := a.store.GetRun(t.Context(), a.delegate(t))
			if err != nil {
				t.Fatalf("GetRun: %v", err)
			}
			return row
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			row := setup(t, a)

			err := a.executor(nil).park(t.Context(), row, Lineage{Worker: worker}, refused, waitsForPerson)
			if err == nil {
				t.Fatal("the park succeeded though what it said could not be written")
			}
			if !strings.HasPrefix(err.Error(), "parking run "+row.ID.String()+": ") {
				t.Errorf("err %q; want it to start with the run it parks", err)
			}
			if n := strings.Count(err.Error(), row.ID.String()); n != 1 {
				t.Errorf("err %q names the run %d times; want once", err, n)
			}
		})
	}
}

// A park of a run that is gone, deleted with its team while its worker still
// ran it, parks nothing and fails nothing: there is no one left to tell.
func TestAParkOfARunThatIsGoneKeepsNothing(t *testing.T) {
	a := waitingIn(t, "member", false)
	gone := uuid.New()

	parked, again, replied, err := parkAndReply(t.Context(), a.store, parking{runID: gone, worker: worker, why: waitsForPerson, said: "Here is the summary."})
	if err != nil || parked || again != nil || replied != 0 {
		t.Errorf("park = parked %v, queued %v, replied %d, %v; want nothing", parked, again, replied, err)
	}
	if err := parkChild(t.Context(), a.store, parking{runID: gone, worker: worker, why: waitsForPerson, said: "Done looking."}); err != nil {
		t.Errorf("a delegate's park = %v; want nothing", err)
	}
}

// Queued again with nothing to say, or with no conversation to say it in,
// it sends nothing: no line saying it waits, since it doesn't.
func TestARunQueuedAgainAtItsParkWithNothingToSaySendsNothing(t *testing.T) {
	const summary = "Here is the summary."
	for name, c := range map[string]struct {
		said  string
		setup func(*testing.T, waitingRun)
	}{
		"said nothing":    {"", nil},
		"said only space": {" \n ", nil},
		"answers no channel": {summary, func(t *testing.T, a waitingRun) {
			a.exec(t, `UPDATE runs SET reply_to_channel = false WHERE id = $1`, a.run.ID)
		}},
		"custom with no reply url": {summary, func(t *testing.T, a waitingRun) {
			a.channel(t, `provider = 'custom'`)
		}},
		"a conversation of no channel": {summary, func(t *testing.T, a waitingRun) {
			a.exec(t, `UPDATE sessions SET channel_id = NULL, provider_ref = NULL WHERE id = $1`, a.run.SessionID)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			if c.setup != nil {
				c.setup(t, a)
			}
			a.answered(t)

			parked, again, replied, err := parkAndReply(t.Context(), a.store, parking{runID: a.run.ID, worker: worker, why: waitsForPerson, said: c.said})
			if err != nil || !parked || again == nil {
				t.Fatalf("park = parked %v, queued %v, %v; want parked and queued again", parked, again, err)
			}
			if got := a.stepReplies(t); len(got) != 0 {
				t.Errorf("step replies %+v; want none", got)
			}
			if replied != 0 {
				t.Errorf("replied %d; want 0, nothing to kick", replied)
			}
			if out := a.output(t, a.run.ID); strings.TrimSpace(c.said) == "" && out != nil {
				t.Errorf("the run's output %q; want none, it said nothing", *out)
			}
		})
	}
}

// A delegate parks with what it said as its report and is never queued: its
// parent reads those words, so the executor's park sends nothing, kicks
// nothing and enqueues nothing, even with every request of the tree
// answered. One that said nothing keeps no output.
func TestADelegateParkedWithEverythingAnsweredSendsNothing(t *testing.T) {
	for name, said := range map[string]string{"said": "The disk is full of logs.", "said nothing": "", "said only space": " \n "} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			child := a.delegate(t)
			row, err := a.store.GetRun(t.Context(), child)
			if err != nil {
				t.Fatalf("GetRun: %v", err)
			}
			a.answered(t)
			e := a.executor(nil)

			if err := e.park(t.Context(), row, Lineage{Worker: worker}, said, waitsForPerson); err != nil {
				t.Fatalf("park: %v", err)
			}
			if got := a.runStatus(t, child); got != "waiting" {
				t.Errorf("the delegate is %s; want waiting for its parent", got)
			}
			out := a.output(t, child)
			blank := strings.TrimSpace(said) == ""
			switch {
			case blank && out != nil:
				t.Errorf("the delegate's output %q; want none, it said nothing", *out)
			case !blank && (out == nil || *out != said):
				t.Errorf("the delegate's output %v; want what it said, for its parent", out)
			}
			if got := a.replies(t, child); got != 0 {
				t.Errorf("%d replies for a delegate; want none", got)
			}
			if len(e.kicks.seqs) != 0 || len(*e.enqueued) != 0 {
				t.Errorf("kicked %v, enqueued %v; want neither for a delegate", e.kicks.seqs, *e.enqueued)
			}
		})
	}
}

// A delegate no longer its worker's to park is left as it is, waiting event
// and all: another worker took it, it was cancelled while held, or it is no
// delegate at all.
func TestADelegateNoLongerItsWorkersToParkIsLeftAsItIs(t *testing.T) {
	for name, c := range map[string]struct {
		worker string
		root   bool
		setup  func(*testing.T, waitingRun, uuid.UUID)
	}{
		"another worker holds it": {worker: "someone-else"},
		"cancelled while held":    {worker: worker, setup: func(t *testing.T, a waitingRun, id uuid.UUID) { a.cancel(t, id) }},
		"a top-level run":         {worker: worker, root: true},
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			id := a.run.ID
			if !c.root {
				id = a.delegate(t)
			}
			if c.setup != nil {
				c.setup(t, a, id)
			}
			before := a.runStatus(t, id)

			if err := parkChild(t.Context(), a.store, parking{runID: id, worker: c.worker, why: waitsForPerson, said: "Done looking."}); err != nil {
				t.Fatalf("park: %v", err)
			}
			if got := a.runStatus(t, id); got != before {
				t.Errorf("the run is %s; want it left %s", got, before)
			}
			if got := a.waitingEvents(t, id); got != 0 {
				t.Errorf("%d waiting events kept; want none", got)
			}
		})
	}
}

// A park that no longer finds the run its worker's to park sends nothing of
// what it said: another worker took it, or it was cancelled while this one
// still held it. Whoever holds it now decides what is said.
func TestARunNoLongerItsWorkersToParkSaysNothing(t *testing.T) {
	for name, c := range map[string]struct {
		worker string
		setup  func(*testing.T, waitingRun)
	}{
		"another worker holds it": {worker: "someone-else"},
		"cancelled while held":    {worker: worker, setup: func(t *testing.T, a waitingRun) { a.cancel(t, a.run.ID) }},
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			a.answered(t)
			if c.setup != nil {
				c.setup(t, a)
			}
			before := a.runStatus(t, a.run.ID)

			parked, again, replied, err := parkAndReply(t.Context(), a.store, parking{runID: a.run.ID, worker: c.worker, why: waitsForPerson, said: "Here is the summary."})
			if err != nil || parked || again != nil || replied != 0 {
				t.Fatalf("park = parked %v, queued %v, replied %d, %v; want nothing", parked, again, replied, err)
			}
			if got := a.stepReplies(t); len(got) != 0 {
				t.Errorf("step replies %+v; want none", got)
			}
			if got := a.waitingEvents(t, a.run.ID); got != 0 {
				t.Errorf("%d waiting events kept; want none, the park rolled back", got)
			}
			if got := a.runStatus(t, a.run.ID); got != before {
				t.Errorf("the run is %s; want it left %s", got, before)
			}
		})
	}
}

// The executor's park sends what a run queued again at once said right
// away, kicked by its waiting event, and hands the run back to the workers;
// a kick that fails leaves the reply to the sweep and still enqueues it.
func TestAParkQueuedAgainKicksWhatItSaidAndEnqueuesTheRun(t *testing.T) {
	for name, kickErr := range map[string]error{"kicked": nil, "kick fails": errors.New("queue down")} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			a.answered(t)
			e := a.executor(kickErr)

			if err := e.park(t.Context(), a.run, Lineage{Worker: worker}, "Here is the summary.", waitsForPerson); err != nil {
				t.Fatalf("park: %v", err)
			}

			got := a.stepReplies(t)
			if len(got) != 1 {
				t.Fatalf("step replies %+v; want one", got)
			}
			if seqs := e.kicks.seqs; len(seqs) != 1 || seqs[0] != got[0].seq {
				t.Errorf("kicked %v; want the waiting event %d once", seqs, got[0].seq)
			}
			if enqueued := *e.enqueued; len(enqueued) != 1 || enqueued[0] != a.run.ID {
				t.Errorf("enqueued %v; want the run once", enqueued)
			}
		})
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
		t.Fatalf("the second park replied %d after %d; want a prompt of its own", second, first)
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
	k := &stepKicks{}
	e := &Executor{store: a.store, logger: quietLogger(), kickEvent: k.kick}

	if err := e.park(t.Context(), a.run, Lineage{Worker: worker}, "OK to open the issue?", waitsForPerson); err != nil {
		t.Fatalf("park: %v", err)
	}

	p := a.prompts(t)
	if len(p) != 1 || p[0].seq == nil {
		t.Fatalf("prompts %+v", p)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.seqs) != 1 || k.seqs[0] != *p[0].seq {
		t.Errorf("kicked %v, want the waiting event %d", k.seqs, *p[0].seq)
	}
}
