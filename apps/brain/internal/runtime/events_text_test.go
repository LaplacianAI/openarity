package runtime

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

func texts(t *testing.T, h heldRun) []string {
	t.Helper()
	var out []string
	for _, e := range h.events(t) {
		if e.Kind == "text" {
			out = append(out, payload[textPayload](t, e).Text)
		}
	}
	return out
}

// Text is gathered, and written before the call it led to, so a reader sees
// what the model said, then what it did.
func TestAStreamedReplyIsGatheredAndKeptInOrder(t *testing.T) {
	t.Parallel()
	h := newHeldRun(t)

	st := feedStreaming(t, h.store, h.id,
		agent.TextEvent{Delta: "Let me "}, agent.TextEvent{Delta: "look."},
		agent.ToolCallEvent{ID: "c1", Name: "team", Arguments: json.RawMessage(`{}`)},
		agent.ToolResultEvent{ID: "c1", Name: "team", Output: "{}"},
		agent.TextEvent{Delta: "Done"},
	)
	wantNoStop(t, st)

	if got, want := kinds(h.events(t)), []string{"text", "tool_call", "tool_result", "text"}; !slices.Equal(got, want) {
		t.Errorf("kinds = %v, want %v", got, want)
	}
	if got := texts(t, h); !slices.Equal(got, []string{"Let me look.", "Done"}) {
		t.Errorf("texts = %q; want the deltas joined, the last flushed at the end", got)
	}
}

func TestALongReplyIsWrittenInPiecesThatAddUp(t *testing.T) {
	t.Parallel()
	h := newHeldRun(t)

	var deltas []agent.Event
	var want strings.Builder
	for i := range 300 {
		d := strings.Repeat(string(rune('a'+i%26)), 4)
		want.WriteString(d)
		deltas = append(deltas, agent.TextEvent{Delta: d})
	}
	wantNoStop(t, feedStreaming(t, h.store, h.id, deltas...))

	got := texts(t, h)
	if len(got) < 2 || strings.Join(got, "") != want.String() {
		t.Errorf("%d pieces adding up to %d bytes; want several adding up to %d", len(got), len(strings.Join(got, "")), want.Len())
	}
	for _, p := range got[:len(got)-1] {
		if len(p) < textFlushBytes {
			t.Errorf("a piece of %d bytes was written before %d were held", len(p), textFlushBytes)
		}
	}
}

// A model that pauses mid-sentence is still read as it writes.
func TestTextHeldTooLongIsWrittenWithoutWaitingForMore(t *testing.T) {
	t.Parallel()
	h := newHeldRun(t)

	st := &stops{}
	ch := make(chan agent.Event)
	done := record(t.Context(), h.store, h.id, worker, newSoftLines(maxTokens, 0, 0), true, nil, ch, nil, st.stop, nil)
	ch <- agent.TextEvent{Delta: "Thinking"}

	deadline := time.Now().Add(5 * time.Second)
	for len(texts(t, h)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the text was never written while the run went on")
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(ch)
	<-done
	if got := texts(t, h); !slices.Equal(got, []string{"Thinking"}) {
		t.Errorf("texts = %q, want it once", got)
	}
}

func TestANoteIsWrittenAfterTheTextBeforeIt(t *testing.T) {
	t.Parallel()
	h := newHeldRun(t)

	st := &stops{}
	ch := make(chan agent.Event)
	notes := make(chan note)
	done := record(t.Context(), h.store, h.id, worker, newSoftLines(maxTokens, 0, 0), true, nil, ch, notes, st.stop, nil)
	ch <- agent.TextEvent{Delta: "Proposing"}
	n := note{kind: "proposed", payload: map[string]any{}, done: make(chan noteWritten, 1)}
	notes <- n
	if d := <-n.done; d.err != nil || d.seq == 0 {
		t.Fatalf("noteWritten at %d, %v", d.seq, d.err)
	}
	close(ch)
	<-done

	if got := kinds(h.events(t)); !slices.Equal(got, []string{"text", "proposed"}) {
		t.Errorf("kinds = %v, want the text first", got)
	}
}

func TestALostRunWritesNoText(t *testing.T) {
	t.Parallel()
	h := newHeldRun(t)
	h.takenOver(t)
	c := &counting{EventStore: h.store}

	st := feedStreaming(t, c, h.id, agent.StepEvent{Step: 1}, agent.TextEvent{Delta: "after"})

	if got := st.all(); len(got) != 1 || !errors.Is(got[0], ErrLostRun) {
		t.Errorf("stops = %v, want one ErrLostRun", got)
	}
	if c.appends != 1 {
		t.Errorf("%d appends; once lost, the text is not written", c.appends)
	}
}

// A side answer's tokens are counted as the loop's, and leave what is left
// for the next; past the budget they are refused but never end the run,
// which the loop's own next usage does. A run this worker lost still stops.
func TestASideAnswersUsageIsCountedButNeverEndsTheRun(t *testing.T) {
	t.Parallel()
	usage := func(t *testing.T, h heldRun, budget int64, in int) ([]error, *softLines, error) {
		t.Helper()
		st := &stops{}
		ch := make(chan agent.Event)
		notes := make(chan note)
		lines := newSoftLines(budget, 0, 2*minReserve)
		done := record(t.Context(), h.store, h.id, worker, lines, false, nil, ch, notes, st.stop, nil)
		n := note{usage: &agent.UsageEvent{Model: "test/model", Usage: agent.Usage{InputTokens: in}}, done: make(chan noteWritten, 1)}
		notes <- n
		d := <-n.done
		close(ch)
		<-done
		return st.all(), lines, d.err
	}

	h := newHeldRun(t)
	stopped, lines, err := usage(t, h, 100_000, 40)
	if err != nil || len(stopped) != 0 || lines.left.Load() != 100_000-40-minReserve {
		t.Errorf("within the budget: %v, stops %v, left %d", err, stopped, lines.left.Load())
	}
	if got := kinds(h.events(t)); !slices.Equal(got, []string{"usage"}) {
		t.Errorf("kinds = %v, want the usage counted", got)
	}

	over := newHeldRun(t)
	if stopped, _, err := usage(t, over, 10, 40); !errors.Is(err, ErrBudget) || len(stopped) != 0 {
		t.Errorf("past the budget: %v, stops %v; want it refused and the run going on", err, stopped)
	}

	lost := newHeldRun(t)
	lost.takenOver(t)
	if stopped, _, err := usage(t, lost, 100_000, 40); !errors.Is(err, ErrLostRun) || len(stopped) != 1 {
		t.Errorf("a lost run: %v, stops %v; want it stopped", err, stopped)
	}
}
