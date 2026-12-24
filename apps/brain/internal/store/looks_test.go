package store

import (
	"context"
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

// looks is a run asking its computer for a look.
func (a app) looks(t *testing.T, run uuid.UUID, call string) {
	t.Helper()
	exec(t, a.s, `INSERT INTO run_events (run_id, seq, kind, payload)
		SELECT $1, coalesce(max(seq), 0) + 1, 'device', jsonb_build_object('look', $2::text) FROM run_events WHERE run_id = $1`, run, call)
}

// answers is what device says to a look, and whether it was taken.
func (a app) answers(t *testing.T, run, device uuid.UUID, call, state string, done ...string) bool {
	t.Helper()
	screen := "App: Mail. " + call
	arg := db.AnswerLookParams{RunID: run, DeviceID: device, CallID: call, State: state, Done: append([]string{}, done...)}
	if state == db.LookAnswered {
		arg.Screen = &screen
	}
	_, err := a.s.AnswerLook(t.Context(), arg)
	if err != nil {
		wantNoRow(t, err, "an answer not taken")
	}
	return err == nil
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
	if _, err := a.s.LookState(t.Context(), db.LookStateParams{RunID: run.ID, CallID: "c1"}); err == nil {
		t.Error("something was said to the look already")
	}

	var said []time.Time
	for _, state := range []string{db.LookWorking, db.LookAsking, db.LookAnswered} {
		if !a.answers(t, run.ID, mac, "c1", state) {
			t.Fatalf("%s was not taken", state)
		}
		now, err := a.s.LookState(t.Context(), db.LookStateParams{RunID: run.ID, CallID: "c1"})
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
		if got, err := a.s.LookAnswered(t.Context(), db.LookAnsweredParams{RunID: run.ID, CallID: "c1", DeviceID: device}); err != nil || got != want {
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
			calls = append(calls, r.CallID)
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
	got, err := a.s.AnswerOfLook(t.Context(), db.AnswerOfLookParams{RunID: run.ID, CallID: "c3"})
	if err != nil || !slices.Equal(got.Done, []string{"Closed the window"}) {
		t.Fatalf("AnswerOfLook = %+v, %v", got, err)
	}
	if got := take(); got != nil {
		t.Errorf("read %v again after a run that was taken up", got)
	}
	if _, err := a.s.AnswerOfLook(t.Context(), db.AnswerOfLookParams{RunID: run.ID, CallID: "c1"}); err != nil {
		t.Errorf("an answer read before the worker stopped, and not in the transcript: %v", err)
	}
	_, err = a.s.AnswerOfLook(t.Context(), db.AnswerOfLookParams{RunID: run.ID, CallID: "c4"})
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
	id, err := a.s.LookWithWords(t.Context(), run.ID)
	if err != nil {
		t.Fatalf("LookWithWords: %v", err)
	}
	if got, err := a.s.ScreenOfLook(t.Context(), db.ScreenOfLookParams{ID: id, SessionID: run.SessionID}); err != nil || got == nil || *got != "App: Mail." {
		t.Errorf("ScreenOfLook = %v, %v", got, err)
	}
	_, err = a.s.ScreenOfLook(t.Context(), db.ScreenOfLookParams{ID: id, SessionID: a.chat(t, a.member(t, "member")).ID})
	wantNoRow(t, err, "a window read from another person's chat")

	a.looks(t, run.ID, "c1")
	if _, err := a.s.AnswerLook(t.Context(), db.AnswerLookParams{RunID: run.ID, DeviceID: mac, CallID: "c1", State: db.LookAnswered, Done: []string{}}); err != nil {
		t.Fatalf("AnswerLook: %v", err)
	}
	none := scalar[uuid.UUID](t, a.s, `SELECT id FROM looks WHERE run_id = $1 AND call_id = 'c1'`, run.ID)
	if got, err := a.s.ScreenOfLook(t.Context(), db.ScreenOfLookParams{ID: none, SessionID: run.SessionID}); err != nil || got != nil {
		t.Errorf("a look with no window to show: %v, %v", got, err)
	}
}

// What a window said is gone as its run ends, whoever ends it, and stays for as
// long as the run may go on: one that waits for its person reads it when it is
// taken up again.
func TestWhatAWindowSaidGoesWithItsRun(t *testing.T) {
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
		if err := a.s.ShowComputer(t.Context(), db.ShowComputerParams{RunID: run.ID, Screen: "the gate code is 5521"}); err != nil {
			t.Fatalf("ShowComputer: %v", err)
		}
		a.looks(t, run.ID, "c1")
		a.answers(t, run.ID, mac, "c1", db.LookAnswered)
		end(run.ID)
		if n := scalar[int](t, a.s, `SELECT count(*) FROM looks WHERE run_id = $1`, run.ID); n != 0 {
			t.Errorf("%s: %d of its looks are left", name, n)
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
		_, err := a.s.AnswerLook(t.Context(), db.AnswerLookParams{RunID: run.ID, DeviceID: mac, CallID: "c1", State: db.LookAnswered, Done: []string{}, Screen: &screen})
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
	after, err := a.s.CreateFollowUpRun(t.Context(), db.CreateFollowUpRunParams{ID: uuid.New(), Input: "make it Saturday", After: run.ID})
	if err != nil {
		t.Fatalf("CreateFollowUpRun: %v", err)
	}
	if got := of(after.ID); got == nil || *got != mac {
		t.Errorf("the run for words that came late may work %v, want the same computer", got)
	}

	// The computer's row may go. What was done with it stays.
	exec(t, a.s, `DELETE FROM devices WHERE id = $1`, mac)
	if of(run.ID) != nil {
		t.Error("a run names a computer that is gone")
	}
}
