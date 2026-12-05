package runtime

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A run whose every request was answered before it parked is queued again
// at once, asking nothing; what it said still reaches its conversation,
// whatever the channel's reply mode, keyed by the waiting event and returned
// so it is kicked. In the incident those words were the summary the person
// was waiting for.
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
			after, err := parkAndReply(t.Context(), a.store, a.parking(said))
			if err != nil || after == nil || after.again == nil {
				t.Fatalf("park = %v, %v; want parked and queued again", after, err)
			}
			reply := after.reply
			if reply == nil || reply.runID != a.run.ID {
				t.Fatalf("reply %+v; want the run's waiting event, so the reply is kicked", reply)
			}
			got := a.stepReplies(t)
			if len(got) != 1 {
				t.Fatalf("step replies %+v; want one", got)
			}
			if got[0].text != said {
				t.Errorf("sent %q; want what it said, %q", got[0].text, said)
			}
			if got[0].seq != reply.seq {
				t.Errorf("the reply is named by event %d; want the one returned, %d", got[0].seq, reply.seq)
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

	after, err := parkAndReply(t.Context(), a.store, a.parking(refused))
	if err == nil {
		t.Fatal("the park succeeded though what it said could not be written")
	}
	if after != nil {
		t.Errorf("%v with the error; want nothing claimed of a park rolled back", after)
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
// refused, one whose output is refused as it is set waiting, and a delegate
// whose output is refused.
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
		"top-level, set waiting": func(t *testing.T, a waitingRun) db.Run {
			a.refuseOutput(t, refused)
			return a.run
		},
		"delegate": func(t *testing.T, a waitingRun) db.Run {
			a.refuseOutput(t, refused)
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
	child := a.delegate(t)
	a.exec(t, `DELETE FROM teams WHERE id = $1`, a.run.TeamID)

	if after, err := parkAndReply(t.Context(), a.store, a.parking("Here is the summary.")); err != nil || after != nil {
		t.Errorf("park = %v, %v; want nothing", after, err)
	}
	if err := parkChild(t.Context(), a.store, a.parkingOf(child, "Done looking.")); err != nil {
		t.Errorf("a delegate's park = %v; want nothing", err)
	}
}

// A park that cannot take its run's session, held past its deadline by
// another writer, fails saying so, and keeps nothing.
func TestAParkThatCannotTakeItsSessionKeepsNothing(t *testing.T) {
	a := waitingIn(t, "member", false)
	// The store's pool keeps the connection it last used, so the park's
	// deadline is spent waiting for the session, not opening a connection.
	if _, err := a.store.GetRun(t.Context(), a.run.ID); err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	holder, err := a.raw.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := holder.Exec(t.Context(), `SELECT id FROM sessions WHERE id = $1 FOR UPDATE`, a.run.SessionID); err != nil {
		t.Fatalf("hold the session: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	after, err := parkAndReply(ctx, a.store, a.parking("OK to open it?"))
	if rerr := holder.Rollback(t.Context()); rerr != nil {
		t.Fatalf("release the session: %v", rerr)
	}
	if err == nil || !strings.Contains(err.Error(), "lock its session") {
		t.Errorf("err %v; want it to say the session could not be taken", err)
	}
	if after != nil {
		t.Errorf("%v with the error; want nothing", after)
	}
	if got := a.runStatus(t, a.run.ID); got != "running" {
		t.Errorf("the run is %s; want it still running", got)
	}
	if got := a.waitingEvents(t, a.run.ID); got != 0 {
		t.Errorf("%d waiting events; want none", got)
	}
}

// Queued again with nothing to say, or with no conversation to say it in,
// it sends nothing: no line saying it waits, since it doesn't.
func TestARunQueuedAgainAtItsParkWithNothingToSaySendsNothing(t *testing.T) {
	const summary = "Here is the summary."
	for name, c := range map[string]struct {
		said   string
		output *string
		setup  func(*testing.T, waitingRun)
	}{
		"said nothing":    {said: ""},
		"said only space": {said: " \n "},
		"answers no channel": {summary, new(summary), func(t *testing.T, a waitingRun) {
			a.exec(t, `UPDATE runs SET reply_to_channel = false WHERE id = $1`, a.run.ID)
		}},
		"custom with no reply url": {summary, new(summary), func(t *testing.T, a waitingRun) {
			a.channel(t, `provider = 'custom'`)
		}},
		"a conversation of no channel": {summary, new(summary), func(t *testing.T, a waitingRun) {
			a.exec(t, `UPDATE sessions SET channel_id = NULL, provider_ref = NULL WHERE id = $1`, a.run.SessionID)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			if c.setup != nil {
				c.setup(t, a)
			}
			a.answered(t)

			after, err := parkAndReply(t.Context(), a.store, a.parking(c.said))
			if err != nil || after == nil || after.again == nil {
				t.Fatalf("park = %v, %v; want parked and queued again", after, err)
			}
			if got := a.stepReplies(t); len(got) != 0 {
				t.Errorf("step replies %+v; want none", got)
			}
			if after.reply != nil {
				t.Errorf("reply %+v; want none, nothing to kick", after.reply)
			}
			if out := a.output(t, a.run.ID); !sameText(out, c.output) {
				t.Errorf("the run's output %v; want %v", show(out), show(c.output))
			}
		})
	}
}

// A delegate parks with what it said as its report and is never queued: its
// parent reads those words, so the executor's park sends nothing, kicks
// nothing and enqueues nothing, even with every request of the tree
// answered. One that said nothing but space keeps no output; anything else
// is kept as it was said.
func TestADelegateParkedWithEverythingAnsweredSendsNothing(t *testing.T) {
	for name, c := range map[string]struct {
		said   string
		output *string
	}{
		"said":                   {"The disk is full of logs.", new("The disk is full of logs.")},
		"said with space around": {"  The disk is full.\n", new("  The disk is full.\n")},
		"said nothing":           {said: ""},
		"said only space":        {said: " \n "},
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			child := a.delegate(t)
			row, err := a.store.GetRun(t.Context(), child)
			if err != nil {
				t.Fatalf("GetRun: %v", err)
			}
			a.answered(t)
			e := a.executor(nil)

			if err := e.park(t.Context(), row, Lineage{Worker: worker}, c.said, waitsForPerson); err != nil {
				t.Fatalf("park: %v", err)
			}
			if got := a.runStatus(t, child); got != "waiting" {
				t.Errorf("the delegate is %s; want waiting for its parent", got)
			}
			if out := a.output(t, child); !sameText(out, c.output) {
				t.Errorf("the delegate's output %v; want %v, for its parent", show(out), show(c.output))
			}
			if got := a.replies(t, child); got != 0 {
				t.Errorf("%d replies for a delegate; want none", got)
			}
			if len(e.kicked()) != 0 || len(e.enqueued()) != 0 {
				t.Errorf("kicked %v, enqueued %v; want neither for a delegate", e.kicked(), e.enqueued())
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

			p := a.parkingOf(id, "Done looking.")
			p.worker = c.worker
			if err := parkChild(t.Context(), a.store, p); err != nil {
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

			p := a.parking("Here is the summary.")
			p.worker = c.worker
			if after, err := parkAndReply(t.Context(), a.store, p); err != nil || after != nil {
				t.Fatalf("park = %v, %v; want nothing", after, err)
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
			if seqs := e.kicked(); len(seqs) != 1 || seqs[0] != got[0].seq {
				t.Errorf("kicked %v; want the waiting event %d once", seqs, got[0].seq)
			}
			if runs := e.enqueued(); len(runs) != 1 || runs[0] != a.run.ID {
				t.Errorf("enqueued %v; want the run once", runs)
			}
		})
	}
}

// The executor's park of a run no longer its worker's kicks nothing and
// enqueues nothing: nothing was parked, so nothing is sent or resumed.
func TestAParkThatParksNothingKicksAndEnqueuesNothing(t *testing.T) {
	a := waitingIn(t, "member", false)
	a.answered(t)
	a.cancel(t, a.run.ID)
	e := a.executor(nil)

	if err := e.park(t.Context(), a.run, Lineage{Worker: worker}, "Here is the summary.", waitsForPerson); err != nil {
		t.Fatalf("park: %v", err)
	}
	if len(e.kicked()) != 0 || len(e.enqueued()) != 0 {
		t.Errorf("kicked %v, enqueued %v; want neither", e.kicked(), e.enqueued())
	}
}

// A top-level run that says something with space around it keeps its words
// as it said them, and its conversation is sent them trimmed, whether it is
// queued again or asks.
func TestARunThatSaysWithSpaceAroundKeepsItAndSendsItTrimmed(t *testing.T) {
	const said, trimmed = "  Here is the summary.\n\n", "Here is the summary."
	for name, c := range map[string]struct {
		answered bool
		sent     func(*testing.T, waitingRun) string
	}{
		"queued again": {answered: true, sent: func(t *testing.T, a waitingRun) string {
			got := a.stepReplies(t)
			if len(got) != 1 {
				t.Fatalf("step replies %+v; want one", got)
			}
			return got[0].text
		}},
		"asking": {sent: func(t *testing.T, a waitingRun) string {
			got := a.prompts(t)
			if len(got) != 1 {
				t.Fatalf("prompts %+v; want one", got)
			}
			first, _, _ := strings.Cut(got[0].text, "\n\n")
			return first
		}},
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			if c.answered {
				a.answered(t)
			}

			if after, err := parkAndReply(t.Context(), a.store, a.parking(said)); err != nil || after == nil || after.reply == nil {
				t.Fatalf("park = %v, %v; want parked with a reply", after, err)
			}
			if out := a.output(t, a.run.ID); !sameText(out, new(said)) {
				t.Errorf("the run's output %v; want what it said, %q", show(out), said)
			}
			if got := c.sent(t, a); got != trimmed {
				t.Errorf("sent %q; want %q", got, trimmed)
			}
		})
	}
}

// A waiting reply is named by its waiting event, so a park that queues it a
// second time, as a park retried does, queues nothing more.
func TestAWaitingReplyQueuedTwiceIsSentOnce(t *testing.T) {
	a := waitingIn(t, "member", false)
	a.answered(t)
	after, err := parkAndReply(t.Context(), a.store, a.parking("Here is the summary."))
	if err != nil || after == nil || after.reply == nil {
		t.Fatalf("park = %v, %v; want parked with a reply", after, err)
	}

	var again *waitEvent
	if err := a.store.InTx(t.Context(), func(q *db.Queries) error {
		again, err = sendSaid(t.Context(), q, *after.reply, "Here is the summary.")
		return err
	}); err != nil {
		t.Fatalf("queue it again: %v", err)
	}
	if again != nil {
		t.Errorf("queued %+v again; want nothing, it is queued already", again)
	}
	if got := a.replies(t, a.run.ID); got != 1 {
		t.Errorf("%d replies; want one", got)
	}
}

// sameText is whether two outputs are the same: both none, or the same text.
func sameText(got, want *string) bool {
	if got == nil || want == nil {
		return got == want
	}
	return *got == *want
}

// show is an output as a failure says it.
func show(out *string) string {
	if out == nil {
		return "none"
	}
	return strconv.Quote(*out)
}
