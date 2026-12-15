package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
)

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

const storedNote = "<report agent=\"billing\">refund re_1 issued</report>"

func runEcho(t *testing.T, session Session, calls int) (*recordingClient, []Event, error) {
	t.Helper()

	inner := &recordingClient{}
	runner, err := New(func(Endpoint) (ModelClient, error) { return inner, nil }, &echoPattern{calls: calls})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	events := make(chan Event, 64)
	_, err = runner.Run(t.Context(), Spec{Pattern: "echo", MaxSteps: 1, Session: session}, nil, Endpoint{}, events)
	close(events)
	var seen []Event
	for e := range events {
		seen = append(seen, e)
	}
	return inner, seen, err
}

// A note left in the store reaches the model word for word, never framed as
// something the user said, and is not announced as a steer: it is the
// caller's words, as Run.Note's are.
func TestANoteLeftInTheStoreReachesTheModelWordForWord(t *testing.T) {
	store := newNoteStore()
	store.notes["s1"] = []string{storedNote}

	inner, events, err := runEcho(t, sessionOn(t, store), 1)
	if err != nil {
		t.Fatalf("Run() = %v", err)
	}

	sent := inner.requests()[0].Messages
	if n := countSteerMessages(sent, storedNote); n != 1 {
		t.Fatalf("the first request carries the note %d times, want 1:\n%+v", n, sent)
	}
	for _, m := range sent {
		if strings.Contains(text(m), storedNote) && text(m) != storedNote {
			t.Errorf("the note was sent as %q; want it word for word", text(m))
		}
	}
	for _, e := range events {
		if _, ok := e.(SteerEvent); ok {
			t.Errorf("the note was announced as a steer: %+v", e)
		}
	}
}

// A note is taken once and stays where it arrived on every later request,
// as a steer does: a store's note is not added again, nor moved to the end.
func TestANoteFromTheStoreIsSentOnceAndStaysWhereItArrived(t *testing.T) {
	store := newNoteStore()
	store.notes["s1"] = []string{storedNote}

	inner, _, err := runEcho(t, sessionOn(t, store), 3)
	if err != nil {
		t.Fatalf("Run() = %v", err)
	}

	last := inner.requests()[2].Messages
	if n := countSteerMessages(last, storedNote); n != 1 {
		t.Fatalf("the last request carries the note %d times, want 1", n)
	}
	if text(last[len(last)-1]) == storedNote {
		t.Errorf("the note is last on the third request; want it where it arrived, before the turns that followed")
	}
}

// A steer and a note taken for the same request each keep their own
// framing: the steer as the user's words, the note as it is.
func TestASteerAndANoteTakenTogetherKeepTheirOwnWords(t *testing.T) {
	store := newNoteStore()
	store.steers["s1"] = []string{"check the lease"}
	store.notes["s1"] = []string{storedNote}

	inner, _, err := runEcho(t, sessionOn(t, store), 1)
	if err != nil {
		t.Fatalf("Run() = %v", err)
	}

	var steer, note bool
	for _, m := range inner.requests()[0].Messages {
		switch text(m) {
		case "The user sent this while you were working:\ncheck the lease":
			steer = true
		case storedNote:
			note = true
		}
	}
	if !steer || !note {
		t.Errorf("steer framed as the user's: %v, note word for word: %v; want both", steer, note)
	}
}

// A store that cannot hand its notes over stops the run, as one that cannot
// hand over its steers does: whoever left a note would otherwise believe it
// was read.
func TestANoteStoreThatCannotBeReadStopsTheRun(t *testing.T) {
	store := newNoteStore()
	store.onTake = errors.New("postgres is down")

	_, _, err := runEcho(t, sessionOn(t, store), 1)
	if err == nil || !strings.Contains(err.Error(), "postgres is down") {
		t.Fatalf("Run() = %v; want the store's failure", err)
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

// A Session written by the caller hands over notes through NoteTaker, with
// no store behind it that knows of notes.
func TestASessionOfTheCallersOwnHandsOverItsNotes(t *testing.T) {
	session := &ownNotes{Session: sessionOn(t, newFakeStore()), notes: []string{storedNote}}

	inner, _, err := runEcho(t, session, 1)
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
	taker, ok := sessionOn(t, newFakeStore()).(NoteTaker)
	if !ok {
		t.Fatal("a session Open made is no NoteTaker")
	}
	notes, err := taker.TakeNotes(t.Context())
	if err != nil || notes != nil {
		t.Errorf("TakeNotes() = %v, %v; want none and no error", notes, err)
	}
}
