package agent

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// noteSession is the session id every test here opens, as sessionOn does.
const noteSession = "s1"

// noteStore is a fakeStore that also holds notes, as a store implementing
// NoteTaking does: each is handed over once.
type noteStore struct {
	*fakeStore
	notes  map[string][]string
	onTake error
}

func newNoteStore() *noteStore {
	return &noteStore{fakeStore: newFakeStore(), notes: map[string][]string{}}
}

func (n *noteStore) TakeNotes(_ context.Context, session string) ([]string, error) {
	if n.onTake != nil {
		return nil, n.onTake
	}
	out := n.notes[session]
	delete(n.notes, session)
	return out, nil
}

var _ NoteTaking = (*noteStore)(nil)

const storedNote = "<report agent=\"billing\">refund re_1 issued</report>"

// errNotesDown is the failure a noteStore that cannot be read gives.
var errNotesDown = errors.New("postgres is down")

func runEcho(t *testing.T, session Session, calls int) (*recordingClient, Result, []Event, error) {
	t.Helper()

	inner := &recordingClient{}
	runner, err := New(func(Endpoint) (ModelClient, error) { return inner, nil }, &echoPattern{calls: calls})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	events := make(chan Event, 64)
	result, err := runner.Run(t.Context(), Spec{Pattern: "echo", MaxSteps: 1, Session: session}, nil, Endpoint{}, events)
	close(events)
	var seen []Event
	for e := range events {
		seen = append(seen, e)
	}
	return inner, result, seen, err
}

// indexOf is where the message whose text is exactly want sits, or -1.
func indexOf(msgs []Message, want string) int {
	return slices.IndexFunc(msgs, func(m Message) bool { return text(m) == want })
}

// A note left in the store reaches the model word for word, never framed as
// something the user said, and is not announced as a steer: it is the
// caller's words, as Run.Note's are.
func TestANoteLeftInTheStoreReachesTheModelWordForWord(t *testing.T) {
	store := newNoteStore()
	store.notes[noteSession] = []string{storedNote}

	inner, _, events, err := runEcho(t, sessionOn(t, store), 1)
	if err != nil {
		t.Fatalf("Run() = %v", err)
	}

	sent := inner.requests()[0].Messages
	if n := countSteerMessages(sent, storedNote); n != 1 {
		t.Fatalf("the first request carries the note %d times, want 1:\n%+v", n, sent)
	}
	if at := indexOf(sent, storedNote); at < 0 || sent[at].Role != RoleUser {
		t.Errorf("the note is not sent word for word as a message of its own:\n%+v", sent)
	}
	for _, e := range events {
		if _, ok := e.(SteerEvent); ok {
			t.Errorf("the note was announced as a steer: %+v", e)
		}
	}
}

// A note is taken once and stays exactly where it arrived on every later
// request, as a steer does: it is not added again, nor moved as the
// transcript grows.
func TestANoteFromTheStoreIsSentOnceAndStaysWhereItArrived(t *testing.T) {
	store := newNoteStore()
	store.notes[noteSession] = []string{storedNote}

	inner, result, _, err := runEcho(t, sessionOn(t, store), 3)
	if err != nil {
		t.Fatalf("Run() = %v", err)
	}

	// It arrived at the first request, which held no message yet.
	for i, req := range inner.requests() {
		if n := countSteerMessages(req.Messages, storedNote); n != 1 {
			t.Fatalf("request %d carries the note %d times, want 1", i+1, n)
		}
		if at := indexOf(req.Messages, storedNote); at != 0 {
			t.Errorf("request %d has the note at %d, want 0, where it arrived", i+1, at)
		}
	}
	if n := countSteerMessages(result.Messages, storedNote); n != 1 {
		t.Errorf("the transcript handed back carries the note %d times, want 1", n)
	}
}

// Steers, notes and a wrap-up taken for the same request go out in that
// order, each once, the steers as the user's words and the rest as they are;
// two notes with the same words are two notes.
func TestStoredSteersNotesAndAWrapUpKeepTheirOrderAndWords(t *testing.T) {
	store := newNoteStore()
	store.steers[noteSession] = []string{"check the lease"}
	store.notes[noteSession] = []string{"first report", "second report", "second report"}
	box := &steerBox{}
	if err := box.wrap("wrap up now"); err != nil {
		t.Fatal(err)
	}
	client, inner := steering(box, nil)
	client.session = sessionOn(t, store)

	if _, err := client.Complete(t.Context(), Request{Messages: []Message{say(RoleUser, "review it")}}); err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, m := range inner.requests()[0].Messages[1:] {
		got = append(got, text(m))
	}
	want := []string{
		"The user sent this while you were working:\ncheck the lease",
		"first report", "second report", "second report",
		"wrap up now",
	}
	if !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}

// An empty note says nothing, and is not sent as an empty message.
func TestAnEmptyNoteIsNotSent(t *testing.T) {
	store := newNoteStore()
	store.notes[noteSession] = []string{"", storedNote}

	inner, _, _, err := runEcho(t, sessionOn(t, store), 1)
	if err != nil {
		t.Fatalf("Run() = %v", err)
	}
	if sent := inner.requests()[0].Messages; len(sent) != 1 || text(sent[0]) != storedNote {
		t.Errorf("sent %d messages; want only the note that says something:\n%+v", len(sent), sent)
	}
}

// A streamed request carries the notes as a completed one does.
func TestAStreamedRequestCarriesTheNotes(t *testing.T) {
	store := newNoteStore()
	store.notes[noteSession] = []string{storedNote}
	client, inner := steering(&steerBox{}, nil)
	client.session = sessionOn(t, store)

	if _, err := client.Stream(t.Context(), Request{Messages: []Message{say(RoleUser, "review it")}}); err != nil {
		t.Fatal(err)
	}
	if at := indexOf(inner.requests()[0].Messages, storedNote); at != 1 {
		t.Errorf("the streamed request has the note at %d, want 1", at)
	}
}

// A note taken in one turn stays in the transcript, once and where it
// arrived, when a steer left pending continues the run into another.
func TestANoteSurvivesAContinuationOnce(t *testing.T) {
	store := newNoteStore()
	store.notes[noteSession] = []string{storedNote}
	inner, publish := steerOnEveryCall(t, "actually, look in vault.go")
	runner, err := New(func(Endpoint) (ModelClient, error) { return inner, nil }, &echoPattern{})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}

	spec := Spec{Pattern: "echo", MaxSteps: 1, SteerContinuations: 1, Session: sessionOn(t, store)}
	run := runner.Start(t.Context(), spec, nil, Endpoint{}, nil)
	publish(run)
	result, err := run.Wait()
	if err != nil {
		t.Fatalf("Wait() = %v", err)
	}

	reqs := inner.requests()
	if len(reqs) != 2 {
		t.Fatalf("the pattern ran %d times, want 2: the steer continues the run", len(reqs))
	}
	for i, req := range reqs {
		if n := countSteerMessages(req.Messages, storedNote); n != 1 {
			t.Errorf("turn %d's request carries the note %d times, want 1", i+1, n)
		}
		if at := indexOf(req.Messages, storedNote); at != 0 {
			t.Errorf("turn %d's request has the note at %d, want 0", i+1, at)
		}
	}
	if n := countSteerMessages(result.Messages, storedNote); n != 1 {
		t.Errorf("the transcript handed back carries the note %d times, want 1", n)
	}
}

// A store that cannot hand its notes over stops the run, as one that cannot
// hand over its steers does: whoever left a note would otherwise believe it
// was read. The steers it did hand over come back unapplied, not lost.
func TestANoteStoreThatCannotBeReadStopsTheRunAndHandsBackItsSteers(t *testing.T) {
	store := newNoteStore()
	store.steers[noteSession] = []string{"check the lease"}
	store.onTake = errNotesDown

	_, result, _, err := runEcho(t, sessionOn(t, store), 1)
	if !errors.Is(err, errNotesDown) {
		t.Fatalf("Run() = %v; want the store's failure", err)
	}
	if !slices.Equal(result.UnappliedSteers, []string{"check the lease"}) {
		t.Errorf("UnappliedSteers = %q; want the steer taken before the notes failed", result.UnappliedSteers)
	}
}

// ownNotes is a Session of the caller's own, not one Open made, that hands
// over notes itself.
type ownNotes struct {
	Session
	notes []string
}

func (o *ownNotes) TakeNotes(context.Context) ([]string, error) {
	out := o.notes
	o.notes = nil
	return out, nil
}

// A Session written by the caller hands over notes through
// NoteTakingSession, with no store behind it that knows of notes.
func TestASessionOfTheCallersOwnHandsOverItsNotes(t *testing.T) {
	session := &ownNotes{Session: sessionOn(t, newFakeStore()), notes: []string{storedNote}}

	inner, _, _, err := runEcho(t, session, 1)
	if err != nil {
		t.Fatalf("Run() = %v", err)
	}
	if n := countSteerMessages(inner.requests()[0].Messages, storedNote); n != 1 {
		t.Errorf("the request carries the note %d times, want 1", n)
	}
}

// A store that holds no notes is a store as before: a session on it hands
// over none, and asks nothing.
func TestASessionOnAStoreWithoutNotesHandsOverNone(t *testing.T) {
	taker, ok := sessionOn(t, newFakeStore()).(NoteTakingSession)
	if !ok {
		t.Fatal("a session Open made is no NoteTakingSession")
	}
	notes, err := taker.TakeNotes(t.Context())
	if err != nil || notes != nil {
		t.Errorf("TakeNotes() = %v, %v; want none and no error", notes, err)
	}
}
