package agents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/stream"
)

// frame is one event of a chat, as the server writes it.
func frame(seq int, run string, e stream.Event) string {
	kind, data, err := stream.Encode(stream.Envelope{At: time.Unix(int64(seq), 0), RunID: run, Event: e})
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("id: %d\nevent: %s\ndata: %s\n\n", seq, kind, data)
}

// streams writes some frames and ends, or breaks off when cut.
func streams(cut bool, frames ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, f := range frames {
			_, _ = w.Write([]byte(f))
		}
		_ = http.NewResponseController(w).Flush()
		if cut {
			panic(http.ErrAbortHandler)
		}
	}
}

var (
	delivered = frame(4, "", stream.Custom{Name: Delivered, Value: []byte(`{"to":[{"agent":"coder","run_id":"r1"}]}`)})
	started   = frame(5, "r1", stream.RunStarted{Agent: "coder"})
	one       = frame(6, "r1", stream.TextMessageChunk{MessageID: "m", Delta: "One test "})
	two       = frame(7, "r1", stream.TextMessageChunk{MessageID: "m", Delta: "fails."})
	finished  = frame(8, "r1", stream.RunFinished{Status: stream.StatusSucceeded, Output: "One test fails."})
	question  = frame(8, "r1", stream.RunWaiting{Reason: "question"})
	handed    = frame(9, "r2", stream.RunStarted{Agent: "ops"})
	theirs    = frame(10, "r2", stream.RunFinished{Status: stream.StatusSucceeded, Output: "Done."})
)

// ends is that an answer is over with the event before.
func ends(seq int) string { return frame(seq, "", stream.Custom{Name: over, Value: []byte(`{}`)}) }

// heard is what came of a chat: the number and the kind of each event, and
// whose it is.
func heard(h Heard) (out string, err error) {
	var all []string
	for e, failed := range h {
		if failed != nil {
			err = failed
			continue
		}
		line := fmt.Sprint(e.Seq, " ", e.Event.Kind())
		if c, ok := e.Event.(stream.Custom); ok {
			line = fmt.Sprint(e.Seq, " ", c.Name)
		}
		if e.Agent != "" {
			line += " " + e.Agent
		}
		if e.Whole != e.RunID {
			line += " for " + e.Whole
		}
		all = append(all, line)
	}
	return strings.Join(all, ", "), err
}

const whole = "4 delivered, 5 run_started coder, 6 text_message_chunk coder, 7 text_message_chunk coder, 8 run_finished coder"

func TestWhatIsSaidIsAnsweredToItsEnd(t *testing.T) {
	t.Parallel()

	b := newBrain(t, streams(false, delivered, started, one, two, finished, ends(8)))
	if got, err := heard(b.client().Say(t.Context(), Words{Key: NewKey(), Text: "Coder, why is the build red?"}, stream.Start)); err != nil || got != whole {
		t.Errorf("heard %s (%v), want %s", got, err, whole)
	}
	seen := b.seen()
	if key, _ := seen[0].body["key"].(string); len(seen) != 1 || seen[0].what != "POST /device/say" || seen[0].body["text"] != "Coder, why is the build red?" || len(key) < 20 {
		t.Errorf("asked with %+v", seen)
	}
}

// The network goes, or the server restarts in the middle of an answer. The same
// is said under the same key, which the server takes for the same, and nothing
// is heard twice or missed.
func TestAnAnswerThatIsCutGoesOnFromThere(t *testing.T) {
	t.Parallel()

	all := streams(false, delivered, started, one, two, finished, ends(8))
	for what, c := range map[string]struct {
		answers []http.HandlerFunc
		after   string // each time
	}{
		"broken off":                   {[]http.HandlerFunc{streams(true, delivered, started, one), streams(false, again(6), two, finished, ends(8))}, ",6"},
		"broken off twice":             {[]http.HandlerFunc{streams(true, delivered), streams(true, again(4), started, one), streams(false, again(6), two, finished, ends(8))}, ",4,6"},
		"ended by a restart":           {[]http.HandlerFunc{streams(false, delivered, started, one), says(503, "starting"), streams(false, again(6), two, finished, ends(8))}, ",6,6"},
		"broken off at its last":       {[]http.HandlerFunc{streams(true, delivered, started, one, two, finished), streams(false, again(8), ends(8))}, ",8"},
		"ended before it was over":     {[]http.HandlerFunc{streams(false, delivered, started, one, two, finished), streams(false, again(8), ends(8))}, ",8"},
		"before anything was heard":    {[]http.HandlerFunc{streams(true), says(502, "<html>"), all}, ",,"},
		"asked too often for a time":   {[]http.HandlerFunc{says(429, "too many streams"), all}, ","},
		"by a server that begins anew": {[]http.HandlerFunc{streams(true, delivered, started, one), all}, ",6"},
	} {
		b := newBrain(t, c.answers...)
		if got, err := heard(b.client().Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start)); err != nil || got != whole {
			t.Errorf("%s: heard %s (%v), want %s", what, got, err, whole)
		}
		seen, after := b.seen(), []string{}
		for _, a := range seen {
			if after = append(after, a.after); a.body["key"] != seen[0].body["key"] || a.what != "POST /device/say" {
				t.Errorf("%s: said as something new: %+v", what, a)
			}
		}
		if strings.Join(after, ",") != c.after {
			t.Errorf("%s: asked after %q, want %q", what, after, c.after)
		}
	}
}

// again is what the server says first when the same is said again, with the number
// the rest follows.
func again(seq int) string {
	return frame(seq, "", stream.Custom{Name: Delivered, Value: []byte(`{"to":[{"agent":"coder"}]}`)})
}

// Words may be heard from before they were said, where the app is in the chat, so
// that nothing falls between two streams of it.
func TestWordsAreHeardFromWhereTheAppIs(t *testing.T) {
	t.Parallel()

	from := frame(2, "", stream.Custom{Name: Delivered, Value: []byte(`{"message_id":"m4","to":[{"bot_id":"b1","agent":"coder","run_id":"r1","steered":true,"answers":true},{"bot_id":"b2","agent":"ops","unanswered":"it was deleted"}]}`)})
	b := newBrain(t, streams(false, from, frame(3, "r1", stream.TextMessageChunk{Delta: "One"}), frame(4, "", stream.Message{ID: "m4"}), started, one, two, finished, ends(8)))
	var first []Event
	got, err := heard(func(yield func(Event, error) bool) {
		b.client().Say(t.Context(), Words{Key: "k", Text: "why?", Computer: &Computer{Screen: "App: Mail."}}, 2)(func(e Event, err error) bool {
			first = append(first, e)
			return yield(e, err)
		})
	})
	if want := "2 delivered, 3 text_message_chunk coder, 4 message, " + strings.TrimPrefix(whole, "4 delivered, "); err != nil || got != want {
		t.Errorf("heard %s (%v), want %s", got, err, want)
	}
	seen := b.seen()
	if len(seen) != 1 || seen[0].after != "2" || fmt.Sprint(seen[0].body) != "map[computer:map[screen:App: Mail.] key:k text:why?]" {
		t.Errorf("asked with %+v, want the words with the window, after 2", seen)
	}
	for i, e := range first {
		if e.Own != (i == 0) {
			t.Errorf("%d %s is of the stream's own: %v", e.Seq, e.Event.Kind(), e.Own)
		}
	}
	said, _ := first[0].Event.(stream.Custom)
	reach := ReachOf(said)
	if want := (Reach{"m4", []Taken{{"b1", "coder", "r1", true, true, ""}, {"b2", "ops", "", false, false, "it was deleted"}}}); fmt.Sprint(reach) != fmt.Sprint(want) {
		t.Errorf("it reached %+v, want %+v", reach, want)
	}
}

// Whom words are for goes along, and that nobody said them: read as a person's,
// a notice could answer a question that waits for them.
func TestWhomWordsAreFor(t *testing.T) {
	t.Parallel()

	for want, w := range map[string]Words{
		"map[key:k text:hi]":                       {Key: "k", Text: "hi"},
		"map[bot_id:b1 key:k text:hi]":             {Key: "k", Text: "hi", BotID: "b1"},
		"map[key:k text:hi with:b1]":               {Key: "k", Text: "hi", With: "b1"},
		"map[bot_id:b1 key:k notice:true text:hi]": {Key: "k", Text: "hi", BotID: "b1", Notice: true},
	} {
		b := newBrain(t, streams(false, ends(0)))
		if _, err := heard(b.client().Say(t.Context(), w, stream.Start)); err != nil {
			t.Fatal(err)
		}
		if seen := b.seen(); len(seen) != 1 || fmt.Sprint(seen[0].body) != want {
			t.Errorf("%+v is sent as %+v, want %s", w, seen, want)
		}
	}
}

// What a stream says of itself is no part of the chat, whatever it bears, and what
// a run did is, whatever it is called.
func TestWhatAStreamSaysOfItself(t *testing.T) {
	t.Parallel()

	b := newBrain(t, streams(false,
		frame(4, "", stream.Custom{Name: "decided"}), frame(4, "", stream.Custom{Name: atWork}), frame(5, "r1", stream.Custom{Name: atWork}),
		frame(6, "", stream.Custom{Name: "other"}), frame(7, "", stream.Message{ID: "m"}), ends(7)))
	var own []bool
	for e, err := range b.client().Decide(t.Context(), "a", 4, true, "") {
		if err != nil {
			t.Fatal(err)
		}
		own = append(own, e.Own)
	}
	if want := []bool{true, true, false, false, false}; !slices.Equal(own, want) {
		t.Errorf("of its own: %v, want %v", own, want)
	}
}

// How long ago something was goes by the server's clock, which every stream begins
// with: this computer's may be hours off.
func TestAnEventSaysHowLateItIs(t *testing.T) {
	t.Parallel()

	at := func(seq int, ago time.Duration, e stream.Event) string {
		kind, data, err := stream.Encode(stream.Envelope{At: time.Now().Add(3*time.Hour - ago), Event: e})
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("id: %d\nevent: %s\ndata: %s\n\n", seq, kind, data)
	}
	word := stream.TextMessageChunk{Delta: "a"}
	b := newBrain(t,
		streams(true, at(4, 0, stream.Custom{Name: Delivered}), at(5, 0, word)),
		streams(false, at(5, 0, stream.Custom{Name: Delivered}), at(6, 40*time.Second, word), at(7, 0, word), ends(7)))
	var late []time.Duration
	for e, err := range b.client().Say(t.Context(), Words{Key: "k", Text: "why?"}, stream.Start) {
		if err != nil {
			t.Fatal(err)
		}
		late = append(late, e.Late.Round(10*time.Second))
	}
	if want := []time.Duration{0, 0, 40 * time.Second, 0}; !slices.Equal(late, want) {
		t.Errorf("late by %v, want %v", late, want)
	}
}

// Only the server knows when an answer is over: of two that were asked one is
// done before the other, one hands the work on, one waits for room and goes on
// by itself. A stream that ends with none of that said is asked for again.
func TestAnAnswerIsOverWhenTheServerSaysSo(t *testing.T) {
	t.Parallel()

	both := frame(4, "", stream.Custom{Name: Delivered, Value: []byte(`{"to":[{"agent":"coder","run_id":"r1"},{"agent":"ops","run_id":"r2"}]}`)})
	nobody := frame(4, "", stream.Custom{Name: Delivered, Value: []byte(`{"to":[{"agent":"coder","unanswered":"the agent was deleted"}]}`)})
	room := frame(8, "r1", stream.RunWaiting{Reason: "sandbox"})
	for what, c := range map[string]struct {
		first, then []string
		want        string
	}{
		"a question":           {[]string{delivered, started, question, ends(8)}, nil, "4 delivered, 5 run_started coder, 8 run_waiting coder"},
		"nobody answers":       {[]string{nobody, ends(4)}, nil, "4 delivered"},
		"handed on to another": {[]string{delivered, finished, handed, theirs, ends(10)}, nil, "4 delivered, 8 run_finished coder, 9 run_started ops, 10 run_finished ops"},
		"two, and it ended after the first": {
			[]string{both, finished}, []string{both, finished, theirs, ends(10)}, "4 delivered, 8 run_finished coder, 10 run_finished ops",
		},
		"it waited for room when it ended": {[]string{delivered, room}, []string{delivered, room, theirs, ends(10)}, "4 delivered, 8 run_waiting coder, 10 run_finished"},
	} {
		answers := []http.HandlerFunc{streams(false, c.first...)}
		if c.then != nil {
			answers = append(answers, streams(false, c.then...))
		}
		b := newBrain(t, answers...)
		if got, err := heard(b.client().Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start)); err != nil || got != c.want || len(b.seen()) != len(answers) {
			t.Errorf("%s: heard %s (%v) of %d, want %s of %d", what, got, err, len(b.seen()), c.want, len(answers))
		}
	}
}

func TestWhatCannotBeSaidIsSaidOnce(t *testing.T) {
	t.Parallel()

	b := newBrain(t, says(422, "nobody is called Codr here\n"))
	if got, err := heard(b.client().Say(t.Context(), Words{Key: NewKey(), Text: "Codr, why?"}, stream.Start)); got != "" || err == nil || err.Error() != "nobody is called Codr here" || len(b.seen()) != 1 {
		t.Errorf("heard %q (%v) of %d", got, err, len(b.seen()))
	}
}

// It is said that no server is there once it is likely, and once alone: the
// first time it may only be one that restarts.
func TestAnAnswerIsGivenUpWhenNoServerIsThere(t *testing.T) {
	t.Parallel()

	b := newBrain(t, streams(true, delivered, started), says(503, "down"))
	c := b.client()
	var lost []string
	c.Lost = func(err error) { lost = append(lost, fmt.Sprintf("%d: %v", len(b.seen()), err)) }
	got, err := heard(c.Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start))
	if no := new(RefusedError); !errors.As(err, &no) || no.Status != 503 || !strings.HasPrefix(err.Error(), "given up: ") || got != "4 delivered, 5 run_started coder" || len(b.seen()) != 1+giveUp {
		t.Errorf("heard %q (%v) of %d", got, err, len(b.seen()))
	}
	if want := []string{"2: the server answered 503 Service Unavailable"}; !slices.Equal(lost, want) {
		t.Errorf("told of it %q, want %q", lost, want)
	}
}

// A chat can be quiet for hours, and a server restarted now and then. Each time
// it was there for a while, so nothing is lost or given up, and when it goes
// for good that is told once more.
func TestAServerThatWasThereForAWhileIsNotLost(t *testing.T) {
	t.Parallel()

	quiet := func(w http.ResponseWriter, r *http.Request) {
		streams(false)(w, r)
		for range 6 {
			time.Sleep(10 * time.Millisecond)
			_, _ = w.Write([]byte(": keep-alive\n\n"))
			_ = http.NewResponseController(w).Flush()
		}
	}
	down := says(503, "down")
	b := newBrain(t, append(slices.Repeat([]http.HandlerFunc{quiet}, giveUp+2), down, down, down, quiet, down, down, streams(false, delivered, started, finished, ends(8)))...)
	c := b.client()
	c.steady, c.stays = 40*time.Millisecond, 10*time.Millisecond
	var lost []int
	c.Lost = func(error) { lost = append(lost, len(b.seen())) }
	if got, err := heard(c.Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start)); err != nil || !strings.HasSuffix(got, "8 run_finished coder") {
		t.Errorf("heard %q (%v) of %d", got, err, len(b.seen()))
	}
	if want := []int{giveUp + 3, giveUp + 7}; !slices.Equal(lost, want) {
		t.Errorf("told that it is lost after asking %v times, want %v: each time it is gone, and never for one restart", lost, want)
	}
}

// A server that is back is told of once a stream of it stays open, though nothing new came in the chat, and
// told of once. So it is where that is another stream than the one that lost it.
func TestAServerThatIsBackIsToldOf(t *testing.T) {
	t.Parallel()

	down, following := says(503, "down"), func(w http.ResponseWriter, r *http.Request) {
		streams(false, ": following\n\n")(w, r)
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte(": keep-alive\n\n"))
	}
	b := newBrain(t, down, down, down, following, streams(false, ": following\n\n", started), down, down, down, streams(false, ": following\n\n", ends(5)))
	c := b.client()
	c.steady, c.stays = 40*time.Millisecond, 10*time.Millisecond
	var told []string
	c.Lost = func(error) { told = append(told, "lost") }
	c.Back = func() { told = append(told, fmt.Sprintf("back at %d", len(b.seen()))) }
	for e, err := range c.Listen(t.Context(), 4) {
		if err != nil || e.Seq == 5 {
			break
		}
	}
	if want := []string{"lost", "back at 4"}; !slices.Equal(told, want) {
		t.Errorf("told %q, want %q", told, want)
	}
	given, stop := context.WithCancel(t.Context())
	c.again = func(try int) time.Duration {
		if try == 2 {
			stop() // who said it gives it up while nobody is there
		}
		return time.Millisecond
	}
	if _, err := heard(c.Say(given, Words{Key: NewKey(), Text: "why?"}, 5)); err == nil {
		t.Error("it was not given up")
	}
	c.again = func(int) time.Duration { return time.Millisecond }
	if _, err := heard(c.Listen(t.Context(), 5)); err != nil {
		t.Error(err)
	}
	if want := []string{"lost", "back at 4", "lost", "back at 9"}; !slices.Equal(told, want) {
		t.Errorf("told %q, want %q", told, want)
	}
}

// After a deploy a server that is back says one line, and then nothing for as long as nobody says anything.
func TestAServerThatIsBackAndQuietIsToldOf(t *testing.T) {
	t.Parallel()

	down := says(503, "down")
	b := newBrain(t, down, down, func(w http.ResponseWriter, r *http.Request) {
		streams(false, ": following\n\n")(w, r)
		<-r.Context().Done()
	})
	c, back := b.client(), make(chan struct{})
	c.stays = 10 * time.Millisecond
	c.Back = func() { close(back) }
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { defer close(ended); _, _ = heard(c.Listen(ctx, 4)) }()
	select {
	case <-back:
	case <-time.After(5 * time.Second):
		t.Error("nobody is told that it is back")
	}
	stop()
	<-ended
}

// What is told while streams come and go: once that the server is lost, and that it is back only when it is.
func TestWhatIsToldWhileStreamsAreCut(t *testing.T) {
	t.Parallel()

	down, atOnce := says(503, "down"), streams(true, ": following\n\n")
	begins := frame(4, "", stream.Custom{Name: atWork, Value: []byte(`{"runs":[]}`)}) // as the server begins each
	opening := streams(true, ": following\n\n", begins)
	news, answered := streams(false, started), streams(false, frame(1, "", stream.Custom{Name: Delivered}), ends(2))
	stands := func(w http.ResponseWriter, r *http.Request) {
		streams(false, ": following\n\n", begins)(w, r)
		time.Sleep(150 * time.Millisecond)
	}
	for name, tc := range map[string]struct {
		server []http.HandlerFunc
		says   int // the try after which something is said, while nobody listens
		want   []string
	}{
		"something in between cuts each at once":       {append(slices.Repeat([]http.HandlerFunc{atOnce}, 2*giveUp), news), 0, []string{"lost", fmt.Sprintf("back at %d", 2*giveUp+1)}},
		"each is cut after who is at work":             {append(slices.Repeat([]http.HandlerFunc{opening}, 2*giveUp), news), 0, []string{"lost", fmt.Sprintf("back at %d", 2*giveUp+1)}},
		"each is cut so, from the first that is there": {[]http.HandlerFunc{down, down, opening, opening, opening, news}, 0, []string{"lost", "back at 6"}},
		"each stays a while":                           {[]http.HandlerFunc{down, down, stands, stands, stands, news}, 0, []string{"lost", "back at 3"}},
		"one stays a while, and then nobody":           {[]http.HandlerFunc{down, down, stands, down, news}, 0, []string{"lost", "back at 3", "lost", "back at 5"}},
		"down again before it is listened to again":    {[]http.HandlerFunc{down, down, answered, down, down, news}, 2, []string{"lost", "back at 3", "lost", "back at 6"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			b := newBrain(t, tc.server...)
			c := b.client()
			c.stays = 50 * time.Millisecond
			var told []string
			c.Lost = func(error) { told = append(told, "lost") }
			c.Back = func() { told = append(told, fmt.Sprintf("back at %d", len(b.seen()))) }
			c.again = func(try int) time.Duration {
				if try == tc.says {
					tc.says = 0
					if _, err := heard(c.Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start)); err != nil {
						t.Error(err)
					}
				}
				return time.Millisecond
			}
			for e, err := range c.Listen(t.Context(), 4) {
				if err != nil || e.Seq == 5 {
					break
				}
			}
			if !slices.Equal(told, tc.want) {
				t.Errorf("told %q, want %q", told, tc.want)
			}
		})
	}
}

// One stream finds nobody there while another is open all along, as where a server is changed for a new one.
// It is told once, and the other's next sign of life takes it back.
func TestAStreamThatIsOpenSaysThatTheServerIsThere(t *testing.T) {
	t.Parallel()

	gone := make(chan struct{})
	b := newBrain(t, func(w http.ResponseWriter, r *http.Request) {
		streams(false, ": following\n\n")(w, r)
		for range 100 {
			select {
			case <-gone:
				return
			case <-time.After(5 * time.Millisecond):
				_, _ = w.Write([]byte(": keep-alive\n\n"))
				_ = http.NewResponseController(w).Flush()
			}
		}
	}, says(503, "down"))
	c := b.client()
	c.stays = time.Millisecond
	told := make(chan string, 100)
	c.Lost = func(error) { told <- "lost" }
	c.Back = func() { told <- "back" }
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { defer close(ended); _, _ = heard(c.Listen(ctx, 4)) }()
	for len(b.seen()) == 0 {
		time.Sleep(time.Millisecond)
	}
	_, _ = heard(c.Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start))
	for _, want := range []string{"lost", "back"} {
		select {
		case got := <-told:
			if got != want {
				t.Errorf("told %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("never told %q", want)
		}
	}
	if len(told) != 0 {
		t.Errorf("told %d times more", len(told))
	}
	stop()
	close(gone)
	<-ended
}

// They were asked something in the middle of an answer. The rest of it is asked
// for with the same words under the same key, and whose it is is known.
func TestTheRestOfAnAnswerIsHeardAfterAnEvent(t *testing.T) {
	t.Parallel()

	b := newBrain(t, streams(false, delivered, started, one, two, finished, ends(8)))
	c, key := b.client(), NewKey()
	if got, err := heard(c.Say(t.Context(), Words{Key: key, Text: "why?"}, 6)); err != nil || got != "7 text_message_chunk coder, 8 run_finished coder" {
		t.Errorf("heard %q (%v)", got, err)
	}
	if seen := b.seen(); len(seen) != 1 || seen[0].body["key"] != key {
		t.Errorf("asked with %+v, want the key %s", seen, key)
	}
	if NewKey() == key {
		t.Error("two things are said under one key")
	}
}

// A bad line cuts it again and again, and each time a little more is heard: that
// is an answer, however long it takes.
func TestAnAnswerThatComesInPiecesIsHeardToItsEnd(t *testing.T) {
	t.Parallel()

	var pieces []http.HandlerFunc
	for i := range 2 * giveUp {
		pieces = append(pieces, streams(true, frame(5+i, "r1", stream.TextMessageChunk{MessageID: "m", Delta: "a word "})))
	}
	b := newBrain(t, append(pieces, streams(false, ends(4+2*giveUp)))...)
	if got, err := heard(b.client().Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start)); err != nil || strings.Count(got, "chunk") != 2*giveUp {
		t.Errorf("heard %q (%v)", got, err)
	}
}

// Whoever answers for the server and cannot show that it is one gets no key,
// however often it is asked.
func TestAServerThatIsNotWhoItSaysIsAskedOnce(t *testing.T) {
	t.Parallel()

	asked := 0
	s := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked++ }))
	defer s.Close()
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	c := New(s.URL, "oad_key")
	c.again = func(try int) time.Duration {
		if try > 1 {
			t.Error("it was tried again")
		}
		return 0
	}
	if got, err := heard(c.Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start)); err == nil || got != "" || asked != 0 || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("heard %q (%v), it was asked %d times", got, err, asked)
	}
}

// A server may be down for a night. Who listens is told so once, and hears what
// comes when it is back.
func TestListeningOutlastsAServerThatIsDown(t *testing.T) {
	t.Parallel()

	b := newBrain(t, append(slices.Repeat([]http.HandlerFunc{says(503, "down")}, 2*giveUp), streams(false, started))...)
	c, told := b.client(), 0
	c.Lost = func(error) { told++ }
	for e, err := range c.Listen(t.Context(), 4) {
		if err != nil {
			t.Fatal(err)
		}
		if e.Seq == 5 {
			break
		}
	}
	if n := len(b.seen()); told != 1 || n != 2*giveUp+1 {
		t.Errorf("told of it %d times, and asked %d times", told, n)
	}
}

// Signed out in the middle of an answer: the server ends it there, and the next
// call says why.
func TestAnAnswerEndsWithItsKey(t *testing.T) {
	t.Parallel()

	b := newBrain(t, streams(false, delivered, started, one), says(401, `{"signed_out_at":"2026-12-24T08:35:00Z","signed_out_by":"Asha"}`))
	_, err := heard(b.client().Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start))
	if out := new(SignedOutError); !errors.As(err, &out) || out.By != "Asha" || len(b.seen()) != 2 {
		t.Errorf("%v of %d", err, len(b.seen()))
	}
}

// The connection may go right after a yes, and nothing says whether it was
// heard. The same answer is given again, after the last thing heard, which the
// server takes for the same.
func TestAnAnswerToARequestThatIsCutIsGivenAgain(t *testing.T) {
	t.Parallel()

	decided := func(seq int) string {
		return frame(seq, "", stream.Custom{Name: "decided", Value: []byte(`{"approved":true}`)})
	}
	want := "4 decided, 5 run_started coder, 6 text_message_chunk coder, 7 text_message_chunk coder, 8 run_finished coder"
	for what, c := range map[string]struct {
		answers []http.HandlerFunc
		after   string // each time
	}{
		"in the middle":            {[]http.HandlerFunc{streams(true, decided(4), started, one), streams(false, decided(6), two, finished, ends(8))}, "4 6"},
		"before anything was said": {[]http.HandlerFunc{streams(true), streams(false, decided(4), started, one, two, finished, ends(8))}, "4 4"},
	} {
		b := newBrain(t, c.answers...)
		if got, err := heard(b.client().Decide(t.Context(), "a/1", 4, true, "go on")); err != nil || got != want {
			t.Errorf("%s: heard %s (%v), want %s", what, got, err, want)
		}
		var after []string
		for _, a := range b.seen() {
			after = append(after, a.after)
			if a.what != "POST /device/approvals/a/1" || a.body["approve"] != true || a.body["reason"] != "go on" {
				t.Errorf("%s: asked with %+v", what, a)
			}
		}
		if strings.Join(after, " ") != c.after {
			t.Errorf("%s: after %v, want %s", what, after, c.after)
		}
	}
}

// Whose a run is, and what it does a part of, is said once, when it begins or when the
// stream does. However they are said to be parts of each other, that is found out.
func TestEachEventSaysWhoseItIs(t *testing.T) {
	t.Parallel()

	atWork := frame(4, "", stream.Custom{Name: "at_work", Value: []byte(`{"runs":[{"run_id":"r0","agent":"ops"},{"run_id":"p0","agent":"search","parent_run_id":"r0"},` +
		`{"run_id":"q0","agent":"reader","parent_run_id":"p0"},{"run_id":"x","agent":"x","parent_run_id":"y"},{"run_id":"y","agent":"y","parent_run_id":"x"}]}`)})
	part := frame(6, "p1", stream.RunStarted{Agent: "research", ParentRunID: "r1"})
	theirs := frame(7, "p0", stream.TextMessageChunk{MessageID: "x", Delta: "3 found"})
	report := frame(8, "p1", stream.RunFinished{Status: stream.StatusSucceeded, Output: "a report"})
	deeper := frame(9, "q0", stream.TextMessageChunk{MessageID: "y", Delta: "page 3"})
	odd := frame(10, "x", stream.TextMessageChunk{MessageID: "z", Delta: "?"})
	last := frame(11, "r0", stream.RunFinished{Status: stream.StatusSucceeded, Output: "Done."})
	want := "4 delivered, 4 at_work, 5 run_started coder, 6 run_started research for r1, 7 text_message_chunk search for r0, 8 run_finished research for r1, " +
		"9 text_message_chunk reader for r0, 10 text_message_chunk x for y, 11 run_finished ops"
	for what, answers := range map[string][]http.HandlerFunc{
		"in one":             {streams(false, delivered, atWork, started, part, theirs, report, deeper, odd, last, ends(11))},
		"ended by a restart": {streams(false, delivered, atWork, started, part, theirs, report), streams(false, delivered, atWork, started, part, theirs, report, deeper, odd, last, ends(11))},
	} {
		b := newBrain(t, answers...)
		if got, err := heard(b.client().Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start)); err != nil || got != want || len(b.seen()) != len(answers) {
			t.Errorf("%s: heard %s (%v) of %d, want %s", what, got, err, len(b.seen()), want)
		}
	}

	// Cut before it was said, it is known from the next stream.
	b := newBrain(t, streams(true, delivered), streams(false, delivered, atWork, started, theirs, last, ends(11)))
	if got, err := heard(b.client().Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start)); err != nil || !strings.Contains(got, "7 text_message_chunk search for r0") {
		t.Errorf("heard %s (%v), want search's words told to be for r0", got, err)
	}
}

// Listening goes on for as long as the computer is linked, through every cut,
// from the last thing heard.
func TestListeningGoesOnFromWhatWasHeard(t *testing.T) {
	t.Parallel()

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	b := newBrain(t, streams(false, started), says(503, "down"), streams(true, one, two), streams(false, finished))
	var got []int64
	for env, err := range b.client().Listen(ctx, 3) {
		if err != nil {
			t.Fatal(err)
		}
		if got = append(got, env.Seq); env.Seq == 8 {
			break // and no more is asked for
		}
	}
	var after []string
	for _, a := range b.seen() {
		after = append(after, a.after)
	}
	if !slices.Equal(got, []int64{5, 6, 7, 8}) || strings.Join(after, " ") != "3 5 5 7" {
		t.Errorf("heard %v after %v", got, after)
	}

	// Lost before anything comes, it goes on from where the stream began: what
	// a schedule said meanwhile is news.
	b = newBrain(t, streams(true, frame(4, "", stream.Custom{Name: atWork, Value: []byte(`{"runs":[]}`)})), streams(false, frame(4, "", stream.Custom{Name: atWork}), started))
	for env, err := range b.client().Listen(ctx, stream.Start) {
		if err != nil {
			t.Fatal(err)
		}
		if env.Seq == 5 {
			break
		}
	}
	if seen := b.seen(); len(seen) != 2 || seen[0].after != "" || seen[1].after != "4" {
		t.Errorf("asked after %+v, want from where the first stream began", seen)
	}
	// So is the first word of a chat in which nothing was said yet.
	b = newBrain(t, streams(true, frame(0, "", stream.Custom{Name: atWork})), streams(false, frame(0, "", stream.Custom{Name: atWork}), frame(1, "r1", stream.RunStarted{Agent: "coder"})))
	for env, err := range b.client().Listen(ctx, stream.Start) {
		if err != nil {
			t.Fatal(err)
		}
		if env.Seq == 1 {
			break
		}
	}
	if seen := b.seen(); len(seen) != 2 || seen[0].after != "" || seen[1].after != "0" {
		t.Errorf("asked after %+v, want from the beginning of the chat", seen)
	}

	stop()
	for _, err := range b.client().Listen(ctx, stream.Start) {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("stopped: %v", err)
		}
	}
}

// A computer that slept, or changed its network, holds a connection that says
// nothing for ever. The server gives a sign of life; without one it is opened
// again.
func TestAStreamThatFallsSilentIsOpenedAgain(t *testing.T) {
	t.Parallel()

	alive := func(w http.ResponseWriter, r *http.Request) {
		streams(false, delivered, started)(w, r)
		for range 5 { // signs of life, for longer than silence may last
			time.Sleep(60 * time.Millisecond)
			_, _ = w.Write([]byte(": keep-alive\n\n"))
			_ = http.NewResponseController(w).Flush()
		}
		streams(false, one, two, finished, ends(8))(w, r)
	}
	opened := func(w http.ResponseWriter, r *http.Request) {
		streams(false)(w, r) // and not a word
		<-r.Context().Done()
	}
	for what, c := range map[string]struct {
		first http.HandlerFunc
		asked int
	}{"alive": {alive, 1}, "silent from the start": {opened, 2}} {
		b := newBrain(t, c.first, streams(false, delivered, started, one, two, finished, ends(8)))
		cl := b.client()
		cl.quiet = 200 * time.Millisecond
		if got, err := heard(cl.Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start)); err != nil || got != whole || len(b.seen()) != c.asked {
			t.Errorf("%s: heard %s (%v) of %d, want %s of %d", what, got, err, len(b.seen()), whole, c.asked)
		}
	}

	silent := func(w http.ResponseWriter, r *http.Request) {
		streams(false, delivered, started)(w, r)
		for range 5 { // signs of life, for longer than silence may last
			time.Sleep(60 * time.Millisecond)
			_, _ = w.Write([]byte(": keep-alive\n\n"))
			_ = http.NewResponseController(w).Flush()
		}
		_, _ = w.Write([]byte(one))
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}
	b := newBrain(t, silent, streams(false, delivered, started, one, two, finished, ends(8)))
	c := b.client()
	c.quiet = 200 * time.Millisecond
	if got, err := heard(c.Say(t.Context(), Words{Key: NewKey(), Text: "why?"}, stream.Start)); err != nil || got != whole || len(b.seen()) != 2 {
		t.Errorf("heard %s (%v) of %d, want %s of 2", got, err, len(b.seen()), whole)
	}
}

func TestItWaitsLongerEachTime(t *testing.T) {
	t.Parallel()

	c := New("https://openarity.acme.dev", "k")
	var got []time.Duration
	for try := 1; try <= 7; try++ {
		got = append(got, c.again(try))
	}
	if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 15 * time.Second, 15 * time.Second}; !slices.Equal(got, want) {
		t.Errorf("waits %v, want %v", got, want)
	}
}
