package act_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// person answers each question in turn, and says yes once they run out.
type person struct {
	answers []func(q act.Question, changed <-chan act.Question) act.Answer
	mu      sync.Mutex
	keepOut []string // the apps they do not want used

	asked []string
	may   []string
	did   []string

	unseen  bool // they let nobody see a window
	bare    []bool
	see     []string // the apps they were asked to let be seen
	unleft  int      // how often they were told that the system has to allow it
	waits   []bool
	aims    []act.Mouse
	spots   int                   // how many questions had a picture of the place
	spot    []byte                // that of the last of them
	ends    atomic.Pointer[error] // why it is to stop, once they said so
	touches func()                // what they do as they are told that they have the mouse

	still []func() error // what is said right before each thing is done, nothing once they run out
}

// stop is that they stop it, whatever is being done.
func (p *person) stop(why error) { p.ends.Store(&why) }

func (p *person) Still(context.Context) error {
	if why := p.ends.Load(); why != nil {
		return *why
	}
	if len(p.still) == 0 {
		return nil
	}
	now := p.still[0]
	p.still = p.still[1:]
	return now()
}

func (p *person) MaySee(_ context.Context, app act.App, _ bool) (bool, error) {
	p.see = append(p.see, app.Name)
	return p.Sees(app), nil
}

func (p *person) Sees(act.App) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.unseen
}

func (p *person) NoPictures()      { p.unleft++ }
func (p *person) Aims(m act.Mouse) { p.aims = append(p.aims, m) }
func (p *person) Waits(_ act.App, yes bool) {
	if p.waits = append(p.waits, yes); yes && p.touches != nil {
		p.touches()
	}
}

func (p *person) MayUse(_ context.Context, app act.App, bare bool) (bool, error) {
	p.may, p.bare = append(p.may, app.Name), append(p.bare, bare)
	return p.Uses(app), nil
}

func (p *person) Uses(app act.App) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !slices.Contains(p.keepOut, app.Name)
}

// off is that they let agents use an app no more.
func (p *person) off(app string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keepOut = append(p.keepOut, app)
}

func (p *person) Ask(ctx context.Context, q act.Question, changed <-chan act.Question) (act.Answer, error) {
	if p.asked = append(p.asked, q.Text); len(q.Spot) > 0 {
		p.spots++
		p.spot = q.Spot
	}
	if len(p.answers) == 0 {
		return act.Answer{Yes: true, Of: q}, ctx.Err()
	}
	answer := p.answers[0]
	p.answers = p.answers[1:]
	return answer(q, changed), ctx.Err()
}

func (p *person) Did(what string) { p.did = append(p.did, what) }

func says(words string) func(act.Question, <-chan act.Question) act.Answer {
	return func(q act.Question, _ <-chan act.Question) act.Answer { return act.Answer{Said: words, Of: q} }
}

func no(q act.Question, _ <-chan act.Question) act.Answer { return act.Answer{Of: q} }

func inbox() *pretend.Mail {
	return pretend.NewMail(
		pretend.Letter{From: "Dana Kim", Subject: "Lunch?", At: "11:10", Text: "Are you free at one?"},
		pretend.Letter{From: "Priya Nair", Subject: "Friday", At: "10:12", Text: "Does Friday still work for you?"},
	)
}

// steps is what an agent wrote, a line each, all of it there.
func steps(lines ...string) <-chan string {
	c := make(chan string, len(lines))
	for _, l := range lines {
		c <- l
	}
	close(c)
	return c
}

func equal(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n  %s\nwant:\n  %s", what, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// A person asks for a mail to be answered. The agent is shown the window,
// writes the whole job in one go, and the mail goes out once they have said
// yes to its words and to whom it goes.
func TestAWholeJobOnAPretendComputer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, sam := inbox(), &person{}
		on := pretend.New(&mail.Program)
		w := act.New(on, sam, nil, mail.App, "Answer Priya that Friday works for me")

		sight, err := w.Look(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		if want := "App: Mail. Window: \"Inbox\".\nOn the screen (what has no number is pressed by its words):\n1 row \"Dana Kim, Lunch?, 11:10\"\n2 row \"Priya Nair, Friday, 10:12\"\nIts menus:\n\"Message\": \"Send\"\n"; sight.String() != want {
			t.Fatalf("the agent is shown:\n%s\nwant:\n%s", sight, want)
		}
		equal(t, "its names", sight.Names, []string{"Dana Kim, Lunch?, 11:10", "Priya Nair, Friday, 10:12"})
		began := time.Now()
		got := w.Run(t.Context(), sight.List, steps(
			`press 2`, `press "Reply"`, `type "Message" "Friday works for me."`, `press "Send"`, `say "Done, Priya knows."`,
		), nil)

		if got.Next != act.Answered || got.Text != "Done, Priya knows." {
			t.Errorf("it ended %d with %q, want the agent's answer", got.Next, got.Text)
		}
		equal(t, "done", got.Done, []string{
			"Pressed “Priya Nair, Friday, 10:12”", "Pressed “Reply”", "Typed “Friday works for me.”",
			"Pressed “Send”: “Friday works for me.” has gone out to Priya Nair",
		})
		equal(t, "the person saw it done", sam.did, got.Done)
		equal(t, "asked", sam.asked, []string{"“Friday works for me.” Send it to Priya Nair?"})
		equal(t, "asked for the app once", sam.may, []string{"Mail"})
		if want := []pretend.Reply{{To: "Priya Nair", Text: "Friday works for me."}}; !slices.Equal(mail.Sent, want) {
			t.Errorf("sent %+v, want %+v", mail.Sent, want)
		}
		if took := time.Since(began); took > 500*time.Millisecond {
			t.Errorf("it took %s with an app that needs 80 ms a step: it waits where nothing is to come", took)
		}
	})
}

// "Make it Saturday" is no yes. It goes to the agent, whose new words take the
// place of the first ones and are asked about in turn.
func TestAChangeAtTheQuestionIsMadeAndAskedAbout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail := inbox()
		sam := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{says("make it Saturday")}}
		w := act.New(pretend.New(&mail.Program), sam, nil, mail.App, "Answer Priya that Friday works")
		sight, _ := w.Look(t.Context(), false)
		got := w.Run(t.Context(), sight.List, steps(`press 2`, `press "Reply"`, `type "Message" "Friday works."`, `press "Send"`, `say "Done."`), nil)
		if got.Next != act.Heard || got.Text != "make it Saturday" || len(mail.Sent) != 0 {
			t.Fatalf("%+v and %v sent, want what they said and nothing sent", got, mail.Sent)
		}
		w.Hears(act.NewSaid(got.Text, false, nil))
		got = w.Run(t.Context(), sight.List, steps(`type "Message" "Saturday works."`, `press "Send"`), nil)
		if want := []pretend.Reply{{To: "Priya Nair", Text: "Saturday works."}}; got.Next != act.More || !slices.Equal(mail.Sent, want) {
			t.Errorf("%+v, sent %+v, want %+v", got, mail.Sent, want)
		}
		equal(t, "asked", sam.asked, []string{"“Friday works.” Send it to Priya Nair?", "“Saturday works.” Send it to Priya Nair?"})
	})
}

// The person may change the words in the window by hand while they are asked.
// A yes to the words from before does not send the new ones.
func TestAYesCountsForTheWordsThatWereOnShow(t *testing.T) {
	t.Parallel()
	for name, sees := range map[string]bool{"they answer the first question": false, "they answer once they see it change": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail := inbox()
				on := pretend.New(&mail.Program)
				sam := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{
					func(q act.Question, changed <-chan act.Question) act.Answer {
						on.Change(func() { mail.Draft = "Friday works. See you!" })
						now := <-changed
						if now.Text != "“Friday works. See you!” Send it to Priya Nair?" || now.Holds != "Friday works. See you!" {
							t.Errorf("the question became %+v", now)
						}
						if sees {
							q = now
						}
						return act.Answer{Yes: true, Of: q}
					},
				}}
				w := act.New(on, sam, nil, mail.App, "Answer Priya that Friday works")
				sight, _ := w.Look(t.Context(), false)
				got := w.Run(t.Context(), sight.List, steps(`press 2`, `press "Reply"`, `type "Message" "Friday works."`, `press "Send"`), nil)
				if want := []pretend.Reply{{To: "Priya Nair", Text: "Friday works. See you!"}}; got.Next != act.More || !slices.Equal(mail.Sent, want) {
					t.Errorf("%+v, sent %+v, want %+v", got, mail.Sent, want)
				}
				if want := map[bool]int{false: 2, true: 1}[sees]; len(sam.asked) != want {
					t.Errorf("asked %q, want %d times", sam.asked, want)
				}
			})
		})
	}
}

func TestANoLeavesEverythingAsItIs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail := inbox()
		on := pretend.New(&mail.Program)
		w := act.New(on, &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}, nil, mail.App, "Answer Priya")
		sight, _ := w.Look(t.Context(), false)
		got := w.Run(t.Context(), sight.List, steps(`press 2`, `press "Reply"`, `type "Message" "Yes."`, `press "Send"`, `press "Discard"`), nil)
		time.Sleep(time.Minute)
		if got.Next != act.Refused || len(mail.Sent) != 0 || mail.Draft != "Yes." {
			t.Errorf("%+v, sent %+v, draft %q; want it to end there", got, mail.Sent, mail.Draft)
		}
	})
}

// A press that shows nothing may have worked all the same. Doing it again
// could send a mail twice, so it is said and left at that.
func TestWhatWasAgreedToIsDoneOnceWhateverItShows(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail := inbox()
		press := mail.Press
		mail.Press = func(it screen.Item) {
			if it.Label() != "Send" {
				press(it)
			}
		}
		on := pretend.New(&mail.Program)
		w := act.New(on, &person{}, nil, mail.App, "Answer Priya")
		sight, _ := w.Look(t.Context(), false)
		got := w.Run(t.Context(), sight.List, steps(`press 2`, `press "Reply"`, `type "Message" "Yes."`, `press "Send"`, `press "Send"`), nil)
		if want := "Pressed “Send”: “Yes.” may have gone out to Priya Nair, and nothing changed that can be seen"; got.Next != act.Unknown || !strings.Contains(got.Text, "must not be done again") || got.Done[len(got.Done)-1] != want {
			t.Errorf("%+v, want it said that nobody can tell, and noted %q", got, want)
		}
		if n := strings.Count(strings.Join(on.Did(), "\n"), `press "Send"`); n != 1 {
			t.Errorf("Send was pressed %d times, want once", n)
		}
	})
}

// The person takes their time, and the window goes on meanwhile. A yes to a
// button that is no longer there presses nothing.
func TestAYesToWhatIsGonePressesNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		buttons := []string{"Delete"}
		app := window(act.App{Name: "Drive"}, "Drive", func() (out []screen.Item) {
			for _, b := range buttons {
				out = append(out, item(0, screen.Button, b))
			}
			return out
		})
		on := pretend.New(app)
		who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, _ <-chan act.Question) act.Answer {
			on.Change(func() { buttons = []string{"Delete all"} })
			return act.Answer{Yes: true, Of: q}
		}}}
		if got := run(t, on, who, nil, app.App, "delete it", `press "Delete"`); got.Next != act.Failed || !strings.HasPrefix(got.Text, "“Delete” is gone") || len(on.Did()) != 0 {
			t.Errorf("%+v, did %q", got, on.Did())
		}
	})
}

// Words that went out are not asked about again with the next thing.
func TestWordsAreAskedAboutUntilTheyAreSent(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app, holds := page(screen.Document, "Comment", "")
		draw := app.Draw
		app.Draw = func() []screen.Item {
			return append(draw(), item(0, screen.Button, "Buy now"), item(0, screen.Button, "Post"), item(0, screen.Button, "Share"))
		}
		app.Press = func(it screen.Item) {
			if *holds += "."; it.Label() == "Post" {
				*holds = ""
			}
		}
		who := &person{}
		run(t, pretend.New(app), who, nil, app.App, "comment on it", `type "Comment" "Well done"`, `press "Buy now"`, `press "Post"`, `press "Share"`)
		equal(t, "asked", who.asked, []string{"Comment “Well done”. Press “Buy now”?", "“Well done.” Post it?", "Press “Share”?"})
	})
}

// The whole job is written before any of it is done, so a step may name what
// an earlier one has yet to bring up.
func TestAnItemThatIsNotThereYetIsWaitedFor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail := inbox()
		mail.Takes = 1500 * time.Millisecond
		w := act.New(pretend.New(&mail.Program), &person{}, nil, mail.App, "Answer Priya")
		sight, _ := w.Look(t.Context(), false)
		if got := w.Run(t.Context(), sight.List, steps(`press 2`, `press "Reply"`, `press "Discard"`), nil); got.Next != act.More {
			t.Errorf("%+v, want each waited for", got)
		}
		began := time.Now()
		got := w.Run(t.Context(), sight.List, steps(`press "Publish"`, `press "Reply"`), nil)
		if took := time.Since(began); got.Next != act.Failed || !strings.HasPrefix(got.Text, "“Publish” is not on the screen") || took < 2*time.Second || took > 5*time.Second {
			t.Errorf("%+v after %s, want it said after a while", got, took)
		}
	})
}

func TestWhatThePersonSaysComesBeforeTheNextStep(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail := inbox()
		on := pretend.New(&mail.Program)
		w := act.New(on, &person{}, nil, mail.App, "Open the mail from Dana")
		heard := make(chan string, 1)
		for range 32 { // Go takes either of two that are ready, so once proves nothing
			heard <- "no, from Priya"
			got := w.Run(t.Context(), screen.List{}, steps(`press "Dana Kim"`), heard)
			if got.Next != act.Heard || got.Text != "no, from Priya" || len(on.Did()) != 0 {
				t.Fatalf("%+v, did %q, want nothing done before they are heard", got, on.Did())
			}
		}
		close(heard) // the microphone is off
		if got := w.Run(t.Context(), screen.List{}, steps(`press "Priya Nair"`), heard); got.Next != act.More || len(on.Did()) != 1 {
			t.Errorf("%+v, did %q, want it to go on when nobody listens", got, on.Did())
		}
	})
}

// Lines come as the agent writes them. Each is done as it comes, and what the
// person says while it waits for the next is heard at once.
func TestEachStepIsDoneAsItsLineComes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail := inbox()
		on := pretend.New(&mail.Program)
		w := act.New(on, &person{}, nil, mail.App, "Answer Priya")
		sight, _ := w.Look(t.Context(), false)
		lines, heard, over := make(chan string), make(chan string), make(chan act.Report)
		go func() { over <- w.Run(t.Context(), sight.List, lines, heard) }()
		lines <- "press 2"
		time.Sleep(5 * time.Second) // the agent is slow today
		equal(t, "did meanwhile", on.Did(), []string{`Mail: press "Priya Nair, Friday, 10:12"`})
		heard <- "stop there"
		if got := <-over; got.Next != act.Heard || got.Text != "stop there" || len(got.Done) != 1 {
			t.Errorf("%+v", got)
		}
		ctx, stop := context.WithCancel(t.Context())
		go func() { over <- w.Run(ctx, sight.List, lines, heard) }()
		time.Sleep(time.Second)
		stop()
		if got := <-over; got.Next != act.Stopped {
			t.Errorf("stopped while it waited for a line: %+v", got)
		}
	})
}

// Stopped while it waits, while it asks, or between two steps, nothing more is
// done.
func TestARequestCanBeStoppedAnywhere(t *testing.T) {
	t.Parallel()
	for name, stopAt := range map[string]time.Duration{"at once": 0, "between steps": 85 * time.Millisecond, "at the question": 400 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail := inbox()
				on := pretend.New(&mail.Program)
				ctx, stop := context.WithCancel(t.Context())
				sam := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, _ <-chan act.Question) act.Answer {
					<-ctx.Done()
					return act.Answer{Yes: true, Of: q}
				}}}
				w := act.New(on, sam, nil, mail.App, "Answer Priya")
				sight, _ := w.Look(t.Context(), false)
				time.AfterFunc(stopAt, stop)
				got := w.Run(ctx, sight.List, steps(`press 2`, `press "Reply"`, `type "Message" "Yes."`, `press "Send"`), nil)
				did := len(on.Did())
				time.Sleep(time.Minute)
				if got.Next != act.Stopped || len(mail.Sent) != 0 || len(on.Did()) != did {
					t.Errorf("%+v, sent %v, did %q; want it stopped", got, mail.Sent, on.Did())
				}
			})
		})
	}
}

// A number is of the window an agent was shown. Once the work went to another, no
// number holds any more, also for what the agent writes later. So it is when the
// person goes on elsewhere.
func TestNumbersEndWithTheirWindow(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, notes := inbox(), &pretend.Program{App: act.App{Name: "Notes"}, Draw: func() []screen.Item {
			return []screen.Item{{Kind: screen.Window, Name: "Notes", Parent: -1, Enabled: true, W: 900, H: 600}, {Kind: screen.Button, Name: "New", Enabled: true, X: 10, Y: 30, W: 90, H: 20}}
		}}
		on := pretend.New(&mail.Program, notes)
		w := act.New(on, &person{}, nil, mail.App, "Open Notes")
		sight, _ := w.Look(t.Context(), false)
		if got := w.Run(t.Context(), sight.List, steps(`press 1`), nil); got.List.Text != sight.List.Text {
			t.Errorf("after a press the numbers are of %q, want the same window", got.List.Text)
		}
		got := w.Run(t.Context(), sight.List, steps(`open "Notes"`), nil)
		if got.Next != act.More || got.List.Text != "" || w.App().Name != "Notes" {
			t.Fatalf("%+v in %s, want no list, in Notes", got, w.App().Name)
		}
		if got := w.Run(t.Context(), got.List, steps(`press 1`), nil); got.Next != act.Failed || got.Text != "there is no item 1 on the list: look again" {
			t.Errorf("%+v, want that there is no such number", got)
		}
		w.At(mail.App)
		if now, err := w.Look(t.Context(), false); err != nil || now.App.Name != "Mail" {
			t.Errorf("the work is in %s (%v), want where they went on", now.App.Name, err)
		}
	})
}

// Right before anything is done it is asked whether it still may be, after a yes as
// well as with none needed. Where not, it is not done, and nobody is told that it
// was: what kept it is told.
func TestNothingIsDoneOnceItMayNotBe(t *testing.T) {
	t.Parallel()
	nothing := func() error { return nil }
	held := func() error { return errors.New("they spoke") }
	begin := func(steps ...string) []string { return append([]string{`press 2`, `press "Reply"`}, steps...) }
	for name, c := range map[string]struct {
		steps []string
		still []func() error // for each thing that is done, and after each yes
		did   int            // how many were done before
		asked int
	}{
		"a press":             {[]string{`press 2`}, []func() error{held}, 0, 0},
		"what is typed":       {begin(`type "Message" "Hi"`), []func() error{nothing, nothing, held}, 2, 0},
		"after a yes":         {begin(`type "Message" "Hi"`, `press "Send"`), []func() error{nothing, nothing, nothing, held}, 3, 1},
		"right before it":     {begin(`type "Message" "Hi"`, `press "Send"`), []func() error{nothing, nothing, nothing, nothing, held}, 3, 1},
		"a key":               {begin(`type "Message" "Hi"`, `key cmd+return`), []func() error{nothing, nothing, nothing, nothing, held}, 3, 1},
		"a command":           {begin(`type "Message" "Hi"`, `menu "Message > Send"`), []func() error{nothing, nothing, nothing, nothing, held}, 3, 1},
		"scrolling":           {[]string{`scroll down`}, []func() error{held}, 0, 0},
		"another app":         {[]string{`open "Files"`}, []func() error{held}, 0, 0},
		"an address":          {[]string{`web "https://openarity.dev"`}, []func() error{held}, 0, 0},
		"an address, asked":   {[]string{`web "https://openarity.dev/?q=secret"`}, []func() error{held}, 0, 1},
		"a file that runs":    {[]string{`open "Files"`, `open "setup.pkg"`}, []func() error{nothing, nothing, held}, 1, 1},
		"a file, after a yes": {[]string{`open "Files"`, `open "setup.pkg"`}, []func() error{nothing, held}, 1, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail := inbox()
				files := &pretend.Program{App: act.App{Name: "Files", Kind: act.Files}, Draw: func() []screen.Item {
					return []screen.Item{
						{Kind: screen.Window, Name: "Downloads", Parent: -1, Enabled: true, W: 900, H: 600},
						{Kind: screen.Row, Name: "setup.pkg", Enabled: true, X: 10, Y: 30, W: 200, H: 20},
					}
				}}
				on, sam := pretend.New(&mail.Program, files), &person{still: c.still}
				w := act.New(on, sam, nil, mail.App, "Open Files, and go to openarity.dev")
				sight, _ := w.Look(t.Context(), false)
				got := w.Run(t.Context(), sight.List, steps(c.steps...), nil)
				if got.Next != act.Failed || got.Text != "they spoke" || len(got.Done) != c.did || len(sam.did) != c.did || len(on.Did()) != c.did || len(sam.asked) != c.asked {
					t.Errorf("%+v, did %q, told %q, asked %q; want %d done, and what kept the next", got, on.Did(), sam.did, sam.asked, c.did)
				}
				if len(mail.Sent) != 0 {
					t.Errorf("sent %+v", mail.Sent)
				}
			})
		})
	}
}

// An agent's talk is passed over and kept. A step nobody can read stops the
// job, since the next may count on it.
func TestTalkIsKeptAndAnUnclearStepStops(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail := inbox()
		on := pretend.New(&mail.Program)
		w := act.New(on, &person{}, nil, mail.App, "Open the mail from Dana")
		got := w.Run(t.Context(), screen.List{}, steps("I will open it.", "", `press "Dana Kim"`, `type "Message" Yes`, `press "Delete"`), nil)
		if got.Next != act.Failed || !strings.Contains(got.Text, `type "Message" Yes`) || got.Words != "I will open it." {
			t.Errorf("%+v, want the step named and the talk kept", got)
		}
		equal(t, "did", on.Did(), []string{`Mail: press "Dana Kim, Lunch?, 11:10"`})
		for line, want := range map[string]act.Next{"look": act.Look, "see": act.See, "press 7": act.Failed, "click 1": act.Failed} {
			if got := w.Run(t.Context(), screen.List{}, steps(line, `press "Delete"`), nil); got.Next != want {
				t.Errorf("%q ends with %d %q, want %d", line, got.Next, got.Text, want)
			}
		}
	})
}

// They switch an app off while an agent works in it. From then on nothing of it is read,
// and nothing is done there, also not what they said yes to.
func TestAYesForAnAppIsTakenBack(t *testing.T) {
	t.Parallel()
	const row, reply, typed = "Pressed “Priya Nair, Friday, 10:12”", "Pressed “Reply”", "Typed “Friday works.”"
	for name, c := range map[string]struct {
		before int // which of the times that it is looked whether the next thing may be done
		asked  bool
		done   []string
	}{
		"before the first press":  {before: 1},
		"before another":          {before: 2, done: []string{row}},
		"before something typed":  {before: 3, done: []string{row, reply}},
		"after their yes to Send": {before: 4, done: []string{row, reply, typed}},
		"as Send is pressed":      {before: 5, done: []string{row, reply, typed}},
		"while they are asked":    {asked: true, done: []string{row, reply, typed}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, sam := inbox(), &person{}
				on, reads := pretend.New(&mail.Program), 0
				off := func() { sam.off("Mail"); reads = on.Reads("Mail") }
				for i := 1; i <= c.before; i++ {
					sam.still = append(sam.still, func() error {
						if i == c.before {
							off()
						}
						return nil
					})
				}
				if c.asked {
					sam.answers = append(sam.answers, func(q act.Question, _ <-chan act.Question) act.Answer {
						off()
						time.Sleep(time.Second) // while they think it is looked what changed
						return act.Answer{Yes: true, Of: q}
					})
				}
				w := act.New(on, sam, nil, mail.App, "Answer Priya that Friday works")
				sight, err := w.Look(t.Context(), false)
				if err != nil {
					t.Fatal(err)
				}
				got := w.Run(t.Context(), sight.List, steps(`press 2`, `press "Reply"`, `type "Message" "Friday works."`, `press "Send"`), nil)
				if want := "the person does not want Mail used"; got.Next != act.Failed || got.Text != want {
					t.Errorf("it ended %d with %q, want %q", got.Next, got.Text, want)
				}
				equal(t, "done", got.Done, c.done)
				if len(mail.Sent) != 0 || on.Reads("Mail") != reads {
					t.Errorf("sent %v, and it was read %d times since", mail.Sent, on.Reads("Mail")-reads)
				}
			})
		})
	}
}

// It is known of no app that they are in it.
func TestWithNoAppInFrontNobodyIsAsked(t *testing.T) {
	t.Parallel()
	mail, sam := inbox(), &person{}
	w := act.New(pretend.New(&mail.Program), sam, nil, act.App{}, "Answer Priya")
	if got := w.Run(t.Context(), screen.List{}, steps(`press "Reply"`), nil); got.Next != act.Failed || !strings.Contains(got.Text, "no app is in front") {
		t.Errorf("it ended %d with %q", got.Next, got.Text)
	}
	if got := w.Run(t.Context(), screen.List{}, steps(`open "Mail"`), nil); got.Next != act.More {
		t.Errorf("an app is not opened from there: %d with %q", got.Next, got.Text)
	}
	equal(t, "asked for", sam.may, []string{"Mail"})
}
