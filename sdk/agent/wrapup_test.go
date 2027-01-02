package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

const wrapText = "Your token budget is nearly spent. Stop calling tools and answer now with what you have."

func TestAWrapUpReachesTheModelAsTheCallersWords(t *testing.T) {
	box := &steerBox{}
	var announced []Event
	client, inner := steering(box, func(e Event) { announced = append(announced, e) })

	if err := box.wrap(wrapText); err != nil {
		t.Fatalf("wrap() = %v", err)
	}
	msgs := []Message{say(RoleUser, "review it")}
	if _, err := client.Complete(t.Context(), Request{Messages: msgs}); err != nil {
		t.Fatal(err)
	}

	sent := inner.requests()[0].Messages
	if len(sent) != 2 || text(sent[1]) != wrapText {
		t.Fatalf("sent %d messages ending %q; the wrap-up must arrive word for word", len(sent), text(sent[len(sent)-1]))
	}
	if strings.Contains(text(sent[1]), "The user sent this") {
		t.Fatalf("the wrap-up is phrased as the user's")
	}
	if len(announced) != 0 {
		t.Fatalf("the wrap-up was announced as a steer: %+v", announced)
	}

	// It stays where it arrived on every later request, as a steer does.
	msgs = append(msgs, say(RoleAssistant, "here is what I found"))
	if _, err := client.Complete(t.Context(), Request{Messages: msgs}); err != nil {
		t.Fatal(err)
	}
	if got := inner.requests()[1].Messages; len(got) != 3 || text(got[1]) != wrapText {
		t.Fatalf("the wrap-up moved or vanished on the next request")
	}
}

func TestEveryToolRefusesOnceAWrapUpIsAsked(t *testing.T) {
	box := &steerBox{}
	ran := 0
	tools := refusingAfterWrapUp([]Tool{{Name: "get_diff", Invoke: func(context.Context, json.RawMessage) (string, error) {
		ran++
		return "the diff", nil
	}}}, box)

	if out, err := tools[0].Invoke(t.Context(), nil); err != nil || out != "the diff" {
		t.Fatalf("before a wrap-up the tool returned %q, %v", out, err)
	}
	_ = box.wrap(wrapText)
	_, err := tools[0].Invoke(t.Context(), nil)
	if err == nil || err.Error() != wrapText {
		t.Fatalf("after a wrap-up the tool returned %v, want the wrap-up's words", err)
	}
	if ran != 1 {
		t.Fatalf("the tool ran %d times; after a wrap-up it must not run", ran)
	}
}

func TestSkillToolsRefuseAfterAWrapUpToo(t *testing.T) {
	pattern := &callingPattern{}
	runner, _ := New(func(Endpoint) (ModelClient, error) { return &scripted{}, nil }, pattern)
	run := runner.Start(t.Context(), Spec{
		Pattern: "calling", MaxSteps: 1,
		Skills: []Skill{{
			Name: "rubric", Description: "how to rate",
			Body: func(context.Context) (string, error) { return "P0 when data is lost", nil },
		}},
	}, nil, Endpoint{}, nil)
	if _, err := run.Wait(); err != nil {
		t.Fatal(err)
	}
	// The tools outlive the run; reopen its box to ask for a wrap-up on them.
	run.box.finished = false
	if err := run.box.wrap(wrapText); err != nil {
		t.Fatal(err)
	}

	for _, tool := range pattern.tools {
		if tool.Name != SkillToolName {
			continue
		}
		if _, err := tool.Invoke(t.Context(), json.RawMessage(`{"name":"rubric"}`)); err == nil {
			t.Fatalf("the skill tool loaded a skill after a wrap-up")
		}
		return
	}
	t.Fatalf("no %s tool reached the pattern", SkillToolName)
}

func TestAWrapUpAskedTwiceKeepsTheFirst(t *testing.T) {
	box := &steerBox{}
	_ = box.wrap("first")
	_ = box.wrap("second")

	if got, _ := box.refusal(); got != "first" {
		t.Fatalf("refusal = %q, want the first", got)
	}
	_, carried, _ := box.take(1)
	if len(carried) != 1 || carried[0].text != "first" {
		t.Fatalf("carried %+v, want only the first", carried)
	}
}

func TestWrappingUpAFinishedRunSaysSo(t *testing.T) {
	runner, _ := New(func(Endpoint) (ModelClient, error) { return &scripted{}, nil }, &callingPattern{})
	run := runner.Start(t.Context(), Spec{Pattern: "calling", MaxSteps: 1}, nil, Endpoint{}, nil)
	if _, err := run.Wait(); err != nil {
		t.Fatal(err)
	}

	if err := run.WrapUp(wrapText); !errors.Is(err, ErrRunFinished) {
		t.Fatalf("WrapUp() = %v, want ErrRunFinished", err)
	}
}

// A tool that hands back files is stopped as surely as one that returns text.
func TestAToolWithFilesRefusesOnceAWrapUpIsAsked(t *testing.T) {
	box := &steerBox{}
	ran := 0
	tools := refusingAfterWrapUp([]Tool{{Name: "read_attachment", Result: func(context.Context, json.RawMessage) (ToolResult, error) {
		ran++
		return ToolResult{Output: "screen.png"}, nil
	}}}, box)

	if r, _, err := tools[0].Call(t.Context(), nil); err != nil || r.Output != "screen.png" {
		t.Fatalf("before a wrap-up the tool returned %+v, %v", r, err)
	}
	_ = box.wrap(wrapText)
	if _, _, err := tools[0].Call(t.Context(), nil); err == nil || err.Error() != wrapText {
		t.Fatalf("after a wrap-up the tool returned %v, want the wrap-up's words", err)
	}
	if ran != 1 {
		t.Fatalf("the tool ran %d times; after a wrap-up it must not run", ran)
	}
}

const noteText = "The build you started has finished; its log is in build.log."

func TestANoteReachesTheModelAsTheCallersWordsAndRefusesNothing(t *testing.T) {
	box := &steerBox{}
	var announced []Event
	client, inner := steering(box, func(e Event) { announced = append(announced, e) })
	ran := 0
	tools := refusingAfterWrapUp([]Tool{{Name: "get_diff", Invoke: func(context.Context, json.RawMessage) (string, error) {
		ran++
		return "the diff", nil
	}}}, box)

	if err := box.note(noteText); err != nil {
		t.Fatalf("note() = %v", err)
	}
	msgs := []Message{say(RoleUser, "review it")}
	if _, err := client.Complete(t.Context(), Request{Messages: msgs}); err != nil {
		t.Fatal(err)
	}
	sent := inner.requests()[0].Messages
	if len(sent) != 2 || text(sent[1]) != noteText {
		t.Fatalf("sent %d messages ending %q; the note must arrive word for word", len(sent), text(sent[len(sent)-1]))
	}
	if len(announced) != 0 {
		t.Fatalf("the note was announced as a steer: %+v", announced)
	}
	if out, err := tools[0].Invoke(t.Context(), nil); err != nil || out != "the diff" || ran != 1 {
		t.Fatalf("after a note the tool returned %q, %v; a note must refuse nothing", out, err)
	}

	// Sent once: it stays where it arrived, and is not added again.
	msgs = append(msgs, say(RoleAssistant, "still reviewing"))
	if _, err := client.Complete(t.Context(), Request{Messages: msgs}); err != nil {
		t.Fatal(err)
	}
	if got := inner.requests()[1].Messages; len(got) != 3 || text(got[1]) != noteText {
		t.Fatalf("the note moved, vanished or doubled on the next request")
	}
}

func TestANoteToAFinishedRunSaysSo(t *testing.T) {
	runner, _ := New(func(Endpoint) (ModelClient, error) { return &scripted{}, nil }, &callingPattern{})
	run := runner.Start(t.Context(), Spec{Pattern: "calling", MaxSteps: 1}, nil, Endpoint{}, nil)
	if _, err := run.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := run.Note(noteText); !errors.Is(err, ErrRunFinished) {
		t.Fatalf("Note() = %v, want ErrRunFinished", err)
	}
}

// What the user said, the caller's notes and a wrap-up reach the model in the
// order they were given, and only the user's words are announced.
func TestNotesKeepTheirOrderAmongSteersAndAWrapUp(t *testing.T) {
	box := &steerBox{}
	var announced []Event
	client, inner := steering(box, func(e Event) { announced = append(announced, e) })

	for _, err := range []error{box.add("check the docs too"), box.note("first note"), box.note("second note"), box.wrap(wrapText)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := client.Complete(t.Context(), Request{Messages: []Message{say(RoleUser, "review it")}}); err != nil {
		t.Fatal(err)
	}
	sent := inner.requests()[0].Messages
	var got []string
	for _, m := range sent[1:] {
		got = append(got, text(m))
	}
	want := []string{"The user sent this while you were working:\ncheck the docs too", "first note", "second note", wrapText}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("sent %q, want %q", got, want)
	}
	if len(announced) != 1 {
		t.Fatalf("announced %+v, want the user's words alone", announced)
	}
}

// A note still waiting when the run ends is dropped with it, as a wrap-up is.
func TestANoteWaitingWhenTheRunEndsIsDropped(t *testing.T) {
	box := &steerBox{}
	if err := box.note(noteText); err != nil {
		t.Fatal(err)
	}
	if left := box.close(); len(left) != 0 {
		t.Fatalf("close() handed back %q; a note is not the user's to carry on for", left)
	}
	if err := box.note(noteText); !errors.Is(err, ErrRunFinished) {
		t.Fatalf("note() after close = %v, want ErrRunFinished", err)
	}
}

// Notes given from many goroutines while the loop takes them are each in
// the conversation exactly once: carried on every request after the one
// they arrived at, never doubled, none lost.
func TestNotesGivenAtOnceAreEachSentOnce(t *testing.T) {
	box := &steerBox{}
	const n = 100
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := box.note(fmt.Sprintf("note %d", i)); err != nil {
				t.Error(err)
			}
		}()
	}
	for at := range 50 {
		box.take(at) // the loop's requests, while the notes arrive
	}
	wg.Wait()
	_, carried, _ := box.take(50)
	seen := map[string]int{}
	for _, s := range carried {
		seen[s.text]++
	}
	if len(seen) != n || len(carried) != n {
		t.Fatalf("%d notes carried, %d distinct, want %d each once", len(carried), len(seen), n)
	}
}

// An empty Run.Note says nothing and is not sent, as an empty note from a
// store is not; once the run has finished it is refused like any other.
func TestAnEmptyNoteFromTheCallerIsNotSent(t *testing.T) {
	// The run reaches its own model only once Start has handed it back.
	handed := make(chan *Run, 1)
	inner := &recordingClient{}
	asked := 0
	inner.reply = func(Request) Response {
		if asked++; asked == 1 {
			if err := (<-handed).Note(""); err != nil {
				t.Errorf("Note(\"\") = %v; want nil", err)
			}
		}
		return Response{}
	}
	runner, err := New(func(Endpoint) (ModelClient, error) { return inner, nil }, &echoPattern{calls: 2})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}

	run := runner.Start(t.Context(), Spec{Pattern: "echo", MaxSteps: 1}, []Message{say(RoleUser, "review it")}, Endpoint{}, nil)
	handed <- run
	if _, err := run.Wait(); err != nil {
		t.Fatalf("Wait() = %v", err)
	}
	for i, req := range inner.requests() {
		for _, m := range req.Messages {
			if m.Role == RoleUser && text(m) == "" {
				t.Errorf("request %d carries an empty note", i+1)
			}
		}
	}
	if err := run.Note(""); !errors.Is(err, ErrRunFinished) {
		t.Errorf("Note(\"\") after the run = %v; want ErrRunFinished", err)
	}
}

// The request that carries the wrap-up leaves the model its tools, to answer
// or not; the one after is made only because it called one all the same, and
// may only answer. Nothing before a wrap-up, and no note, says so.
func TestAModelThatGoesOnCallingMayOnlyAnswer(t *testing.T) {
	box := &steerBox{}
	client, inner := steering(box, nil)
	ask := func() bool {
		t.Helper()
		if _, err := client.Complete(t.Context(), Request{Messages: []Message{say(RoleUser, "review it")}}); err != nil {
			t.Fatal(err)
		}
		sent := inner.requests()
		return sent[len(sent)-1].NoCalls
	}
	if err := box.note("a note"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if ask() {
			t.Error("a run nobody asked to wrap up may not call")
		}
	}
	if err := box.wrap(wrapText); err != nil {
		t.Fatal(err)
	}
	if ask() {
		t.Error("the model may not call before it has read the wrap-up")
	}
	for range 2 {
		if !ask() {
			t.Error("it went on calling, and still may")
		}
	}
	if _, err := client.Stream(t.Context(), Request{Messages: []Message{say(RoleUser, "review it")}}); err != nil {
		t.Fatal(err)
	}
	if sent := inner.requests(); !sent[len(sent)-1].NoCalls {
		t.Error("a streamed request may still call")
	}
}
