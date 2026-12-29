package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// behinds is a store of what goes on behind one run. waiting is that words wait
// for it.
type behinds struct {
	mu      sync.Mutex
	n       int32
	ended   map[int32]string
	stops   []int32
	told    []int32
	left    []db.LeftBehindRow
	down    error
	waiting atomic.Bool
}

func (b *behinds) BeginBehind(context.Context, db.BeginBehindParams) (int32, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.down != nil {
		return 0, b.down
	}
	b.n++
	return b.n, nil
}

func (b *behinds) EndBehind(ctx context.Context, arg db.EndBehindParams) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ended == nil {
		b.ended = map[int32]string{}
	}
	b.ended[arg.N] = arg.Output
	return ctx.Err()
}

func (b *behinds) BehindNow(ctx context.Context, _ db.BehindNowParams) (db.BehindNowRow, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return db.BehindNowRow{Waiting: b.waiting.Load(), Stops: slices.Clone(b.stops)}, errors.Join(b.down, ctx.Err())
}

func (b *behinds) LeftBehind(context.Context, uuid.UUID) ([]db.LeftBehindRow, error) {
	return b.left, b.down
}

func (b *behinds) TellBehind(_ context.Context, arg db.TellBehindParams) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.told = append(b.told, arg.Ns...)
	return b.down
}

func (b *behinds) stop(n int32) { b.mu.Lock(); defer b.mu.Unlock(); b.stops = append(b.stops, n) }

// quickLanes are the lanes of a run at a computer, on a quick clock. noted is
// the states told of each.
func quickLanes(t *testing.T, s *behinds, reads ...string) (l *lanes, noted func() []string) {
	t.Helper()
	var mu sync.Mutex
	var all []string
	only := map[string]bool{}
	for _, r := range reads {
		only[r] = true
	}
	l = lanesOf(s, db.Run{ID: uuid.New(), DeviceID: ptr(uuid.New())}, only, func(_ context.Context, kind string, p any) error {
		is, ok := p.(behindPayload)
		if !ok || kind != kindBehind {
			t.Errorf("it is told of %s: %+v", kind, p)
		}
		mu.Lock()
		defer mu.Unlock()
		all = append(all, fmt.Sprintf("%d %s %s", is.N, is.Tool, is.State))
		return nil
	})
	l.after, l.least, l.every = 40*time.Millisecond, 10*time.Millisecond, time.Millisecond
	t.Cleanup(l.ends)
	return l, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(all) }
}

// slow is a tool that answers what it is asked once release is closed, and how
// often it was called.
func slow(name string, release <-chan struct{}) (agent.Tool, *atomic.Int32) {
	calls := new(atomic.Int32)
	return agent.Tool{Name: name, Invoke: func(ctx context.Context, args json.RawMessage) (string, error) {
		calls.Add(1)
		select {
		case <-release:
			return name + " " + string(args), nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}}, calls
}

func calls(t *testing.T, tl agent.Tool, args string) string {
	t.Helper()
	r, ok, err := tl.Call(t.Context(), json.RawMessage(args))
	if !ok {
		t.Fatal("it is no tool")
	}
	return r.Output + agent.FailureText(err)
}

var behindNow = make(chan struct{}) // closed: a tool that is done at once

func init() { close(behindNow) }

// A call is waited for as ever where it is quick. It goes on behind the run as
// soon as somebody says something, or after a while, and it is the same call.
func TestACallGoesOnBehindTheRun(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		waiting bool
		after   time.Duration
		done    bool
		behind  bool
	}{
		"it is quick":              {waiting: true, after: time.Hour, done: true},
		"somebody says something":  {waiting: true, after: time.Hour, behind: true},
		"nobody does, for a while": {after: 20 * time.Millisecond, behind: true},
	} {
		s, release := &behinds{}, make(chan struct{})
		s.waiting.Store(c.waiting)
		l, noted := quickLanes(t, s)
		l.after = c.after
		if c.done {
			close(release)
		}
		tl, made := slow("mail", release)
		got := calls(t, l.around(tl), `{"q":1}`)
		if is := strings.Contains(got, "goes on behind you as number 1"); is != c.behind || !is && got != `mail {"q":1}` {
			t.Errorf("%s: it answers %q", name, got)
		}
		if notes := l.notes(t.Context()); len(notes) != 0 {
			t.Errorf("%s: it is told %q of what is not over", name, notes)
		}
		if !c.behind {
			continue
		}
		if c.waiting { // still at work, and it is their words the run stays for
			soon, stop := context.WithTimeout(t.Context(), 5*time.Second)
			if on, err := l.stays(soon); !on || err != nil {
				t.Errorf("%s: with words waiting the run stays %v, %v", name, on, err)
			}
			stop()
		}
		close(release)
		if on, err := l.stays(t.Context()); !on || err != nil && !c.waiting {
			t.Errorf("%s: the run stays %v, %v", name, on, err)
		}
		s.waiting.Store(false)
		waitUntil(t, "that it is over", func() bool { return len(noted()) == 2 })
		notes := l.notes(t.Context())
		if len(notes) != 1 || !strings.Contains(notes[0], `mail {"q":1}`) || !strings.Contains(notes[0], "number 1") || len(l.notes(t.Context())) != 0 {
			t.Errorf("%s: it is told %q, want the result once", name, notes)
		}
		if on, err := l.stays(t.Context()); on || err != nil {
			t.Errorf("%s: with nothing behind it the run stays: %v, %v", name, on, err)
		}
		if made.Load() != 1 || !slices.Equal(s.told, []int32{1}) || s.ended[1] != `mail {"q":1}` || !slices.Equal(noted(), []string{"1 mail on", "1 mail done"}) {
			t.Errorf("%s: called %d times, told %v, kept %q, said %q", name, made.Load(), s.told, s.ended, noted())
		}
	}
}

// Two calls that may change something never overtake each other, whichever of
// them is waited for. One that only reads waits for nobody.
func TestTheOrderStays(t *testing.T) {
	t.Parallel()
	s, first := &behinds{}, make(chan struct{})
	l, _ := quickLanes(t, s, "look_up")
	send, _ := slow("send", first)
	move, moved := slow("move", behindNow)
	read, _ := slow("look_up", behindNow)

	calls(t, l.around(send), `1`)
	if got := calls(t, l.around(move), `2`); !strings.Contains(got, "number 2") || moved.Load() != 0 {
		t.Errorf("the second answers %q, and was made %d times before the first was over", got, moved.Load())
	}
	if got := calls(t, l.around(read), `3`); got != "look_up 3" {
		t.Errorf("one that reads answers %q", got)
	}
	close(first)
	waitUntil(t, "both", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.ended) == 2 })
	if notes := l.notes(t.Context()); len(notes) != 2 || !strings.Contains(notes[0], "send 1") || !strings.Contains(notes[1], "move 2") {
		t.Errorf("it is told %q, want both in their order", notes)
	}
}

// Only so many go on behind a run. One more is waited for, until there is room.
func TestSoManyGoOnBehind(t *testing.T) {
	t.Parallel()
	s, release, last := &behinds{}, make(chan struct{}), make(chan struct{})
	l, _ := quickLanes(t, s, "read")
	tl, _ := slow("read", release)
	for range behindMost {
		calls(t, l.around(tl), `1`)
	}
	other, _ := slow("read", last)
	got := make(chan string, 1)
	go func() { got <- calls(t, l.around(other), `5`) }()
	select {
	case is := <-got:
		t.Fatalf("the fifth answers %q", is)
	case <-time.After(4 * l.after):
	}
	close(last)
	if is := <-got; is != "read 5" {
		t.Errorf("the fifth answers %q, want its result", is)
	}
	close(release)
}

// Stopped by its person or by the agent one is cut off, and the rest goes on.
// Nobody is told of what they stopped themselves with a turn of its own.
func TestOneIsStopped(t *testing.T) {
	t.Parallel()
	for name, stop := range map[string]func(*lanes, *behinds) string{
		"by its person": func(_ *lanes, s *behinds) string { s.stop(1); return "" },
		"by the agent": func(l *lanes, _ *behinds) string {
			r, _, err := l.tool().Call(context.Background(), json.RawMessage(`{"number":1,"do":"stop"}`))
			return r.Output + agent.FailureText(err)
		},
	} {
		s, release := &behinds{}, make(chan struct{})
		l, noted := quickLanes(t, s, "read")
		tl, _ := slow("read", release)
		calls(t, l.around(tl), `1`)
		calls(t, l.around(tl), `2`)
		if got := stop(l, s); got != "" && !strings.Contains(got, "told to stop") {
			t.Errorf("%s: %q", name, got)
		}
		go func() {
			waitUntil(t, "that one is stopped", func() bool { return slices.Contains(noted(), "1 read stopped") })
			close(release)
		}()
		if on, err := l.stays(t.Context()); !on || err != nil {
			t.Errorf("%s: the run stays %v, %v; want it for the other", name, on, err)
		}
		notes := l.notes(t.Context())
		if len(notes) != 2 || !strings.Contains(notes[0], "it was stopped") || !strings.Contains(notes[1], "read 2") {
			t.Errorf("%s: it is told %q", name, notes)
		}
		if got := calls(t, l.tool(), `{"number":1,"do":"stop"}`); !strings.Contains(got, "nothing goes on") {
			t.Errorf("%s: stopped again it says %q", name, got)
		}
	}
	s := &behinds{}
	l, noted := quickLanes(t, s)
	tl, _ := slow("mail", nil)
	calls(t, l.around(tl), `1`)
	s.stop(1)
	if on, err := l.stays(t.Context()); on || err != nil {
		t.Errorf("with that alone stopped the run stays %v, %v", on, err)
	}
	waitUntil(t, "that it is told", func() bool { return slices.Contains(noted(), "1 mail stopped") })
}

// What fails, or gives more than a note has room for, or files, says so. The
// rest is read by the tool, once.
func TestWhatCameOfOneIsRead(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("row ", behindNote)
	picture := agent.Content{Type: agent.ContentImage, Blob: &agent.Blob{MediaType: "image/png", Name: "a chart"}}
	for name, c := range map[string]struct {
		result agent.ToolResult
		err    error
		panics bool
		note   string
		reads  bool
	}{
		"it fails":    {err: errors.New("no such mailbox"), note: "did not go through: no such mailbox"},
		"it panics":   {panics: true, note: "nobody knows how much of it was done"},
		"it is long":  {result: agent.ToolResult{Output: long}, note: "Read what it gave with behind", reads: true},
		"it is files": {result: agent.ToolResult{Output: "1 chart", Attach: []agent.Content{picture}}, note: "Read what it gave with behind", reads: true},
	} {
		l, _ := quickLanes(t, &behinds{})
		release := make(chan struct{})
		tl := agent.Tool{Name: "mail", Result: func(context.Context, json.RawMessage) (agent.ToolResult, error) {
			<-release
			if c.panics {
				panic("a bug")
			}
			return c.result, c.err
		}}
		calls(t, l.around(tl), `{}`)
		if got := calls(t, l.tool(), `{"number":1,"do":"read"}`); !strings.Contains(got, "still at work") {
			t.Errorf("%s: read too soon it says %q", name, got)
		}
		close(release)
		if _, err := l.stays(t.Context()); err != nil {
			t.Fatal(err)
		}
		if notes := l.notes(t.Context()); len(notes) != 1 || !strings.Contains(notes[0], c.note) || strings.Contains(notes[0], "row row") {
			t.Errorf("%s: it is told %.200q", name, notes)
		}
		if again := l.notes(t.Context()); len(again) != 0 {
			t.Errorf("%s: it is told once more: %.200q", name, again)
		}
		r, _, err := l.tool().Call(t.Context(), json.RawMessage(`{"number":1,"do":"read"}`))
		if (err == nil) != c.reads || c.reads && (r.Output != c.result.Output || len(r.Attach) != len(c.result.Attach)) {
			t.Errorf("%s: read it gives %d bytes, %d files, %v", name, len(r.Output), len(r.Attach), err)
		}
		if _, _, err := l.tool().Call(t.Context(), json.RawMessage(`{"number":1,"do":"read"}`)); err == nil {
			t.Errorf("%s: it is read twice", name)
		}
	}
	l, _ := quickLanes(t, &behinds{})
	for _, bad := range []string{`{"number":"one"}`, `{"number":1,"do":"go"}`} {
		if got := calls(t, l.tool(), bad); got == "" {
			t.Errorf("%s is taken", bad)
		}
	}
}

// A tool that panics while the run waits for it fails the run as it always did.
func TestAPanicInFrontIsTheRuns(t *testing.T) {
	t.Parallel()
	l, _ := quickLanes(t, &behinds{})
	defer func() {
		if p, ok := recover().(*agent.PanicError); !ok || p.Value != "a bug" {
			t.Errorf("it panics with %v", p)
		}
	}()
	calls(t, l.around(agent.Tool{Name: "mail", Invoke: func(context.Context, json.RawMessage) (string, error) { panic("a bug") }}), `{}`)
	t.Error("it does not panic")
}

// What asks the person, or works their computer, is waited for however long.
// Where the store is down a call is waited for as well: nobody could stop it.
func TestSomeAreAlwaysWaitedFor(t *testing.T) {
	t.Parallel()
	for name, down := range map[string]error{LookToolName: nil, AskToolName: nil, "mail": errors.New("down")} {
		s, release := &behinds{down: down}, make(chan struct{})
		s.waiting.Store(true)
		l, _ := quickLanes(t, s)
		tl, _ := slow(name, release)
		time.AfterFunc(4*l.after, func() { close(release) })
		if got := calls(t, l.around(tl), `1`); got != name+" 1" {
			t.Errorf("%s answers %q", name, got)
		}
	}
	for name, run := range map[string]db.Run{
		"in a chat":  {ID: uuid.New()},
		"a delegate": {ID: uuid.New(), DeviceID: ptr(uuid.New()), ParentRunID: ptr(uuid.New())},
	} {
		if lanesOf(&behinds{}, run, nil, nil) != nil {
			t.Errorf("a run %s has two lanes", name)
		}
	}
}

// A run that is over leaves nothing at work.
func TestNothingOutlivesTheRun(t *testing.T) {
	t.Parallel()
	s := &behinds{}
	l, noted := quickLanes(t, s)
	tl, _ := slow("mail", nil)
	calls(t, l.around(tl), `1`)
	l.ends()
	if got := noted(); !slices.Equal(got, []string{"1 mail on", "1 mail failed"}) {
		t.Errorf("it is told of %q", got)
	}
	ctx, stop := context.WithCancelCause(t.Context())
	calls(t, l.around(tl), `2`)
	stop(ErrCancelled)
	if on, err := l.stays(ctx); on || !errors.Is(err, ErrCancelled) {
		t.Errorf("a run that is stopped stays %v, %v", on, err)
	}
}

// A run taken up again is told what went on behind it: what came of it, or that
// nobody knows.
func TestWhatWasLeftBehindIsTold(t *testing.T) {
	t.Parallel()
	s := &behinds{left: []db.LeftBehindRow{{N: 1, Tool: "send"}, {N: 2, Tool: "mail", Ended: true, Output: "two mails"}, {N: 3, Tool: "logs", Ended: true, Output: strings.Repeat("x", 5*behindNote)}}}
	l, _ := quickLanes(t, s)
	if left, err := l.leftBehind(t.Context()); !left || err != nil {
		t.Fatalf("left %v, %v", left, err)
	}
	notes := l.notes(t.Context())
	if len(notes) != 3 || !strings.Contains(notes[0], "Nobody knows whether it was done") || !strings.Contains(notes[1], "two mails") || !strings.Contains(notes[2], "the rest of it is gone") || len(notes[2]) > 5*behindNote {
		t.Errorf("it is told %.300q", notes)
	}
	if !slices.Equal(s.told, []int32{1, 2, 3}) || l.notes(t.Context()) != nil {
		t.Errorf("told %v, want each once", s.told)
	}
	s.left, s.down = nil, errors.New("down")
	if _, err := l.leftBehind(t.Context()); err == nil {
		t.Error("a store that is down is not said")
	}
}

// A call that is over in a moment is waited for though somebody speaks: a note of
// it would cost one more request.
func TestAQuickCallIsWaitedForThoughTheySpeak(t *testing.T) {
	t.Parallel()
	s, release := &behinds{}, make(chan struct{})
	s.waiting.Store(true)
	l, _ := quickLanes(t, s)
	l.after, l.least = time.Hour, 10*time.Second
	tl, _ := slow("mail", release)
	time.AfterFunc(50*time.Millisecond, func() { close(release) })
	if got := calls(t, l.around(tl), `1`); got != "mail 1" {
		t.Errorf("it answers %q", got)
	}
}

// One that is over just as it would go behind is a result, and no note.
func TestWhatIsOverDoesNotGoBehind(t *testing.T) {
	t.Parallel()
	s := &behinds{}
	l, _ := quickLanes(t, s)
	tl, _ := slow("mail", behindNow)
	w := l.begin(t.Context(), tl, "mail", json.RawMessage(`1`))
	<-w.over
	if goes, err := l.goes(t.Context(), w); goes || err != nil || s.n != 0 {
		t.Errorf("it goes behind: %v, %v, as number %d", goes, err, s.n)
	}
}
