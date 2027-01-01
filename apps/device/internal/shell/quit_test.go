package shell

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/watch"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// After they quit, no run works here until the app is back. What begins at its time then may look at once, and an
// open offer is not left waiting unseen.
//
//nolint:paralleltest // the key store is the process's
func TestQuitAndWhatRuns(t *testing.T) {
	for name, c := range map[string]struct {
		quiet  bool // it begins quiet, and nobody quits
		offer  bool // it is offered to them as they quit
		unseen bool // a run looks while nothing is on show
		began  bool // and it is one that began by itself
	}{
		"a run while it is quiet":     {unseen: true},
		"a run as it began quiet":     {quiet: true, unseen: true},
		"what is due after they quit": {},
		"a run of what was found":     {unseen: true, began: true},
		"an offer open as they quit":  {offer: true},
	} {
		t.Run(name, func(t *testing.T) {
			looked := make(chan agents.Answer, 1)
			s := newTeam(t, func(r *run) {
				if strings.HasPrefix(r.id, "due ") {
					looked <- r.sees()
				}
			})
			s.looksFor = []agents.Watcher{{ID: "w", Name: "Mails", Source: "window", Place: "Mail", Every: 3600}}
			d, drawing := &dana{}, pretend.NewDrawing()
			a := starts(t, s, func(o *Options) {
				o.System, o.Hands, o.Quiet = d, pretend.New(&drawing.Program), c.quiet
			})
			a.does(Does{Do: DoApp, Text: "Blender", Yes: true})
			a.does(Does{Do: DoSees, Text: "Blender", Yes: true})
			a.until("it may go on", func(now Shows) bool { return knows(now) && now.Alone.Stays })
			due := func() {
				s.change(func() { s.due = []agents.Scheduled{{ID: "s", Name: "Report", Agent: "Max", Next: time.Now()}} })
				a.times.Changed()
			}
			if c.offer {
				due()
				a.until("they are asked", func(now Shows) bool { return now.Ask != nil })
			}
			if !c.quiet {
				a.does(Does{Do: DoLeave})
			}
			if now := a.until("it is quiet", left(LeftQuiet)); now.Ask != nil {
				t.Errorf("it still asks %+v", now.Ask)
			}
			if c.unseen {
				r := &run{t: s, id: "handed"}
				if c.began {
					r.id = "due found"
				}
				s.change(func() {
					s.runs = append(s.runs, r)
					s.put(r.id, stream.RunStarted{Agent: "Max"})
				})
				got := r.sees()
				if c.began {
					if got.Problem != "" {
						t.Errorf("its first look was refused: %s", got.Problem)
					}
					a.until("it is back", left(""))
				} else if got.Problem == "" {
					t.Errorf("it saw %+v unseen", got)
				}
				return
			}
			d.idle.Store(int64(pauses))
			if !c.offer {
				due()
			}
			a.until("it is back", left(""))
			select {
			case got := <-looked:
				if got.Problem != "" {
					t.Errorf("its first look was refused: %s", got.Problem)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("it did not look")
			}
		})
	}
}

// What they are saying as they quit goes nowhere, also where an agent began on the first of it already. A run that
// was begun somewhere else, and works in the chat alone, is ended as well.
//
//nolint:paralleltest // the key store is the process's
func TestQuitInTheMiddleOfAWord(t *testing.T) {
	works := make(chan struct{})
	defer close(works)
	s := newTeam(t, func(*run) { <-works })
	a := starts(t, s, nil)
	a.until("it is linked", func(now Shows) bool { return now.Linked != nil })
	s.change(func() {
		s.runs = append(s.runs, &run{t: s, id: "elsewhere"})
		s.put("elsewhere", stream.RunStarted{Agent: "Max"})
	})
	a.until("an agent is at work", func(now Shows) bool { return now.Busy })
	talks := &talk{s: a.Shell}
	talks.hears(t.Context(), speech.Heard{})
	talks.pauses("Write to Sam", nil)
	s.until(t, "an agent has the first of it", func() bool { return len(s.said) == 1 })
	a.does(Does{Do: DoLeave})
	a.until("nothing is left", left(LeftOver))
	s.until(t, "both are asked to end", func() bool { return slices.Contains(s.stopped, "elsewhere") && len(s.stopped) > 1 })
	talks.hears(t.Context(), speech.Heard{Words: "Write to Sam that he is fired", Sure: "Write to Sam that he is fired", Done: true})
	time.Sleep(200 * time.Millisecond)
	if got := s.heard(); len(got) != 1 || strings.Contains(got[0], "fired") {
		t.Errorf("they hear %q", got)
	}
}

// A run that only works in the chat is ended as they quit, and what they were saying then goes nowhere.
//
//nolint:paralleltest // the key store is the process's
func TestQuitEndsChatRunsAndTalk(t *testing.T) {
	works := make(chan struct{})
	defer close(works)
	s := newTeam(t, func(r *run) {
		r.writes("m", "On it.")
		<-works
	})
	a := starts(t, s, nil)
	a.does(Does{Do: DoSay, Text: "write to Priya"})
	a.until("an agent is at work", func(now Shows) bool { return now.Busy })
	talks := &talk{s: a.Shell}
	talks.hears(t.Context(), speech.Heard{})
	a.does(Does{Do: DoLeave})
	s.until(t, "it is asked to end", func() bool { return slices.Contains(s.stopped, "r1") })
	a.until("nothing is left", left(LeftOver))
	talks.hears(t.Context(), speech.Heard{Words: "write to Sam and send it", Sure: "write to Sam and send it", Pause: true})
	talks.hears(t.Context(), speech.Heard{Words: "send it", Sure: "send it", Done: true})
	a.does(Does{Do: DoSay, Text: "delete it"})
	time.Sleep(200 * time.Millisecond)
	if got := s.heard(); !slices.Equal(got, []string{"write to Priya"}) {
		t.Errorf("they hear %q", got)
	}
}

type finder struct {
	w     agents.Watcher
	b     agents.Begun
	err   error
	asked chan struct{}
}

func (f finder) Watchers(context.Context) ([]agents.Watcher, error) {
	return []agents.Watcher{f.w}, nil
}

func (f finder) ItFound(context.Context, string, agents.Find) (agents.Begun, error) {
	select {
	case f.asked <- struct{}{}:
	default:
	}
	return f.b, f.err
}

// A find that the server takes none of does not bring the app back.
//
//nolint:paralleltest // the key store is the process's
func TestAFindNotTakenStaysQuiet(t *testing.T) {
	for name, f := range map[string]finder{
		"the server is away": {err: errors.New("no answer")},
		"it is held":         {b: agents.Begun{Outcome: agents.Held}},
	} {
		t.Run(name, func(t *testing.T) {
			var looks atomic.Int32
			mac := pretend.New(&pretend.Program{App: act.App{PID: 1, Name: "Mail"}, Draw: func() []screen.Item {
				return []screen.Item{
					{Kind: screen.Window, Name: "Inbox", Parent: -1, Enabled: true},
					{Kind: screen.Text, Value: fmt.Sprint(looks.Add(1)), Enabled: true},
				}
			}})
			s := New(Options{System: &dana{}, Hands: mac, Show: func(Shows) {}, Called: "Mac"})
			s.now.Linked, s.now.May, s.now.Allowed, s.now.Left = &Linked{}, true, true, LeftQuiet
			if err := s.choices.set("Mail", true); err != nil {
				t.Fatal(err)
			}
			f.w = agents.Watcher{ID: "w", Name: "Mails", Source: "window", Place: "Mail"}
			f.asked = make(chan struct{}, 1)
			ctx, over := context.WithCancel(t.Context())
			ended := make(chan struct{})
			go func() { defer close(ended); _ = watch.NewLooks(f, s.looksAt()).Run(ctx) }()
			defer func() { over(); <-ended }()
			select {
			case <-f.asked:
			case <-time.After(30 * time.Second):
				t.Fatal("nothing was found")
			}
			over()
			<-ended
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.now.Left != LeftQuiet {
				t.Errorf("it is %q, want quiet", s.now.Left)
			}
		})
	}
}

// They tapped the key just as they quit. The microphone does not open any more, nor does an app that they named.
//
//nolint:paralleltest // the key store is the process's
func TestQuitHearsNothingMore(t *testing.T) {
	m, drawing := &mic{}, pretend.NewDrawing()
	s := newTeam(t, func(r *run) { r.writes("m", "Done.") })
	a := starts(t, s, func(o *Options) { o.Microphone, o.Ear, o.Hands = m, m, pretend.New(&drawing.Program) })
	a.does(Does{Do: DoApp, Text: "Blender", Yes: true})
	a.until("it may be used", func(now Shows) bool { return now.May && now.Allowed && now.Linked != nil })
	a.mu.Lock()
	a.apps = []string{"Blender"}
	a.mu.Unlock()
	talks := &talk{s: a.Shell}
	talks.hears(t.Context(), speech.Heard{}) // they begin to talk
	a.does(Does{Do: DoLeave})
	a.until("nothing is left", left(LeftOver))
	ctx, over := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer over()
	a.unmuted(ctx, &speech.Hearing{})
	if n := m.ons.Load(); n != 0 || ctx.Err() != nil {
		t.Errorf("the microphone was on %d times, and it listened until %v", n, ctx.Err())
	}
	const said = "Open Blender"
	if a.appIn(said) == "" {
		t.Fatal("it is no app to open")
	}
	talks.pauses(said, nil)
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.now.Talk) != 0 {
		t.Errorf("there is %+v", a.now.Talk)
	}
}
