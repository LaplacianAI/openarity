package runtime

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// saysWhile has the run's person say something once cond holds, a query on the run,
// and then has after called once their words are read.
func (f *execFixture) saysWhile(t *testing.T, cond, words string, after func()) {
	t.Helper()
	done := make(chan struct{})
	t.Cleanup(func() { <-done })
	is := func(q string) bool {
		var ok bool
		_ = f.pool.QueryRow(t.Context(), q, f.run).Scan(&ok)
		return ok
	}
	go func() {
		defer close(done)
		defer after()
		for _, step := range []struct {
			when string
			do   func()
		}{
			{cond, func() {
				if _, err := f.store.SteerTree(t.Context(), db.SteerTreeParams{RootID: f.run, Text: words}); err != nil {
					t.Errorf("SteerTree: %v", err)
				}
			}},
			{`SELECT count(*) >= 2 FROM run_events WHERE run_id = $1 AND kind = 'step'`, func() {}},
		} {
			for began := time.Now(); !is(step.when); time.Sleep(5 * time.Millisecond) {
				if t.Context().Err() != nil || time.Since(began) > 10*time.Second {
					return
				}
			}
			step.do()
		}
	}()
}

const inACall = `SELECT count(*) > 0 FROM run_events WHERE run_id = $1 AND kind = 'tool_call'`

const stepsAsked = `SELECT count(*) FROM run_events WHERE kind = 'device'`

func withWords(words string, tr turn) turn {
	tr.resp.Message.Content = []agent.Content{{Type: agent.ContentText, Text: words}}
	return tr
}

// Someone asks for something slow, and then for something else. That is answered
// while the tool is at work, and what the tool gave when it comes, by the same run
// and each once.
func TestARunHearsItsPersonWhileAToolIsAtWork(t *testing.T) {
	model := streaming{newScripted()}
	f := newExecFixture(t, model.scripted)
	device, mark := f.worksAComputer(t, model, "App: Mail.")
	release := f.heldTool(t, "balance")
	model.turns = []turn{
		withWords("I look it up.\n", callTool("c1", "balance", `{}`)),
		answer("Yes, I see your mail.\n"+mark+" press \"Close\"", 10, 5),
		answer("It is 12.", 10, 5),
	}
	f.exec.builder.waitsFor = time.Hour // so it is their words that count
	var answered time.Duration
	said := make(chan struct{})
	f.saysWhile(t, inACall, "Can you see my screen?", func() {
		began := time.Now()
		defer close(said)
		defer release()
		waitUntil(t, "their answer", func() bool {
			var n int
			_ = f.pool.QueryRow(t.Context(), `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'text' AND payload->>'text' LIKE 'Yes, I see%'`, f.run).Scan(&n)
			return n > 0
		})
		answered = time.Since(began)
	})

	f.mustExecute(t)
	<-said
	f.wantAnswer(t, "Yes, I see your mail.\n\nIt is 12.")
	if answered > 3*time.Second {
		t.Errorf("their answer took %s", answered)
	}
	reqs := model.requests()
	if len(reqs) != 3 {
		t.Fatalf("the model was asked %d times, want 3", len(reqs))
	}
	second, third := textOf(reqs[1].Messages), textOf(reqs[2].Messages)
	if !strings.Contains(second, "balance is still at work, and goes on behind you as number 1") || strings.Count(second, "Can you see my screen?") != 1 {
		t.Errorf("then it reads:\n%s", second)
	}
	if strings.Count(third, "(number 1, which went on behind you) is done") != 1 || strings.Count(third, "Can you see my screen?") != 1 {
		t.Errorf("at last it reads:\n%s", third)
	}

	var steps, asked, behind []string
	for _, e := range f.events(t) {
		switch e.Kind {
		case "step":
			steps = append(steps, fmt.Sprint(payload[struct{ Step int }](t, e).Step))
		case kindDevice:
			if p := payload[devicePayload](t, e); p.DeviceID == device {
				asked = append(asked, p.Do)
			}
		case kindBehind:
			p := payload[behindPayload](t, e)
			behind = append(behind, fmt.Sprint(p.N, p.Tool, p.CallID, p.State))
		}
	}
	if !slices.Equal(asked, []string{`press "Close"`}) || !slices.Equal(steps, []string{"1", "2", "3"}) || !slices.Equal(behind, []string{"1balancec1on", "1balancec1done"}) {
		t.Errorf("steps %q, their computer is asked %q, and behind it: %q", steps, asked, behind)
	}
	if n := scalarOf[int](t, f, `SELECT count(*) FROM run_behind`); n != 0 {
		t.Errorf("%d rows are left of a run that is over", n)
	}
}

// With nobody saying anything the turn ends, and the run stays until the tool is
// done. No model is asked meanwhile.
func TestARunStaysForWhatGoesOnBehindIt(t *testing.T) {
	model := streaming{newScripted()}
	f := newExecFixture(t, model.scripted)
	f.worksAComputer(t, model, "")
	release := f.heldTool(t, "balance")
	model.turns = []turn{callTool("c1", "balance", `{}`), answer("I look it up.", 10, 5), answer("It is 12.", 10, 5)}
	f.exec.builder.waitsFor = 20 * time.Millisecond
	go func() {
		defer release()
		waitUntil(t, "the end of the turn", func() bool { return len(model.requests()) == 2 })
		time.Sleep(300 * time.Millisecond)
		if n := len(model.requests()); n != 2 {
			t.Errorf("the model is asked %d times while the run waits", n)
		}
	}()
	f.mustExecute(t)
	f.wantAnswer(t, "I look it up.\n\nIt is 12.")
}

// The person stops the one thing, by their app. The run ends without another word,
// and the step its turn ended with reached their computer before that, once.
func TestAPersonStopsOneThingBehindTheirRun(t *testing.T) {
	model := streaming{newScripted()}
	f := newExecFixture(t, model.scripted)
	_, mark := f.worksAComputer(t, model, "App: Mail.")
	f.heldTool(t, "balance")
	model.turns = []turn{callTool("c1", "balance", `{}`), answer("I look it up.\n"+mark+" press \"Close\"", 10, 5)}
	f.exec.builder.waitsFor = 20 * time.Millisecond
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		waitUntil(t, "the end of the turn", func() bool { return len(model.requests()) == 2 })
		waitUntil(t, "the step", func() bool { return scalarOf[int](t, f, stepsAsked) == 1 })
		if _, err := f.store.StopBehind(t.Context(), db.StopBehindParams{RunID: f.run, N: 2}); err == nil {
			t.Error("one is stopped that there is not")
		}
		if n, err := f.store.StopBehind(t.Context(), db.StopBehindParams{RunID: f.run, N: 1}); err != nil || n != 1 {
			t.Errorf("StopBehind: %d, %v", n, err)
		}
	}()
	f.mustExecute(t)
	<-stopped
	f.wantAnswer(t, "I look it up.")
	if n := scalarOf[int](t, f, stepsAsked); n != 1 {
		t.Errorf("their computer is asked %d times, want once", n)
	}
}

// The person stops the run. What goes on behind it ends too.
func TestStoppingARunStopsWhatIsBehindIt(t *testing.T) {
	model := streaming{newScripted()}
	f := newExecFixture(t, model.scripted)
	f.worksAComputer(t, model, "")
	f.heldTool(t, "balance")
	model.turns = []turn{callTool("c1", "balance", `{}`), answer("I look it up.", 10, 5)}
	f.exec.builder.waitsFor, f.exec.stopEvery = 20*time.Millisecond, 10*time.Millisecond
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		waitUntil(t, "the end of the turn", func() bool { return len(model.requests()) == 2 })
		if _, err := f.store.RequestRunCancel(t.Context(), f.run); err != nil {
			t.Errorf("RequestRunCancel: %v", err)
		}
	}()
	f.mustExecute(t)
	<-stopped
	wantStatus(t, f.row(t), "cancelled", "")
}

// The worker stops while something goes on behind the run. The next one makes no
// such call again: its model is told that nobody knows.
func TestARunTakenUpAgainIsToldWhatWasBehindIt(t *testing.T) {
	model := streaming{newScripted()}
	f := newExecFixture(t, model.scripted)
	f.worksAComputer(t, model, "")
	release := f.heldTool(t, "balance")
	model.turns = []turn{callTool("c1", "balance", `{}`), answer("I look it up.", 10, 5), answer("I cannot tell.", 10, 5)}
	f.exec.builder.waitsFor = 20 * time.Millisecond
	ctx, stop := context.WithCancel(t.Context())
	go func() {
		waitUntil(t, "the end of the turn", func() bool { return len(model.requests()) == 2 })
		stop()
	}()
	if err := f.execute(t, ctx); err == nil {
		t.Fatal("a worker that stops says nothing")
	}
	release()
	f.mustExec(t, `UPDATE runs SET heartbeat_at = now() - interval '1 hour' WHERE id = $1`, f.run)
	f.mustExec(t, `UPDATE run_behind SET ended_at = NULL, output = '' WHERE run_id = $1`, f.run) // as a crash leaves it
	f.mustExecute(t)
	f.wantAnswer(t, "I cannot tell.")
	last := model.requests()[2]
	if got := textOf(last.Messages); strings.Count(got, "Nobody knows whether it was done") != 1 {
		t.Errorf("it is told:\n%s", got)
	}
	if n := scalarOf[int](t, f, `SELECT count(*) FROM run_events WHERE kind = 'tool_call'`); n != 1 {
		t.Errorf("the call was made %d times", n)
	}
}

// Nothing changes for a run that answers in a chat: it waits for its tool, however
// long, and has nothing to look behind it with.
func TestARunInAChatWaitsForItsTools(t *testing.T) {
	model := newScripted(callTool("c1", "balance", `{}`), answer("It is 12.", 10, 5))
	f := newExecFixture(t, model)
	release := f.heldTool(t, "balance")
	f.exec.builder.waitsFor = time.Millisecond
	time.AfterFunc(700*time.Millisecond, release)
	f.mustExecute(t)
	f.wantAnswer(t, "It is 12.")
	if slices.ContainsFunc(model.requests()[0].Tools, func(tl agent.Tool) bool { return tl.Name == BehindToolName }) || strings.Contains(textOf(model.requests()[1].Messages), "still at work") {
		t.Error("a run in a chat has two lanes")
	}
}

// A delegate takes minutes, so whoever talks at their computer never waits for one,
// whatever the agent asked for. In a chat it is as the agent asked.
func TestADelegateOfARunAtAComputerIsInTheBackground(t *testing.T) {
	for name, at := range map[string]bool{"at a computer": true, "in a chat": false} {
		root := newScripted(callTool("c1", DelegateToolName, `{"agent":"billing","objective":"o","output":"r"}`), answer("Asked.", 10, 5), answer("Done.", 10, 5))
		f := newExecFixture(t, root)
		f.teamLead(t)
		f.routed(t, root, newScripted(answer("refunded", 10, 5)))
		if at {
			f.channelRun(t)
			f.answersAtAComputer(t)
			var device any
			f.mustScan(t, `INSERT INTO devices (team_id, channel_id, user_id, name, platform, key_hash, linked_at, last_seen_at)
				SELECT r.team_id, m.channel_id, m.user_id, 'Mac', 'macos', sha256('key'), now(), now() FROM runs r JOIN messages m ON m.id = r.message_id WHERE r.id = $1 RETURNING id`, []any{f.run}, &device)
			f.mustExec(t, `UPDATE runs SET device_id = $2 WHERE id = $1`, f.run, device)
		}
		f.mustExecute(t)
		var background bool
		f.mustScan(t, `SELECT background FROM runs WHERE parent_run_id = $1`, []any{f.run}, &background)
		if background != at {
			t.Errorf("%s: its delegate is in the background: %v", name, background)
		}
	}
}
