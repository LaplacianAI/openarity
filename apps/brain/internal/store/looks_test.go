package store

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// works is who asking on device something that an agent may work it for: the
// run, at work.
func (a app) works(t *testing.T, who, device uuid.UUID) db.Run {
	t.Helper()
	m := a.says(t, who, &device, "answer Dana")
	r, err := a.s.CreateChannelRun(t.Context(), db.CreateChannelRunParams{
		ID: uuid.New(), TeamID: a.team, SessionID: a.chat(t, who).ID, UserID: &who, Input: "answer Dana",
		MessageID: &m, BotID: &a.channel.ID, DeviceID: &device,
	})
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	if r.DeviceID == nil || *r.DeviceID != device {
		t.Fatalf("the run may work %v, want the computer its words were said on, %s", r.DeviceID, device)
	}
	claim(t, a.s, r.ID, "w1")
	return r
}

// looks is a run asking its computer for a look, by a call of the same name.
func (a app) looks(t *testing.T, run uuid.UUID, look string) {
	t.Helper()
	a.looksBy(t, run, look, look)
}

func (a app) looksBy(t *testing.T, run uuid.UUID, look, call string) {
	t.Helper()
	exec(t, a.s, `INSERT INTO run_events (run_id, seq, kind, payload)
		SELECT $1, coalesce(max(seq), 0) + 1, 'device', jsonb_build_object('look', $2::text, 'call', $3::text) FROM run_events WHERE run_id = $1`, run, look, call)
}

// answers is what device says to a look, and whether it was taken.
func (a app) answers(t *testing.T, run, device uuid.UUID, call, state string, done ...string) bool {
	t.Helper()
	screen := "App: Mail. " + call
	arg := db.AnswerLookParams{RunID: run, DeviceID: device, Look: call, State: state, Done: append([]string{}, done...)}
	if state == db.LookAnswered {
		arg.Screen = &screen
	}
	_, err := a.s.AnswerLook(t.Context(), arg)
	if err != nil {
		wantNoRow(t, err, "an answer not taken")
	}
	return err == nil
}

// What holds up the steps of a run, or of one it began, is known while the computer says so, and no longer.
func TestWhatHoldsARunUpIsKnownWhileItDoes(t *testing.T) {
	t.Parallel()
	a := newApp(t, queryStore(t), "held")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	a.looks(t, run.ID, "c1")
	holds := func(when, want string) {
		t.Helper()
		got, err := a.s.WhatHoldsUp(t.Context(), run.RootRunID)
		if want == "" {
			wantNoRow(t, err, when)
		} else if err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", when, got, err, want)
		}
	}
	says := func(state, problem string) {
		t.Helper()
		if _, err := a.s.AnswerLook(t.Context(), db.AnswerLookParams{RunID: run.ID, DeviceID: mac, Look: "c1", State: state, Done: []string{}, Problem: problem}); err != nil {
			t.Fatal(err)
		}
	}
	holds("nothing was said yet", "")
	says(db.LookWorking, "")
	holds("its steps go on", "")
	says(db.LookWorking, "they have the mouse")
	holds("they have the mouse", "they have the mouse")
	exec(t, a.s, `UPDATE looks SET at = now() - interval '31 seconds' WHERE run_id = $1`, run.ID)
	holds("it said no more", "")
	says(db.LookAsking, "they are asked")
	holds("they are asked", "they are asked")
	says(db.LookAnswered, "that button is gone")
	holds("it is answered", "")
}

// A look is answered by the one computer the run works, for a call the run
// made, while it is at work, and once. A second answer would put another
// window in front of the agent than the one its next steps are for.
func TestALookIsAnsweredOnceAndByItsOwnComputerAlone(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "answers")
	mac, _ := a.link(t, a.person, "Mac")
	other, _ := a.link(t, a.person, "MacBook")
	run := a.works(t, a.person, mac)
	exec(t, a.s, `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, 1, 'device', '{"do":"press 1"}'), ($1, 2, 'tool_call', '{"id":"c1","name":"look"}')`, run.ID)
	if a.answers(t, run.ID, mac, "c1", db.LookAnswered) {
		t.Error("a look nobody asked for was answered")
	}
	a.looks(t, run.ID, "c1")
	if a.answers(t, run.ID, other, "c1", db.LookAnswered) {
		t.Error("their other computer answered")
	}
	if _, err := a.s.LookState(t.Context(), db.LookStateParams{RunID: run.ID, Look: "c1"}); err == nil {
		t.Error("something was said to the look already")
	}

	var said []time.Time
	for _, state := range []string{db.LookWorking, db.LookAsking, db.LookAnswered} {
		if !a.answers(t, run.ID, mac, "c1", state) {
			t.Fatalf("%s was not taken", state)
		}
		now, err := a.s.LookState(t.Context(), db.LookStateParams{RunID: run.ID, Look: "c1"})
		if err != nil || now.State != state {
			t.Fatalf("LookState = %+v, %v; want %s", now, err, state)
		}
		said = append(said, now.At)
	}
	if !said[1].After(said[0]) || !said[2].After(said[1]) {
		t.Errorf("said at %v, want each at its own time: the look goes by it", said)
	}
	if a.answers(t, run.ID, mac, "c1", db.LookAnswered) || a.answers(t, run.ID, mac, "c1", db.LookWorking) {
		t.Error("a look was answered twice")
	}
	for device, want := range map[uuid.UUID]bool{mac: true, other: false} {
		if got, err := a.s.LookAnswered(t.Context(), db.LookAnsweredParams{RunID: run.ID, Look: "c1", DeviceID: device}); err != nil || got != want {
			t.Errorf("LookAnswered = %v, %v; want %v", got, err, want)
		}
	}

	a.looks(t, run.ID, "c2")
	exec(t, a.s, `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now(), waiting_for = 'approval' WHERE id = $1`, run.ID)
	if a.answers(t, run.ID, mac, "c2", db.LookAnswered) {
		t.Error("a look of a run that is not at work was answered")
	}
}

// Each answer is read once, with one that came too late for its own look among
// them. An agent told twice that the mail was sent has two things to think of.
func TestAnAnswerIsReadOnce(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "read-once")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	take := func() []string {
		t.Helper()
		rows, err := a.s.TakeLooks(t.Context(), run.ID)
		if err != nil {
			t.Fatalf("TakeLooks: %v", err)
		}
		var calls []string
		for _, r := range rows {
			if !r.Shows || len(r.Done) != 1 {
				t.Errorf("%+v, want what was done and that there is a window", r)
			}
			calls = append(calls, r.Look)
		}
		slices.Sort(calls)
		return calls
	}
	if err := a.s.ShowComputer(t.Context(), db.ShowComputerParams{RunID: run.ID, Screen: "App: Mail."}); err != nil {
		t.Fatalf("ShowComputer: %v", err)
	}
	for _, call := range []string{"c1", "c2", "c3", "c4"} {
		a.looks(t, run.ID, call)
	}
	a.answers(t, run.ID, mac, "c1", db.LookAnswered, "Pressed “Reply”")
	a.answers(t, run.ID, mac, "c2", db.LookAnswered, "Pressed “Send”")
	a.answers(t, run.ID, mac, "c3", db.LookWorking)
	if got := take(); !slices.Equal(got, []string{"c1", "c2"}) {
		t.Errorf("read %v, want both answers: not the window that came with the words, nor one yet to come", got)
	}
	if got := take(); got != nil {
		t.Errorf("read %v again", got)
	}

	// A run taken up again asks for the answer to the look it stopped in, and
	// the next look does not tell it again.
	a.answers(t, run.ID, mac, "c3", db.LookAnswered, "Closed the window")
	got, err := a.s.AnswerOfLook(t.Context(), db.AnswerOfLookParams{RunID: run.ID, Call: "c3"})
	if err != nil || !slices.Equal(got.Done, []string{"Closed the window"}) {
		t.Fatalf("AnswerOfLook = %+v, %v", got, err)
	}
	if got := take(); got != nil {
		t.Errorf("read %v again after a run that was taken up", got)
	}
	if _, err := a.s.AnswerOfLook(t.Context(), db.AnswerOfLookParams{RunID: run.ID, Call: "c1"}); err != nil {
		t.Errorf("an answer read before the worker stopped, and not in the transcript: %v", err)
	}
	_, err = a.s.AnswerOfLook(t.Context(), db.AnswerOfLookParams{RunID: run.ID, Call: "c4"})
	wantNoRow(t, err, "a look with no answer")
}

// A window's words are there for the runs of its own chat, for as long as the
// run it was shown to goes on: a reference in a transcript is no way to
// another's.
func TestAWindowIsReadInItsOwnChatAlone(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "own-chat")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	_, err := a.s.LookWithWords(t.Context(), run.ID)
	wantNoRow(t, err, "words with no window")
	if err := a.s.ShowComputer(t.Context(), db.ShowComputerParams{RunID: run.ID, Screen: "App: Mail."}); err != nil {
		t.Fatalf("ShowComputer: %v", err)
	}
	with, err := a.s.LookWithWords(t.Context(), run.ID)
	if err != nil {
		t.Fatalf("LookWithWords: %v", err)
	}
	if got, err := a.s.ScreenOfLook(t.Context(), db.ScreenOfLookParams{ID: with.ID, SessionID: run.SessionID}); err != nil || got.Screen == nil || *got.Screen != "App: Mail." || !got.Newest {
		t.Errorf("ScreenOfLook = %+v, %v; want the newest window there is", got, err)
	}
	_, err = a.s.ScreenOfLook(t.Context(), db.ScreenOfLookParams{ID: with.ID, SessionID: a.chat(t, a.member(t, "member")).ID})
	wantNoRow(t, err, "a window read from another person's chat")

	if got, err := a.s.PictureOfLook(t.Context(), db.PictureOfLookParams{ID: with.ID, SessionID: run.SessionID}); err != nil || got.Picture != nil || with.Pictured {
		t.Errorf("a window with no picture has %+v, %v", got, err)
	}

	a.looks(t, run.ID, "c1")
	if _, err := a.s.AnswerLook(t.Context(), db.AnswerLookParams{RunID: run.ID, DeviceID: mac, Look: "c1", State: db.LookAnswered, Done: []string{}}); err != nil {
		t.Fatalf("AnswerLook: %v", err)
	}
	none := scalar[uuid.UUID](t, a.s, `SELECT id FROM looks WHERE run_id = $1 AND look = 'c1'`, run.ID)
	if got, err := a.s.ScreenOfLook(t.Context(), db.ScreenOfLookParams{ID: none, SessionID: run.SessionID}); err != nil || got.Screen != nil {
		t.Errorf("a look with no window to show: %+v, %v", got, err)
	}
}

// Which window is the newest is for the store to say. A transcript may have lost
// the last look as it was compacted, and one with no window to show leaves the
// window before it no truer. An answer the run was not told of changes nothing
// yet.
func TestAWindowIsTheNewestUntilTheRunIsToldOfALaterOne(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "newest")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	if err := a.s.ShowComputer(t.Context(), db.ShowComputerParams{RunID: run.ID, Screen: "App: Mail."}); err != nil {
		t.Fatalf("ShowComputer: %v", err)
	}
	with, err := a.s.LookWithWords(t.Context(), run.ID)
	if err != nil {
		t.Fatalf("LookWithWords: %v", err)
	}
	newest := func() bool {
		t.Helper()
		got, err := a.s.ScreenOfLook(t.Context(), db.ScreenOfLookParams{ID: with.ID, SessionID: run.SessionID})
		if err != nil {
			t.Fatalf("ScreenOfLook: %v", err)
		}
		return got.Newest
	}
	a.looks(t, run.ID, "l1")
	a.answers(t, run.ID, mac, "l1", db.LookWorking)
	if !newest() {
		t.Error("a computer still at work made the window an old one")
	}
	if _, err := a.s.AnswerLook(t.Context(), db.AnswerLookParams{RunID: run.ID, DeviceID: mac, Look: "l1", State: db.LookAnswered, Done: []string{"Closed the window"}}); err != nil {
		t.Fatalf("AnswerLook: %v", err)
	}
	if !newest() {
		t.Error("an answer the run was not told of made the window an old one")
	}
	if _, err := a.s.TakeLooks(t.Context(), run.ID); err != nil {
		t.Fatalf("TakeLooks: %v", err)
	}
	if newest() {
		t.Error("the window is the newest still, after a look that found none")
	}
}

// A provider may give each call the same id. The look a run stopped in is the
// one that its last call made.
func TestTheAnswerToALookIsThatOfItsLastCall(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "one-id")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	for _, look := range []string{"l1", "l2"} {
		a.looksBy(t, run.ID, look, "call_0")
	}
	if !a.answers(t, run.ID, mac, "l1", db.LookAnswered, "Pressed “Reply”") {
		t.Fatal("the first look was not answered")
	}
	_, err := a.s.AnswerOfLook(t.Context(), db.AnswerOfLookParams{RunID: run.ID, Call: "call_0"})
	wantNoRow(t, err, "the first look's answer, taken for the second's")
	if !a.answers(t, run.ID, mac, "l2", db.LookAnswered, "Pressed “Send”") {
		t.Fatal("the second look was not answered, though it has a name of its own")
	}
	got, err := a.s.AnswerOfLook(t.Context(), db.AnswerOfLookParams{RunID: run.ID, Call: "call_0"})
	if err != nil || !slices.Equal(got.Done, []string{"Pressed “Send”"}) {
		t.Errorf("AnswerOfLook = %+v, %v; want the second's", got, err)
	}
}

// A run is told of the steps in an answer that its worker stopped in, and of no
// others. One that finished its answer and waits, for a person or for its
// delegates, was not cut off, though no call and no next step follows.
func TestStepsAreCutOffOnlyInAnAnswerThatWasNotFinished(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "cut-off")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	seq := 0
	then := func(kind, payload string) {
		t.Helper()
		seq++
		exec(t, a.s, `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, $2, $3, $4)`, run.ID, seq, kind, payload)
	}
	cut := func(when string, want ...string) {
		t.Helper()
		if got, err := a.s.StepsCutOff(t.Context(), run.ID); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q, %v; want %q", when, got, err, want)
		}
	}
	then("step", `{"step":1}`)
	then("device", `{"do":"press 1"}`)
	then("text", `{"text":"On it."}`)
	then("device", `{"do":"press \"Send\""}`)
	cut("in the middle of an answer", "press 1", `press "Send"`)
	then("tool_call", `{"id":"c1","name":"look"}`)
	then("device", `{"look":"l1","call":"c1"}`)
	cut("at its look")
	then("step", `{"step":2}`)
	then("device", `{"do":"press \"Close\""}`)
	then("waiting", `{"reason":"delegates","said":"It is sent."}`)
	cut("as it waits")
}

func TestTheComputerOfARunIsSaid(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "computer")
	mac, _ := a.link(t, a.person, "Mac")
	if got, err := a.s.RunComputer(t.Context(), a.works(t, a.person, mac).ID); err != nil || got == nil || *got != mac {
		t.Errorf("RunComputer = %v, %v; want %s", got, err, mac)
	}
	_, other := a.asks(t, a.member(t, "member"), nil, "hello")
	if got, err := a.s.RunComputer(t.Context(), other.ID); err != nil || got != nil {
		t.Errorf("RunComputer = %v, %v; want none", got, err)
	}
}

// Of the windows that a run was told of the last looks alone are left as it ends, whoever ends it, for
// what comes next in the chat. All stay for as long as the run may go on: one that waits for its
// person reads them when it is taken up again.
func TestWhatAWindowSaidMostlyGoesWithItsRun(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "goes")
	mac, _ := a.link(t, a.person, "Mac")
	waits := `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now(), waiting_for = 'approval' WHERE id = $1`
	for name, end := range map[string]func(run uuid.UUID){
		"its worker ends it": func(run uuid.UUID) {
			if n, err := a.s.FinishRun(t.Context(), db.FinishRunParams{ID: run, Worker: "w1", Status: "succeeded"}); err != nil || n != 1 {
				t.Fatalf("FinishRun: %d, %v", n, err)
			}
		},
		"stopped as it waits": func(run uuid.UUID) {
			exec(t, a.s, waits, run)
			if n := scalar[int](t, a.s, `SELECT count(*) FROM looks WHERE run_id = $1`, run); n != 2 {
				t.Errorf("%d of its 2 looks are left as it waits for its person", n)
			}
			if _, err := a.s.RequestRunCancel(t.Context(), run); err != nil {
				t.Fatalf("RequestRunCancel: %v", err)
			}
		},
		"stopped before it went on": func(run uuid.UUID) {
			exec(t, a.s, `UPDATE runs SET status = 'queued', worker = NULL, heartbeat_at = NULL WHERE id = $1`, run)
			if _, err := a.s.RequestRunCancel(t.Context(), run); err != nil {
				t.Fatalf("RequestRunCancel: %v", err)
			}
		},
		"its chat is deleted": func(uuid.UUID) { exec(t, a.s, `DELETE FROM sessions WHERE channel_id = $1`, a.channel.ID) },
	} {
		run := a.works(t, a.person, mac)
		if err := a.s.ShowComputer(t.Context(), db.ShowComputerParams{RunID: run.ID, Screen: "App: Notes.\nthe gate code is 5521"}); err != nil {
			t.Fatalf("ShowComputer: %v", err)
		}
		a.looks(t, run.ID, "c1")
		a.answers(t, run.ID, mac, "c1", db.LookAnswered)
		end(run.ID)
		want := 1 // and not the answer that it was never told of
		if name == "its chat is deleted" {
			want = 0
		}
		if n := scalar[int](t, a.s, `SELECT count(*) FROM looks WHERE run_id = $1`, run.ID); n != want {
			t.Errorf("%s: %d of its looks are left, want %d", name, n, want)
		}
	}
}

// The computer may answer in the moment the run ends. Its window would then be
// kept for good, as the end is what forgets it.
func TestAnAnswerThatMeetsTheEndOfItsRunLeavesNothing(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "meets")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	a.looks(t, run.ID, "c1")

	ending, err := a.s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer ending.Rollback(context.WithoutCancel(t.Context())) //nolint:errcheck // over by then, unless the test failed
	if _, err := a.s.WithTx(ending).FinishRun(t.Context(), db.FinishRunParams{ID: run.ID, Worker: "w1", Status: "succeeded"}); err != nil {
		t.Fatalf("FinishRun: %v", err)
	}
	answered := make(chan error, 1)
	go func() {
		screen := "the gate code is 5521"
		_, err := a.s.AnswerLook(t.Context(), db.AnswerLookParams{RunID: run.ID, DeviceID: mac, Look: "c1", State: db.LookAnswered, Done: []string{}, Screen: &screen})
		answered <- err
	}()
	for by := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		select {
		case err := <-answered:
			t.Fatalf("the answer did not wait for the end it met: %v", err)
		default:
		}
		if scalar[bool](t, a.s, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')`) {
			break
		}
		if time.Now().After(by) {
			t.Fatal("the answer neither came nor waited")
		}
	}
	if err := ending.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantNoRow(t, <-answered, "an answer to a run that has ended")
	if n := scalar[int](t, a.s, `SELECT count(*) FROM looks`); n != 0 {
		t.Errorf("%d looks are left of a run that is over", n)
	}
}

// Whoever carries the work on has the computer too, and nobody else: a helper
// answers its parent, and what a schedule begins has no one in front of it.
func TestTheComputerGoesWithTheWorkAndNoFurther(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "goes-with")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	coder := a.coder(t)
	of := func(id uuid.UUID) *uuid.UUID {
		return scalar[*uuid.UUID](t, a.s, `SELECT device_id FROM runs WHERE id = $1`, id)
	}

	if child := mustStartChild(t, a.s, statusOf(t, a.s, run.ID), *coder.AgentID, "c1"); of(child.ID) != nil {
		t.Error("a helper may work the computer")
	}
	chain, err := a.s.StartChain(t.Context(), db.StartChainParams{ID: uuid.New(), TeamID: a.team, SessionID: run.SessionID, RootID: run.ID, MaxHandovers: 5, TokenBudget: 1000})
	if err != nil {
		t.Fatalf("StartChain: %v", err)
	}
	handed, err := a.s.CreateHandoverRun(t.Context(), db.CreateHandoverRunParams{
		ID: uuid.New(), SessionID: run.SessionID, AgentID: *coder.AgentID, BotID: &coder.ID, FromRunID: &run.ID, Input: "take it from here",
		ChainID: *chain, Hop: 1, TokenBudget: 1000,
	})
	if err != nil {
		t.Fatalf("CreateHandoverRun: %v", err)
	}
	if got := of(handed.ID); got == nil || *got != mac {
		t.Errorf("the agent the work was handed to may work %v, want the same computer", got)
	}
	settle(t, a.s, run.ID)
	after, err := a.s.CreateFollowUpRun(t.Context(), db.CreateFollowUpRunParams{ID: uuid.New(), Input: "make it Saturday", After: run.ID, UserID: run.UserID, Transcript: run.Transcript})
	if err != nil {
		t.Fatalf("CreateFollowUpRun: %v", err)
	}
	if got := of(after.ID); got == nil || *got != mac {
		t.Errorf("the run for words that came late may work %v, want the same computer", got)
	}
	settle(t, a.s, after.ID)
	another := insertUser(t, a.s, "dev", "another")
	if after, err = a.s.CreateFollowUpRun(t.Context(), db.CreateFollowUpRunParams{ID: uuid.New(), Input: "and mine", After: run.ID, UserID: &another, Transcript: run.Transcript}); err != nil || of(after.ID) != nil {
		t.Errorf("the run for another's words may work %v, %v; want none", of(after.ID), err)
	}

	// The computer's row may go. What was done with it stays.
	exec(t, a.s, `DELETE FROM devices WHERE id = $1`, mac)
	if of(run.ID) != nil {
		t.Error("a run names a computer that is gone")
	}
}

// A picture of the window is kept beside its words, and read as they are: in its
// own chat, and as the newest until the run is told of a later look.
func TestAPictureOfAWindowIsReadAsItsWordsAre(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "picture")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	first, second := []byte{0xff, 0xd8, 0, 1}, []byte{0xff, 0xd8, 0, 2}
	if err := a.s.ShowComputer(t.Context(), db.ShowComputerParams{RunID: run.ID, Screen: "App: Blender.", Picture: first}); err != nil {
		t.Fatalf("ShowComputer: %v", err)
	}
	with, err := a.s.LookWithWords(t.Context(), run.ID)
	if err != nil || !with.Pictured {
		t.Fatalf("LookWithWords = %+v, %v", with, err)
	}
	reads := func(id uuid.UUID, want []byte, newest bool) {
		t.Helper()
		if got, err := a.s.PictureOfLook(t.Context(), db.PictureOfLookParams{ID: id, SessionID: run.SessionID}); err != nil || !slices.Equal(got.Picture, want) || got.Newest != newest {
			t.Errorf("PictureOfLook = %+v, %v; want %v, the newest: %v", got, err, want, newest)
		}
	}
	reads(with.ID, first, true)
	_, err = a.s.PictureOfLook(t.Context(), db.PictureOfLookParams{ID: with.ID, SessionID: a.chat(t, a.member(t, "member")).ID})
	wantNoRow(t, err, "a picture read from another person's chat")

	a.looks(t, run.ID, "c1")
	screen := "App: Blender."
	arg := db.AnswerLookParams{RunID: run.ID, DeviceID: mac, Look: "c1", State: db.LookWorking, Done: []string{}}
	for range 2 { // that it is at work, and then the answer in its place
		if _, err := a.s.AnswerLook(t.Context(), arg); err != nil {
			t.Fatalf("AnswerLook: %v", err)
		}
		arg.State, arg.Screen, arg.Picture = db.LookAnswered, &screen, second
	}
	reads(with.ID, first, true)
	rows, err := a.s.TakeLooks(t.Context(), run.ID)
	if err != nil || len(rows) != 1 || !rows[0].Pictured || !rows[0].Shows {
		t.Fatalf("TakeLooks = %+v, %v", rows, err)
	}
	reads(rows[0].ID, second, true)
	reads(with.ID, first, false)
}

// sees has a run told of a window, with a picture of it or none.
func (a app) sees(t *testing.T, run, device uuid.UUID, call, says, picture string) uuid.UUID {
	t.Helper()
	a.looks(t, run, call)
	arg := db.AnswerLookParams{RunID: run, DeviceID: device, Look: call, State: db.LookAnswered, Done: []string{}, Screen: &says}
	if picture != "" {
		arg.Picture = []byte(picture)
	}
	if _, err := a.s.AnswerLook(t.Context(), arg); err != nil {
		t.Fatalf("AnswerLook: %v", err)
	}
	took, err := a.s.TakeLooks(t.Context(), run)
	if err != nil || len(took) != 1 {
		t.Fatalf("TakeLooks: %v, %v", took, err)
	}
	return took[0].ID
}

func (a app) ends(t *testing.T, run uuid.UUID) {
	t.Helper()
	if n, err := a.s.FinishRun(t.Context(), db.FinishRunParams{ID: run, Worker: "w1", Status: "succeeded"}); err != nil || n != 1 {
		t.Fatalf("FinishRun: %d, %v", n, err)
	}
}

// before is what a request has of the windows before the one in front, the newest first, each with
// its picture. Of what is over it has as much as ended less than ago ago.
func (a app) before(t *testing.T, session, front uuid.UUID, ago time.Duration, ids ...uuid.UUID) (had []string) {
	t.Helper()
	rows, err := a.s.EarlierWindows(t.Context(), db.EarlierWindowsParams{SessionID: session, Ids: ids, After: time.Now().Add(-ago), Front: front, Most: 2})
	if err != nil {
		t.Fatalf("EarlierWindows: %v", err)
	}
	for _, w := range rows {
		had = append(had, w.Screen+"|"+string(w.Picture))
	}
	return had
}

func theyHad(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s they had %q, want %q", what, got, want)
	}
}

// What they say next may be about a window that was in front a moment ago, in this run or in the one
// before: the last look at each of a few is there for that, and for its own chat alone. It is no
// window of now, and it goes soon after the run is over, however long that took.
func TestTheLastWindowsStayForAWhile(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "earlier")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	var all []uuid.UUID
	for i, says := range []string{"App: A.\none", "App: B.\none", "App: C.\none", "App: A.\ntwo", "App: D.\none"} {
		all = append(all, a.sees(t, run.ID, mac, fmt.Sprint("c", i), says, "p"))
	}
	exec(t, a.s, `UPDATE looks SET at = at - interval '1 hour' WHERE run_id = $1`, run.ID)
	theyHad(t, "with D in front", a.before(t, run.SessionID, all[4], time.Minute, all...), "App: A.\ntwo|p", "App: C.\none|p")
	theyHad(t, "in another chat", a.before(t, a.chat(t, a.member(t, "member")).ID, all[4], time.Minute, all...))
	theyHad(t, "with nothing known to be in front", a.before(t, run.SessionID, uuid.New(), time.Minute, all...))

	a.ends(t, run.ID)
	if n := scalar[int](t, a.s, `SELECT count(*) FROM looks WHERE run_id = $1`, run.ID); n != 3 {
		t.Errorf("%d looks are left of a run that is over, want the last at each of three windows", n)
	}
	screen, err := a.s.ScreenOfLook(t.Context(), db.ScreenOfLookParams{ID: all[4], SessionID: run.SessionID})
	if err != nil || screen.Newest {
		t.Errorf("a window of a run that is over is one of now: %+v, %v", screen, err)
	}
	picture, err := a.s.PictureOfLook(t.Context(), db.PictureOfLookParams{ID: all[4], SessionID: run.SessionID})
	if err != nil || picture.Newest {
		t.Errorf("and its picture is: %v, %v", picture.Newest, err)
	}

	next := a.works(t, a.person, mac)
	now := a.sees(t, next.ID, mac, "n", "App: E.", "")
	unsent := a.sees(t, next.ID, mac, "u", "(It was not sent along.)", "")
	all = append(all, now, unsent)
	theyHad(t, "in the next run", a.before(t, run.SessionID, now, time.Minute, all...), "App: D.\none|p", "App: A.\ntwo|p")
	theyHad(t, "with none that was sent along", a.before(t, run.SessionID, unsent, time.Minute, all...))
	theyHad(t, "later on", a.before(t, run.SessionID, now, -time.Minute, all...))
	if n, err := a.s.ForgetLooks(t.Context(), time.Now().Add(-time.Minute)); err != nil || n != 0 {
		t.Errorf("%d went before their time (%v)", n, err)
	}
	if n, err := a.s.ForgetLooks(t.Context(), time.Now().Add(time.Minute)); err != nil || n != 3 {
		t.Errorf("%d went once they were old (%v), want all three, and none of the run at work", n, err)
	}
}

// The app may write a note before the window. That is the same window, and a note alone is none.
func TestAWindowGoesByItsAppAndTitle(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "notes")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	var all []uuid.UUID
	for i, says := range []string{"(Opened just now.)\nApp: A.\none", "App: A.\ntwo", "(Opened just now.)\nApp: B.\none", "App: C.\none", "(It was not sent along.)\n", "(Opened just now.)\nApp: C.\ntwo"} {
		all = append(all, a.sees(t, run.ID, mac, fmt.Sprint("c", i), says, ""))
	}
	theyHad(t, "with C in front", a.before(t, run.SessionID, all[5], time.Minute, all...), "(Opened just now.)\nApp: B.\none|", "App: A.\ntwo|")
	a.ends(t, run.ID)
	left := scalar[string](t, a.s, `SELECT string_agg(split_part(screen, E'\n', 1), ', ' ORDER BY at) FROM looks WHERE run_id = $1`, run.ID)
	if want := "App: A., (Opened just now.), (Opened just now.)"; left != want {
		t.Errorf("%q are left, want %q", left, want)
	}
}

// A later look without a picture says nothing of how the window looked, so the last one with a
// picture stays beside it.
func TestThePictureOfAWindowOutlivesALaterLookWithNone(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "pictured")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	var all []uuid.UUID
	for i, l := range [][2]string{{"App: Photo.\none", "old"}, {"App: Photo.\ntwo", "a photo"}, {"App: Photo.\nthree", ""}, {"App: Photo.\nfour", ""}, {"App: Draw.\none", "a canvas"}} {
		all = append(all, a.sees(t, run.ID, mac, fmt.Sprint("c", i), l[0], l[1]))
	}
	want := []string{"App: Photo.\nfour|", "App: Photo.\ntwo|a photo"}
	theyHad(t, "while it works", a.before(t, run.SessionID, all[4], time.Minute, all...), want...)
	a.ends(t, run.ID)
	if n := scalar[int](t, a.s, `SELECT count(*) FROM looks WHERE run_id = $1`, run.ID); n != 3 {
		t.Errorf("%d looks are left, want the last of each window and the photo", n)
	}
	next := a.works(t, a.person, mac)
	now := a.sees(t, next.ID, mac, "n", "App: Draw.\ntwo", "")
	theyHad(t, "in the next run", a.before(t, run.SessionID, now, time.Minute, append(all, now)...), want...)
}

// Whoever signs a computer out wants nothing of it left behind, whether a run was over by then or not.
func TestSigningAComputerOutDeletesItsWindows(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "signed-out")
	mac, _ := a.link(t, a.person, "Mac")
	other, _ := a.link(t, a.person, "MacBook")
	shown := func(device uuid.UUID, ends bool) uuid.UUID {
		t.Helper()
		run := a.works(t, a.person, device)
		if err := a.s.ShowComputer(t.Context(), db.ShowComputerParams{RunID: run.ID, Screen: "App: Notes.\nthe gate code is 5521"}); err != nil {
			t.Fatal(err)
		}
		if ends {
			if _, err := a.s.FinishRun(t.Context(), db.FinishRunParams{ID: run.ID, Worker: "w1", Status: "succeeded"}); err != nil {
				t.Fatal(err)
			}
		}
		return run.ID
	}
	left := func(run uuid.UUID) int {
		return scalar[int](t, a.s, `SELECT count(*) FROM looks WHERE run_id = $1`, run)
	}
	over, elsewhere := shown(mac, true), shown(other, true)
	working := shown(mac, false)
	chat := a.chat(t, a.person).ID
	photo, front := a.sees(t, working, mac, "c1", "App: Photo.", "p"), a.sees(t, working, mac, "c2", "App: Draw.", "")
	theyHad(t, "signed in", a.before(t, chat, front, time.Minute, photo, front), "App: Photo.|p")
	if left(over) != 1 || left(elsewhere) != 1 {
		t.Fatal("nothing is kept of a run that is over")
	}
	exec(t, a.s, `UPDATE devices SET signed_out_at = now(), spent_key_hash = key_hash, key_hash = NULL WHERE id = $1`, mac)
	theyHad(t, "signed out", a.before(t, chat, front, time.Minute, photo, front))
	if left(over) != 0 || left(elsewhere) != 1 {
		t.Errorf("%d looks are left of the computer that was signed out, and %d of the other", left(over), left(elsewhere))
	}
	if _, err := a.s.FinishRun(t.Context(), db.FinishRunParams{ID: working, Worker: "w1", Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if n := left(working); n != 0 {
		t.Errorf("%d looks are left of a run that ended after that", n)
	}
}

// Pictures of times before a look come with its answer, in their order and each with its time. They are
// read as its window's is: in its own chat, and as the newest until the run is told of a later look. They go
// as the run ends, also where its window stays, and one time without its picture is no answer.
func TestPicturesOfTimesBeforeALookAreReadAsItsWindowIs(t *testing.T) {
	t.Parallel()

	a := newApp(t, queryStore(t), "moments")
	mac, _ := a.link(t, a.person, "Mac")
	run := a.works(t, a.person, mac)
	a.looks(t, run.ID, "c1")
	if !a.answers(t, run.ID, mac, "c1", db.LookWorking) {
		t.Fatal("that it is at work was not taken")
	}
	screen, times, pictures := "App: Blender.", []string{"22:08:20", "22:08:21.4"}, [][]byte{{0xff, 0xd8, 1}, {0xff, 0xd8, 2}}
	arg := db.AnswerLookParams{RunID: run.ID, DeviceID: mac, Look: "c1", State: db.LookAnswered, Done: []string{}, Screen: &screen, MomentsAt: times, Moments: pictures[:1]}
	if _, err := a.s.AnswerLook(t.Context(), arg); err == nil {
		t.Fatal("two times with one picture were taken")
	}
	arg.Moments = pictures
	if _, err := a.s.AnswerLook(t.Context(), arg); err != nil {
		t.Fatalf("AnswerLook: %v", err)
	}
	took, err := a.s.TakeLooks(t.Context(), run.ID)
	if err != nil || len(took) != 1 || !slices.Equal(took[0].MomentsAt, times) {
		t.Fatalf("TakeLooks = %+v, %v; want both times in their order", took, err)
	}
	at := db.MomentsOfLookParams{ID: took[0].ID, SessionID: run.SessionID}
	reads := func(newest bool) {
		t.Helper()
		got, err := a.s.MomentsOfLook(t.Context(), at)
		if err != nil || !slices.EqualFunc(got.Moments, pictures, slices.Equal[[]byte]) || got.Newest != newest {
			t.Errorf("MomentsOfLook = %+v, %v; want %v, the newest: %v", got, err, pictures, newest)
		}
	}
	reads(true)
	_, err = a.s.MomentsOfLook(t.Context(), db.MomentsOfLookParams{ID: at.ID, SessionID: a.chat(t, a.member(t, "member")).ID})
	wantNoRow(t, err, "pictures read from another person's chat")

	a.looks(t, run.ID, "c2")
	a.answers(t, run.ID, mac, "c2", db.LookAnswered)
	reads(true) // it is not told of that one yet
	took, err = a.s.TakeLooks(t.Context(), run.ID)
	if err != nil || len(took) != 1 || len(took[0].MomentsAt) != 0 {
		t.Fatalf("a look that asked for none: %+v, %v", took, err)
	}
	reads(false)
	settle(t, a.s, run.ID)
	if n := scalar[int](t, a.s, `SELECT count(*)::int FROM looks WHERE id = $1`, at.ID); n != 1 {
		t.Error("the window that they came with did not stay, so this shows nothing")
	}
	if n := scalar[int](t, a.s, `SELECT count(*)::int FROM looks WHERE run_id = $1 AND cardinality(moments) + cardinality(moments_at) > 0`, run.ID); n != 0 {
		t.Errorf("%d looks of a run that is over have such pictures", n)
	}
}
