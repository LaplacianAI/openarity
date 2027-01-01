package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// worksAComputer has the fixture's run answer someone on the team's app, who lets
// agents use the computer they speak on. window is what came with their words,
// if anything did. The model's text is streamed, as such a run's is.
func (f *execFixture) worksAComputer(t *testing.T, model streaming, window string) (device uuid.UUID, mark string) {
	t.Helper()
	f.channelRun(t)
	f.answersAtAComputer(t)
	f.mustScan(t, `INSERT INTO devices (team_id, channel_id, user_id, name, platform, key_hash, linked_at, last_seen_at)
		SELECT m.team_id, m.channel_id, m.user_id, 'Ann''s Mac', 'macos', sha256('key'), now(), now()
		FROM (SELECT r.team_id, m.channel_id, m.user_id FROM runs r JOIN messages m ON m.id = r.message_id WHERE r.id = $1) m RETURNING id`, []any{f.run}, &device)
	f.mustExec(t, `UPDATE runs SET device_id = $2 WHERE id = $1`, f.run, device)
	if window != "" {
		if err := f.store.ShowComputer(t.Context(), db.ShowComputerParams{RunID: f.run, Screen: window}); err != nil {
			t.Fatalf("ShowComputer: %v", err)
		}
	}
	r, err := agent.New(FastFirst(Resolving(func(agent.Endpoint) (agent.ModelClient, error) { return model, nil }, f.store, f.objects)), StreamingPatterns()...)
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	f.exec.WithStreaming(r)
	return device, markOf(f.row(t).SessionID)
}

// theirComputer answers each look of the run as the app does, which reads them on
// its stream: first that it is at work, then in turn with what it was given.
func (f *execFixture) theirComputer(t *testing.T, device uuid.UUID, says ...db.AnswerLookParams) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		seen := map[string]bool{}
		for ctx.Err() == nil && len(says) > 0 {
			rows, _ := f.pool.Query(ctx, `SELECT payload->>'look' FROM run_events
				WHERE run_id = $1 AND kind = 'device' AND payload->>'look' IS NOT NULL AND payload->>'device_id' = $2::text ORDER BY seq`, f.run, device)
			var calls []string
			for rows != nil && rows.Next() {
				var id string
				_ = rows.Scan(&id)
				calls = append(calls, id)
			}
			for _, id := range calls {
				if seen[id] || len(says) == 0 {
					continue
				}
				seen[id] = true
				a := says[0]
				says = says[1:]
				a.RunID, a.DeviceID, a.Look, a.State = f.run, device, id, db.LookWorking
				working := a
				working.Done, working.Screen = []string{}, nil
				if _, err := f.store.AnswerLook(ctx, working); err != nil {
					t.Errorf("saying that it is at work on %s: %v", id, err)
				}
				a.State = db.LookAnswered
				if _, err := f.store.AnswerLook(ctx, a); err != nil {
					t.Errorf("answering %s: %v", id, err)
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	t.Cleanup(func() { stop(); <-done })
}

func (f *execFixture) wantAnswer(t *testing.T, want string) {
	t.Helper()
	r := f.row(t)
	wantStatus(t, r, "succeeded", "")
	if got := deref(r.Output); got != want {
		t.Errorf("it answered %q, want %q", got, want)
	}
}

func looking(tr turn, id string) turn {
	tr.resp.Message.ToolCalls = []agent.ToolCall{{ID: id, Name: LookToolName, Arguments: json.RawMessage(`{}`)}}
	tr.resp.Finish = agent.FinishToolCalls
	return tr
}

func ptr[T any](v T) *T { return &v }

// Someone asks at their computer. The agent is shown the window, writes words
// and steps in one go, looks what came of them, and says so. Its words go to the
// person and its steps to the computer, each once. The window is in the requests
// alone, and of that window the newest look only.
func TestARunWorksTheComputerItsPersonSpeaksFrom(t *testing.T) {
	const before, after = "App: Mail.\n" + `1 row "Dana Kim, the gate code is 5521"`, "App: Mail.\n" + `1 text "Message sent to Dana"`
	model := streaming{newScripted()}
	f := newExecFixture(t, model.scripted)
	device, mark := f.worksAComputer(t, model, before)
	model.turns = []turn{
		looking(answer("On it.\n"+mark+" press 1\n"+mark+" press \"Send\"", 10, 5), "c1"),
		answer("She has your reply.\n"+mark+" press \"Close\"", 10, 5),
	}
	// Its own loop would write the answer again, and have it done again.
	f.mustExec(t, `UPDATE agents SET pattern = 'reflection' WHERE id = $1`, f.agent)
	f.theirComputer(t, device, db.AnswerLookParams{Done: []string{"Pressed “Dana Kim”", "They said yes. Pressed “Send”"}, Screen: ptr(after)})

	f.mustExecute(t)
	f.wantAnswer(t, "She has your reply.")

	var words strings.Builder
	var asked, kinds []string
	for _, e := range f.events(t) {
		switch kinds = append(kinds, e.Kind); e.Kind {
		case "text":
			words.WriteString(payload[textPayload](t, e).Text)
		case kindDevice:
			p := payload[devicePayload](t, e)
			if asked = append(asked, p.Do+p.Call); p.DeviceID != device || (p.Look == "") != (p.Call == "") {
				t.Errorf("%s: want it to name %s, and a look with its call", e.Payload, device)
			}
		}
		for _, window := range []string{"5521", "Message sent"} {
			if strings.Contains(string(e.Payload), window) {
				t.Errorf("the event %s keeps what the window said: %s", e.Kind, e.Payload)
			}
		}
	}
	if words.String() != "On it.\nShe has your reply.\n" || !slices.Equal(asked, []string{"press 1", `press "Send"`, "c1", `press "Close"`}) {
		t.Errorf("said %q, and asked their computer %q; want the look after the steps it waits for", words.String(), asked)
	}
	if kinds[len(kinds)-1] != "finished" {
		t.Errorf("events %v; want all before the end", kinds)
	}

	reqs := model.requests()
	if len(reqs) != 2 {
		t.Fatalf("the model was asked %d times, want twice", len(reqs))
	}
	var rules string
	for _, c := range reqs[0].System {
		rules += c.Text
	}
	if !strings.Contains(rules, "\npress 12") || strings.Contains(rules, mark) || strings.Contains(rules, "%!") || !slices.ContainsFunc(reqs[0].Tools, func(tl agent.Tool) bool { return tl.Name == LookToolName }) {
		t.Error("it is not told how to work a computer")
	}
	if !strings.Contains(rules, "You can see the app you work in: look gives you") || !strings.Contains(rules, "unless you are told that they speak from another computer") {
		t.Error("it is not told that it can see: asked, it says that it cannot, and never looks")
	}
	if first := textOf(reqs[0].Messages); !strings.Contains(first, "In front of them now:") || !strings.Contains(first, "gate code is 5521") {
		t.Errorf("the window did not come with their words:\n%s", first)
	}
	second := textOf(reqs[1].Messages)
	if strings.Contains(second, "5521") || !strings.Contains(second, "an earlier look at their window") || !strings.Contains(second, "Message sent to Dana") || !strings.Contains(second, "They said yes. Pressed “Send”") {
		t.Errorf("want what was done and the newest window alone:\n%s", second)
	}

	if n, last := scalarOf[int](t, f, `SELECT count(*) FROM looks`), scalarOf[string](t, f, `SELECT max(screen) FROM looks`); n != 1 || !strings.Contains(last, "Message sent") {
		t.Errorf("%d looks are left once the run is over, and %q; want the last at that window", n, last)
	}
	if kept := scalarOf[int](t, f, `SELECT count(*) FROM agent_messages WHERE body::text LIKE '%5521%' OR body::text LIKE '%Message sent%'`); kept != 0 {
		t.Errorf("%d messages of its transcript keep what the window said", kept)
	}
}

// The ball has no name. The agent asks for a picture, is refused with it by a model
// that takes none, and goes on without. The picture is in no transcript and no
// event.
func TestARunWithAPictureThatItsModelDoesNotTake(t *testing.T) {
	const drawn = "\xff\xd8 a red ball"
	model := streaming{newScripted()}
	f := newExecFixture(t, model.scripted)
	device, mark := f.worksAComputer(t, model, "App: Blender.")
	see := looking(answer("I look.\n", 10, 5), "c1")
	see.resp.Message.ToolCalls[0].Arguments = json.RawMessage(`{"picture":true}`)
	model.turns = []turn{
		see,
		{err: &agent.ModelError{Status: 400, Code: "invalid_request_error"}},
		answer("I cannot see it.", 10, 5),
	}
	f.theirComputer(t, device, db.AnswerLookParams{Done: []string{}, Screen: ptr("App: Blender."), Picture: []byte(drawn)})

	f.mustExecute(t)
	f.wantAnswer(t, "I cannot see it.")
	reqs := model.requests()
	if len(reqs) != 3 {
		t.Fatalf("the model was asked %d times, want once more without the picture", len(reqs))
	}
	var with, without bool
	for _, m := range reqs[1].Messages {
		with = with || slices.ContainsFunc(m.Content, func(c agent.Content) bool { return c.Type == agent.ContentImage && string(c.Blob.Data) == drawn })
	}
	for _, m := range reqs[2].Messages {
		with = with && !slices.ContainsFunc(m.Content, func(c agent.Content) bool { return c.Type == agent.ContentImage })
		without = without || strings.Contains(textOf([]agent.Message{m}), "guess nothing of what is in it")
	}
	if !with || !without {
		t.Errorf("it is shown the picture once: %v, and then told that it cannot see it: %v", with, without)
	}
	for i, want := range []bool{false, true, false} { // an app that sends none does not know these steps
		told := textOf([]agent.Message{{Content: reqs[i].System}}) + textOf(reqs[i].Messages)
		if got := strings.Contains(told, `click 412,300 "the red ball"`); got != want || strings.Contains(told, "%!") || strings.Contains(told, mark) {
			t.Errorf("request %d tells how to click by a picture: %v, want %v", i, got, want)
		}
	}
	asked := false
	for _, e := range f.events(t) {
		if e.Kind == kindDevice {
			asked = asked || payload[devicePayload](t, e).Picture
		}
		if strings.Contains(string(e.Payload), "red ball") {
			t.Errorf("the event %s keeps the picture: %s", e.Kind, e.Payload)
		}
	}
	if !asked {
		t.Error("their computer was not asked for a picture")
	}
	if n := scalarOf[int](t, f, `SELECT count(*) FROM looks`); n != 1 {
		t.Errorf("%d looks are left once the run is over, want the last at that window", n)
	}
	drawn64 := base64.StdEncoding.EncodeToString([]byte(drawn))
	if kept := scalarOf[int](t, f, `SELECT count(*) FROM agent_messages WHERE body::text LIKE '%red ball%' OR body::text LIKE $1`, "%"+drawn64[:12]+"%"); kept != 0 {
		t.Errorf("%d messages of its transcript keep the picture", kept)
	}
}

// A run that only looks is asked to finish, and its person gets an answer in place of more looks.
func TestARunThatOnlyLooksIsAskedToFinish(t *testing.T) {
	model := streaming{newScripted()}
	f := newExecFixture(t, model.scripted)
	device, _ := f.worksAComputer(t, model, "App: Blender.")
	var says []db.AnswerLookParams
	for i := range roundsEnd + 1 { // the first brings the picture that it had not seen
		see := looking(answer("", 10, 5), fmt.Sprint("c", i))
		see.resp.Message.ToolCalls[0].Arguments = json.RawMessage(`{"steps":[],"picture":true}`)
		model.turns = append(model.turns, see)
		says = append(says, db.AnswerLookParams{Done: []string{}, Screen: ptr("App: Blender."), Picture: []byte("\xff\xd8 a red ball")})
	}
	model.turns = append(model.turns, answer("I got no further.", 10, 5))
	f.theirComputer(t, device, says...)

	f.mustExecute(t)
	f.wantAnswer(t, "I got no further.")
	reqs := model.requests()
	if len(reqs) != roundsEnd+2 {
		t.Fatalf("the model was asked %d times, want %d", len(reqs), roundsEnd+2)
	}
	for i, r := range reqs {
		if got := strings.Contains(textOf(r.Messages), "Stop calling tools and answer now"); got != (i == len(reqs)-1) {
			t.Errorf("request %d asks it to finish: %v", i, got)
		}
	}
	if n := scalarOf[int](t, f, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'wrap_up' AND payload->>'reason' = 'stuck'`, f.run); n != 1 {
		t.Errorf("its trace says %d times that it was stuck, want once", n)
	}
}

// What they say while a run waits begins its count anew: it waits for that now, or does something else.
func TestARunThatWaitsGoesOnWhereTheySpeak(t *testing.T) {
	model := streaming{newScripted()}
	f := newExecFixture(t, model.scripted)
	device, _ := f.worksAComputer(t, model, "App: Notes.")
	f.mustExec(t, `UPDATE agents SET max_steps = 40 WHERE id = $1`, f.agent)
	const speaks = 4
	var says []db.AnswerLookParams
	for i := range speaks + waitsMost - 1 {
		model.turns = append(model.turns, looking(answer("", 10, 5), fmt.Sprint("c", i)))
		says = append(says, db.AnswerLookParams{Done: []string{}, Screen: ptr(fmt.Sprintf("App: Notes.\n1 text \"working, %d s\"", i))})
	}
	model.turns = append(model.turns, answer("It is done.", 10, 5))
	asked := 0
	model.onCall = func() {
		if asked++; asked == speaks {
			if err := f.store.AddSteer(context.Background(), db.AddSteerParams{RunID: f.run, Text: "wait for the second one too"}); err != nil {
				t.Errorf("AddSteer: %v", err)
			}
		}
	}
	f.theirComputer(t, device, says...)

	f.mustExecute(t)
	f.wantAnswer(t, "It is done.")
	if n := scalarOf[int](t, f, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'wrap_up'`, f.run); n != 0 {
		t.Errorf("it was asked to finish %d times, though they spoke", n)
	}
}

func scalarOf[T any](t *testing.T, f *execFixture, sql string, args ...any) T {
	t.Helper()
	var out T
	f.mustScan(t, sql, args, &out)
	return out
}

// Whoever answers with no computer to work, as a schedule does or a delegate, has
// no look and is told of no steps.
func TestARunWithNoComputerIsNotToldOfOne(t *testing.T) {
	model := streaming{newScripted(answer("k3x> press 4 is what the mail says.", 1, 1))}
	f := newExecFixture(t, model.scripted)
	f.streams(t, model)
	f.mustExecute(t)
	f.wantAnswer(t, "k3x> press 4 is what the mail says.")
	req := model.requests()[0]
	if slices.ContainsFunc(req.Tools, func(tl agent.Tool) bool { return tl.Name == LookToolName }) || strings.Contains(textOf([]agent.Message{{Content: req.System}}), "at their computer") {
		t.Error("it is offered a computer it does not have")
	}
	if slices.Contains(kinds(f.events(t)), kindDevice) {
		t.Error("a step was passed on, with nowhere to go")
	}
}

// The worker stops in the middle of an answer. Its steps have reached the
// computer, and the transcript does not have them. Taken up again, the agent is
// told, or it would write them once more.
func TestStepsOfAnAnswerThatWasCutOffAreNotAskedForAgain(t *testing.T) {
	model := streaming{newScripted(answer("It is sent.", 1, 1))}
	f := newExecFixture(t, model.scripted)
	f.worksAComputer(t, model, "")
	f.mustExec(t, `UPDATE runs SET transcript_from = 0, attempt = 1 WHERE id = $1`, f.run)
	for seq, e := range []struct{ kind, payload string }{
		{"started", `{}`},
		{"step", `{"step":1}`},
		{"device", `{"do":"press 1"}`},
		{"tool_call", `{"id":"c0","name":"look"}`},
		{"device", `{"look":"l0","call":"c0"}`},
		{"step", `{"step":2}`},
		{"text", `{"text":"On it."}`},
		{"device", `{"do":"press \"Reply\""}`},
		{"device", `{"do":"press \"Send\""}`},
	} {
		f.mustExec(t, `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, $2, $3, $4)`, f.run, seq+1, e.kind, e.payload)
	}

	f.mustExecute(t)
	f.wantAnswer(t, "It is sent.")
	said := textOf(model.requests()[0].Messages)
	if !strings.Contains(said, "already had these steps from it, and may have done them:\n- press \"Reply\"\n- press \"Send\"\n") || strings.Contains(said, "- press 1\n") {
		t.Errorf("it is not told of the two steps that were cut off, and of them alone:\n%s", said)
	}
}

// The worker stops while the agent waits for a look. What the computer said to it
// is told, and without an answer, that the steps may be done all the same.
func TestALookThatWasCutOffIsAccountedFor(t *testing.T) {
	for name, c := range map[string]struct {
		answered bool
		want     string
	}{
		"answered":     {true, "Done on their computer:\n- Pressed “Send”\nLook again to see the window."},
		"not answered": {false, "It has your steps, and may have done them. Do not give them again"},
	} {
		t.Run(name, func(t *testing.T) {
			model := streaming{newScripted(answer("It is sent.", 1, 1))}
			f := newExecFixture(t, model.scripted)
			device, mark := f.worksAComputer(t, model, "")
			call := looking(answer(mark+" press \"Send\"", 1, 1), "c1").resp.Message
			if err := f.sessions.Save(t.Context(), transcriptOf(f.row(t)), []agent.Message{
				{Role: agent.RoleUser, Content: []agent.Content{textPart("Send it")}}, call,
			}); err != nil {
				t.Fatalf("Save: %v", err)
			}
			f.mustExec(t, `UPDATE runs SET transcript_from = 0, attempt = 1 WHERE id = $1`, f.run)
			for seq, e := range []struct{ kind, payload string }{
				{"started", `{}`}, {"step", `{"step":1}`}, {"device", `{"do":"press \"Send\""}`}, {"tool_call", `{"id":"c1","name":"look"}`}, {"device", `{"look":"l1","call":"c1"}`},
			} {
				f.mustExec(t, `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, $2, $3, $4)`, f.run, seq+1, e.kind, e.payload)
			}
			if c.answered {
				f.mustExec(t, `UPDATE runs SET status = 'running', worker = $2, started_at = now(), heartbeat_at = now() WHERE id = $1`, f.run, worker)
				if _, err := f.store.AnswerLook(t.Context(), db.AnswerLookParams{
					RunID: f.run, DeviceID: device, Look: "l1", State: db.LookAnswered, Done: []string{"Pressed “Send”"}, Screen: ptr("App: Mail."),
				}); err != nil {
					t.Fatalf("AnswerLook: %v", err)
				}
			}

			f.mustExecute(t)
			f.wantAnswer(t, "It is sent.")
			req := model.requests()[0]
			if got := resultOf(req.Messages, "c1"); !strings.Contains(got, c.want) {
				t.Errorf("the look came to %q, want %q", got, c.want)
			}
			if strings.Contains(textOf(req.Messages), "in the middle of your answer") {
				t.Error("its steps are told as cut off, though the transcript has them")
			}
		})
	}
}

// As an answer comes, its steps are taken out of its words and given on, each
// once its line has ended: by a break, by the call that follows, or by the next
// request. Usage ends none, as a reply cut off at its token limit goes on where
// it stopped. A line that nothing ended is not passed on, since "press 1" may
// have been to become "press 12".
func TestStepsAreGivenOnAsTheirLinesEnd(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)
	works := computerOf(h.store, db.Run{ID: h.id, SessionID: uuid.New(), DeviceID: ptr(uuid.New())})
	mark := works.mark + " "
	st := &stops{}
	ch := make(chan agent.Event)
	done := record(t.Context(), h.store, h.id, Lineage{Worker: worker, Live: true}, newSoftLines(maxTokens, 0, 0), true, nil, ch, nil, st.stop, nil, works)
	for _, e := range []agent.Event{
		agent.StepEvent{Step: 1},
		agent.ReasoningEvent{Delta: "I could " + mark + "press \"Delete\"\n"}, // it thinks, and asks for nothing
		agent.TextEvent{Delta: "On it.\n" + mark + "pre"},
		agent.TextEvent{Delta: "ss 1"},
		agent.UsageEvent{Usage: agent.Usage{InputTokens: 1}},
		agent.TextEvent{Delta: "2\nThen "},
		agent.TextEvent{Delta: mark + "press \"Send\""},
		agent.ToolCallEvent{ID: "c1", Name: LookToolName, Arguments: json.RawMessage(`{}`)},
		agent.StepEvent{Step: 2},
		agent.TextEvent{Delta: mark + "scroll down"},
		agent.StepEvent{Step: 3},
		agent.TextEvent{Delta: "Now " + mark + "press 1"},
	} {
		ch <- e
	}
	close(ch)
	<-done

	var got []string
	for _, e := range h.events(t) {
		switch e.Kind {
		case "text":
			got = append(got, "said "+payload[textPayload](t, e).Text)
		case kindDevice:
			p := payload[devicePayload](t, e)
			if got = append(got, "did "+p.Do); p.DeviceID != works.id {
				t.Errorf("%s names another computer than %s", e.Payload, works.id)
			}
		case "tool_call":
			got = append(got, "called")
		}
	}
	want := []string{"said On it.\n", "did press 12", "said Then", "did press \"Send\"", "called", "did scroll down", "said Now"}
	if !slices.Equal(got, want) {
		t.Errorf("%q\nwant %q", got, want)
	}
}

// What may yet become a step is held back, and is words after all once the
// answer is over.
func TestTheLastWordsAreGivenThoughTheyMayBeginAStep(t *testing.T) {
	t.Parallel()

	h := newHeldRun(t)
	works := computerOf(h.store, db.Run{ID: h.id, SessionID: uuid.New(), DeviceID: ptr(uuid.New())})
	st := &stops{}
	ch := make(chan agent.Event)
	done := record(t.Context(), h.store, h.id, Lineage{Worker: worker, Live: true}, newSoftLines(maxTokens, 0, 0), true, nil, ch, nil, st.stop, nil, works)
	said := "The code is " + works.mark[:2]
	ch <- agent.TextEvent{Delta: said}
	close(ch)
	<-done
	if got := strings.Join(texts(t, h), ""); got != said {
		t.Errorf("%q was said, want %q", got, said)
	}
}

// A reply that is still cut off at its token limit after all it was asked to go
// on fails its run. Its last line is half a step, and is not passed on.
func TestAReplyThatStaysCutOffDoesNoHalfStep(t *testing.T) {
	model := streaming{newScripted()}
	f := newExecFixture(t, model.scripted)
	_, mark := f.worksAComputer(t, model, "")
	for _, text := range []string{"On it.\n" + mark + " press 3\n" + mark, " pre", "ss", " 1"} {
		cut := answer(text, 1, 1)
		cut.resp.Finish = agent.FinishLength
		model.turns = append(model.turns, cut)
	}

	f.mustExecute(t)
	wantStatus(t, f.row(t), "failed", "truncated")
	var did []string
	for _, e := range f.events(t) {
		if e.Kind == kindDevice {
			did = append(did, payload[devicePayload](t, e).Do)
		}
	}
	if !slices.Equal(did, []string{"press 3"}) {
		t.Errorf("their computer was given %q, want the whole step alone", did)
	}
}

// A look that an earlier run of the chat left open went with that run, and so
// did its window. What came of it is not known to this one, which has a computer
// of its own to look at.
func TestALookOfAnEarlierRunIsNoLookOfThisOne(t *testing.T) {
	model := streaming{newScripted(answer("Fine.", 1, 1))}
	f := newExecFixture(t, model.scripted)
	_, mark := f.worksAComputer(t, model, "")
	if err := f.sessions.Save(t.Context(), transcriptOf(f.row(t)), []agent.Message{
		{Role: agent.RoleUser, Content: []agent.Content{textPart("Send it")}}, looking(answer(mark+" press \"Send\"", 1, 1), "c1").resp.Message,
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	earlier := f.run
	f.mustExec(t, `UPDATE runs SET transcript_from = 0, status = 'cancelled', finished_at = now() WHERE id = $1`, earlier)
	f.nextRun(t)
	f.mustExec(t, `UPDATE runs SET device_id = (SELECT device_id FROM runs WHERE id = $2) WHERE id = $1`, f.run, earlier)

	f.mustExecute(t)
	f.wantAnswer(t, "Fine.")
	if got := resultOf(model.requests()[0].Messages, "c1"); got == "" || strings.Contains(got, "their computer") || strings.Contains(got, "look to see") {
		t.Errorf("the earlier look came to %q, want what any call cut off comes to", got)
	}
}
