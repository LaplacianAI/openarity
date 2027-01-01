package shell

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/watch"
)

// atDesk is a shell that is linked, with agents let in, and whoever is at the computer.
func atDesk() (atTime, *dana) {
	d := &dana{}
	s := New(Options{System: d, Hands: desk(), Show: func(Shows) {}, Called: "Mac"})
	s.now.Linked, s.now.May, s.now.Allowed = &Linked{}, true, true
	return atTime{s}, d
}

// answer is what comes of Ready, and when.
type answer struct {
	begin bool
	over  bool // its time is over
	err   error
	after time.Duration
}

func (t atTime) readies(ctx context.Context) <-chan answer {
	got := make(chan answer, 1)
	began := time.Now()
	go func() {
		is, err := t.Ready(ctx, agents.Scheduled{Name: "Weekly report", Agent: "Max", Next: began})
		got <- answer{is == watch.Begin, is == watch.Lapsed, err, time.Since(began)}
	}()
	return got
}

func (t atTime) ask() *Ask {
	synctest.Wait()
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.now.Ask
}

// Where nobody is at the computer it begins without a word. Where they are at it they are asked, and each
// button does what it says. What they leave open begins once they pause, and nothing while it is locked.
func TestWhatIsDueWhileTheyAreThere(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		before func(t atTime, d *dana)
		does   Does // for the question, after a second
		then   func(t atTime, d *dana)
		asked  bool
		begin  bool
		after  time.Duration // at least, and ten seconds more at most
	}{
		"nobody is there":   {before: func(_ atTime, d *dana) { d.idle.Store(int64(pauses)) }, begin: true},
		"start now":         {does: Does{Yes: true}, asked: true, begin: true, after: time.Second},
		"skip this time":    {does: Does{}, asked: true, after: time.Second},
		"when I pause":      {does: Does{Later: true}, then: func(_ atTime, d *dana) { time.Sleep(time.Hour); d.idle.Store(int64(pauses)) }, asked: true, begin: true, after: time.Hour},
		"they said nothing": {then: func(_ atTime, d *dana) { time.Sleep(time.Hour); d.idle.Store(int64(pauses)) }, does: Does{Do: "nothing"}, asked: true, begin: true, after: time.Hour},
		"locked, and back":  {before: func(_ atTime, d *dana) { d.locked.Store(true); d.idle.Store(int64(time.Hour)) }, then: func(_ atTime, d *dana) { time.Sleep(2 * time.Hour); d.locked.Store(false) }, begin: true, after: 2 * time.Hour},
		"agents may not":    {before: func(t atTime, d *dana) { t.now.May = false; d.idle.Store(int64(pauses)) }, then: func(t atTime, _ *dana) { time.Sleep(time.Hour); t.change(func() { t.now.May = true }) }, begin: true, after: time.Hour},
		"not for a day":     {before: func(_ atTime, d *dana) { d.locked.Store(true) }, after: stale},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				at, d := atDesk()
				if c.before != nil {
					c.before(at, d)
				}
				got := at.readies(t.Context())
				time.Sleep(time.Second)
				if is := at.ask(); (is != nil) != c.asked {
					t.Fatalf("they are asked %+v", is)
				} else if is != nil {
					if is.Title != "Time for “Weekly report”" || is.Yes != "Start now" || is.Later != "When I pause" || is.No != "Skip it" ||
						is.Small != "Max does it on this Mac. It waits as long as you use it." {
						t.Errorf("they are asked %+v", is)
					}
					if c.does.Do == "" {
						c.does.Ask, c.does.MS = is.ID, 1000
						at.presses(c.does)
					}
				}
				if c.then != nil {
					go c.then(at, d)
				}
				is := <-got
				if is.err != nil || is.begin != c.begin || is.over != (name == "not for a day") || is.after < c.after || is.after > c.after+10*time.Second+time.Second {
					t.Errorf("it is %+v, want to begin: %v, after %s", is, c.begin, c.after)
				}
				if at.ask() != nil {
					t.Error("they are asked still")
				}
			})
		})
	}
	synctest.Test(t, func(t *testing.T) {
		at, _ := atDesk()
		ctx, stop := context.WithCancel(t.Context())
		got := at.readies(ctx)
		time.Sleep(time.Second)
		stop()
		if is := <-got; !errors.Is(is.err, context.Canceled) {
			t.Errorf("as this app ends it is %+v", is)
		}
	})
}

// While it is locked nobody is asked, as nobody could answer. Whoever unlocks it is there, and is.
func TestWhoeverUnlocksItIsAsked(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		at, d := atDesk()
		d.locked.Store(true)
		got := at.readies(t.Context())
		time.Sleep(time.Hour)
		if at.ask() != nil {
			t.Error("they are asked at a locked screen")
		}
		d.locked.Store(false)
		time.Sleep(looks + time.Second)
		is := at.ask()
		if is == nil {
			t.Fatal("they are back, and not asked")
		}
		d.locked.Store(true)
		time.Sleep(looks + time.Second)
		if at.ask() != nil {
			t.Error("they are asked on after they left")
		}
		d.locked.Store(false)
		time.Sleep(looks + time.Second)
		if again := at.ask(); again == nil || again.ID == is.ID {
			t.Errorf("once more back they are asked %+v", again)
		} else {
			at.presses(Does{Ask: again.ID, MS: 1000, Yes: true})
		}
		if is := <-got; !is.begin {
			t.Errorf("it is %+v", is)
		}
	})
}

// What came of one is told in words, also where nothing did.
func TestWhatCameOfItIsTold(t *testing.T) {
	t.Parallel()
	is := agents.Scheduled{Name: "Weekly report"}
	for want, c := range map[string]struct {
		b   agents.Begun
		why error
	}{
		"“Weekly report” began.":                                                                      {b: agents.Begun{Run: "r", Outcome: "late"}},
		"“Weekly report” did not begin. Its time was over.":                                           {b: agents.Begun{Outcome: "missed"}},
		"“Weekly report” did not begin. Its agent is not there any more.":                             {b: agents.Begun{Outcome: "skipped_target"}},
		"“Weekly report” did not begin. You may not start agents in this team any more.":              {b: agents.Begun{Outcome: "skipped_maker"}},
		"“Weekly report” did not begin. Its agent was at work until its time was over.":               {b: agents.Begun{Outcome: "skipped_busy"}},
		"“Weekly report” did not begin. Your team’s agents have done as much as they may in an hour.": {b: agents.Begun{Outcome: "skipped_cap"}},
		"“Weekly report” did not begin. The server said no.":                                          {why: errors.New("the server said no")},
	} {
		at, _ := atDesk()
		at.Began(is, c.b, c.why)
		if got := strings.Join(lines(at.now), "|"); !strings.Contains(got, want) {
			t.Errorf("they are told %q, want %q", got, want)
		}
	}
}

// In full access an agent sends and deletes without a question, as they chose. Not so where they said nothing for
// the work: it began at a time, and they may be away.
func TestWhatNobodySpokeForIsAlwaysAsked(t *testing.T) {
	t.Parallel()
	at, _ := atDesk()
	at.choices.Way, at.choices.Until = WayFull, time.Time{}
	p := person{at.Shell, t.Context()}
	if !p.goesAhead(t.Context(), act.Question{Text: "Send it?", Sends: true}) {
		t.Fatal("full access asks, so this shows nothing")
	}
	if p.goesAhead(t.Context(), act.Question{Text: "Send it?", Sends: true, Unasked: true}) {
		t.Error("it sends for somebody who is not there")
	}
}

// The whole way: something is due and nobody is at the computer. It begins by itself, works there, and still asks
// before it deletes, though they gave agents full access and say something else meanwhile: nobody spoke for this.
//
//nolint:paralleltest // the key store is the process's
func TestSomethingBeginsByItself(t *testing.T) {
	board := &pretend.Program{App: act.App{Name: "Board"}, Draw: func() []screen.Item {
		return []screen.Item{
			{Kind: screen.Window, Name: "Board", Parent: -1, Enabled: true, W: 900, H: 600},
			{Kind: screen.Button, Name: "Delete", Enabled: true, X: 10, Y: 30, W: 200, H: 20},
			{Kind: screen.Button, Name: "Archive", Enabled: true, X: 10, Y: 60, W: 200, H: 20},
			{Kind: screen.Text, Value: "Three things are on it", Enabled: true, X: 10, Y: 90, W: 200, H: 20},
			{Kind: screen.Text, Value: "The last is of today", Enabled: true, X: 10, Y: 120, W: 200, H: 20},
		}
	}}
	allowed := make(chan struct{})
	s := newTeam(t, func(r *run) {
		if r.id != "due w" {
			r.writes("2", "It is four.")
			return
		}
		<-allowed
		r.does(`press "Delete"`)
		got := r.sees()
		r.writes("1", "Not deleted: "+got.Problem)
	})
	s.due = []agents.Scheduled{{ID: "w", Name: "Weekly report", Agent: "Max", Next: time.Now()}}
	d := &dana{}
	d.idle.Store(int64(pauses))
	a := starts(t, s, func(o *Options) { o.System, o.Hands = d, pretend.New(board) })
	a.does(Does{Do: DoAsks, Text: string(WayFull), Yes: true})
	a.does(Does{Do: DoApp, Text: "Board", Yes: true})
	a.does(Does{Do: DoSees, Text: "Board", Yes: true})
	a.until("agents may use it", func(now Shows) bool {
		return now.Asks.Way == WayFull && slices.ContainsFunc(now.Apps, func(is App) bool { return is.Name == "Board" && is.May })
	})
	a.until("it began", says("“Weekly report” began."))
	a.does(Does{Do: DoSay, Text: "what is the time"}) // which is no yes to any of it
	a.until("they are answered", says("It is four."))
	close(allowed)
	ask := a.asked("Delete")
	a.does(Does{Do: DoAnswer, Ask: ask.ID, MS: 900})
	a.until("it is over", says("Not deleted"))
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.dues) != 1 || s.dues[0].Computer == nil || s.dues[0].Skip {
		t.Errorf("the server was told %+v", s.dues)
	}
}
