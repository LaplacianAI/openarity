package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// at is where something of theirs is, whatever they say, but where that is "" or nothing of theirs.
type at struct {
	home  act.Home
	takes time.Duration
	asked []string
	went  []string
}

func (a *at) Went(to act.Home, said string, turn int) {
	a.went = append(a.went, fmt.Sprintf("%s for %q, %d", to.App, said, turn))
}

func (a *at) For(ctx context.Context, said string) (act.Home, string, bool) {
	a.asked = append(a.asked, said)
	select {
	case <-time.After(a.takes):
	case <-ctx.Done():
		return act.Home{}, "", false
	}
	return a.home, "mail", a.home != act.Home{} && !strings.Contains(said, "joke")
}

// They ask for their mail, and it is in front before any agent does a step. Its agent is told, and
// shown it. Where it cannot be opened, or they are in the middle of something, all is as ever.
func TestWhatTheyAskForOpensFirst(t *testing.T) {
	t.Parallel()
	mail := act.Home{App: "Letters"}
	for name, c := range map[string]struct {
		said    string
		typed   bool
		before  func(s *Session, on *pretend.Computer)
		home    act.Home
		takes   time.Duration
		keepOut []string
		opens   bool
		screen  string // what the agent is shown begins so
		has     string
	}{
		"they say it":               {said: "Check my mail", home: mail, opens: true, screen: isOpen("mail"), has: "from Priya"},
		"they type it":              {said: "Check my mail", typed: true, home: mail, before: func(_ *Session, on *pretend.Computer) { on.Touch() }, opens: true, screen: isOpen("mail"), has: "from Priya"},
		"agents may not use it":     {said: "Check my mail", home: mail, keepOut: []string{"Letters"}, opens: true, screen: isOpen("mail") + unshown},
		"it may be an echo":         {said: "Check my mail", home: mail, before: func(s *Session, _ *pretend.Computer) { s.Tells([]string{"Check my mail"}) }},
		"they type what is told":    {said: "Check my mail", typed: true, home: mail, before: func(s *Session, _ *pretend.Computer) { s.Tells([]string{"Check my mail"}) }, opens: true, screen: isOpen("mail"), has: "from Priya"},
		"they work with the mouse":  {said: "Check my mail", home: mail, before: func(_ *Session, on *pretend.Computer) { on.Touch() }},
		"agents may use nothing":    {said: "Check my mail", home: mail, before: func(s *Session, _ *pretend.Computer) { s.Allow(false) }},
		"it begins nowhere":         {said: "Tell me a joke", home: mail},
		"nobody knows where it is":  {said: "Check my mail"},
		"it is gone":                {said: "Check my mail", home: act.Home{App: "Gone"}},
		"it takes too long to know": {said: "Check my mail", home: mail, takes: time.Minute},
		"an agent works here":       {said: "Check my mail", home: mail, before: func(s *Session, _ *pretend.Computer) { s.jobs["r0"] = &job{s: s, run: "r0"} }},
		"one begins as it is judged": {said: "Check my mail", home: mail, takes: 500 * time.Millisecond, before: func(s *Session, _ *pretend.Computer) {
			time.AfterFunc(200*time.Millisecond, func() { s.mu.Lock(); s.jobs["r0"] = &job{s: s, run: "r0"}; s.mu.Unlock() })
		}},
	} {
		synctest.Test(t, func(t *testing.T) {
			letters := board("Letters", "from Priya")
			on := pretend.New(board("Board", "one"), letters)
			b, who := newBrain(func(*run) {}), &person{keepOut: c.keepOut}
			s := New(b, mac, on, who, nil, nil)
			homes := &at{home: c.home, takes: c.takes}
			s.OpensFirst(homes)
			s.Allow(true)
			if c.before != nil {
				c.before(s, on)
			}
			began := time.Now()
			if _, err := s.Heard(t.Context(), c.said, !c.typed); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if took := time.Since(began); took > 5*time.Second {
				t.Errorf("%s: they waited %s", name, took)
			}
			if asked := len(homes.asked) > 0; asked == (name == "an agent works here" || name == "agents may use nothing" || name == "it may be an echo") {
				t.Errorf("%s: it is asked where that is: %v", name, asked)
			}
			if got := slices.Contains(on.Did(), "launch Letters"); got != c.opens {
				t.Errorf("%s: it was opened: %v, by %q", name, got, on.Did())
			}
			if want := c.opens; want != slices.Equal(homes.went, []string{fmt.Sprintf("Letters for %q, 1", c.said)}) || !want && len(homes.went) > 0 {
				t.Errorf("%s: it is told that it went to %q", name, homes.went)
			}
			got := ""
			if b.said[0].Computer != nil {
				got = b.said[0].Computer.Screen
			}
			if !strings.HasPrefix(got, c.screen) || c.screen == "" && got != "" || !strings.Contains(got, c.has) || c.has == "" && got != c.screen {
				t.Errorf("%s: its agent is shown %q, want %q and %q", name, got, c.screen, c.has)
			}
			var steps []string
			for _, st := range who.steps {
				if st.What != "" {
					steps = append(steps, st.Agent+": "+st.What)
				}
				if st.What != "" && !st.Own {
					t.Errorf("%s: %+v is told as an agent's", name, st)
				}
			}
			want := []string{ThisComputer + ": Opens mail", ThisComputer + ": Opened Letters"}
			if name == "it is gone" {
				want = want[:1]
			} else if !c.opens {
				want = nil
			}
			if !slices.Equal(steps, want) {
				t.Errorf("%s: they are told %q, want %q", name, steps, want)
			}
		})
	}
}

// The first words of what they say open it, while they still talk. The rest does not do it again,
// and nor does what this computer says itself, or what they said to one that asked.
func TestAPlaceOpensOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "one"), board("Letters", "from Priya"))
		b, homes := newBrain(func(*run) {}), &at{home: act.Home{App: "Letters"}}
		s := New(b, mac, on, &person{}, nil, nil)
		s.OpensFirst(homes)
		s.Allow(true)
		talk, sends := s.Begin("open my mail…")
		over := make(chan error, 1)
		go func() { over <- sends(t.Context()) }()
		time.Sleep(time.Second)
		if err := talk.End(t.Context(), "and read me the last", "open my mail and read me the last"); err != nil {
			t.Fatal(err)
		}
		if err := <-over; err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(homes.asked, []string{"open my mail…"}) || len(on.Did()) != 1 {
			t.Errorf("asked of %q, and did %q", homes.asked, on.Did())
		}
		for _, w := range []*words{{theirs: "x", first: true, ours: true}, {theirs: "x", first: true, bot: "b"}, {theirs: "x"}, {theirs: "x", first: true, app: act.App{Name: "Board"}}} {
			s.opensFirst(t.Context(), w)
		}
		if len(homes.asked) != 1 {
			t.Errorf("asked of %q", homes.asked)
		}
	})
}

// They say stop, begin to type, or agents may do nothing any more, as something is about to open:
// then it does not.
func TestAPlaceDoesNotOpenAfterAll(t *testing.T) {
	t.Parallel()
	for name, then := range map[string]func(s *Session, on *pretend.Computer){
		"they say stop":         func(s *Session, _ *pretend.Computer) { _ = s.Stop(context.Background()) },
		"they use their mouse":  func(_ *Session, on *pretend.Computer) { on.Touch() },
		"agents may do nothing": func(s *Session, _ *pretend.Computer) { s.Allow(false) },
		"an agent begins to work": func(s *Session, _ *pretend.Computer) {
			s.mu.Lock()
			s.jobs["r0"] = &job{s: s, run: "r0"}
			s.mu.Unlock()
		},
	} {
		synctest.Test(t, func(t *testing.T) {
			on := pretend.New(board("Board", "one"), board("Letters", "from Priya"))
			who := &person{}
			s := New(newBrain(func(*run) {}), mac, on, who, nil, nil)
			homes := &at{home: act.Home{App: "Letters"}}
			s.OpensFirst(homes)
			s.Allow(true)
			time.Sleep(time.Minute)
			who.does = func(st Step) {
				if strings.HasPrefix(st.What, "Opens ") {
					then(s, on)
				}
			}
			w := &words{key: "k", theirs: "Check my mail", said: time.Now(), first: true}
			s.lifts(w, nil)
			s.opensFirst(t.Context(), w)
			if got := on.Did(); len(got) != 0 || len(homes.went) != 0 || w.opened != "" {
				t.Errorf("%s: it did %q, and went to %q", name, got, homes.went)
			}
		})
	}
}

// Who stops an app that was to open with no agent has nobody go on with it.
func TestAnAppIsStoppedAsItOpens(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on, who := pretend.New(board("Board", "one"), board("Letters", "from Priya")), &person{}
		s := New(newBrain(func(*run) {}), mac, on, who, nil, nil)
		s.Allow(true)
		who.does = func(st Step) {
			if st.What != "" {
				_ = s.Stop(t.Context())
			}
		}
		if err := s.OpensApp(t.Context(), "Letters", "open Letters"); !errors.Is(err, ErrStopped) || len(on.Did()) != 0 {
			t.Errorf("it did %q, with %v", on.Did(), err)
		}
	})
}

// Each step says which of their words it is for. After they said more to an agent at work nobody
// knows that, unless they only turned round what they said before.
func TestAStepSaysWhatItIsFor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(r *run) {
			r.does(`open "Letters"`)
			_, _ = r.sees()
		})
		who := &person{}
		s := New(b, mac, pretend.New(board("Board", "one"), board("Letters", "a")), who, nil, nil)
		s.Allow(true)
		if err := s.Say(t.Context(), "show me the letters"); err != nil {
			t.Fatal(err)
		}
		if at := slices.IndexFunc(who.steps, func(st Step) bool { return st.Opened.App == "Letters" }); at < 0 || who.steps[at].Said != "show me the letters" || who.steps[at].Turn != 1 {
			t.Errorf("the steps are %+v", who.steps)
		}
	})
	first := &words{theirs: "show me", nth: 1}
	for name, c := range map[string]struct {
		then *words
		said string
		turn int
	}{
		"nothing more":            {nil, "show me", 1},
		"the rest of it":          {&words{theirs: "show me the letters", nth: 2, on: first}, "show me the letters", 1},
		"a correction":            {&words{theirs: "No, in Notes", nth: 2}, "No, in Notes", 2},
		"what they meant":         {&words{theirs: "show me the ledger", nth: 2, instead: true}, "show me the ledger", 2},
		"more":                    {&words{theirs: "and who wrote it", nth: 2}, "", 1},
		"what this computer says": {&words{theirs: "show me", ours: true, nth: 2}, "show me", 1},
	} {
		s := New(newBrain(func(*run) {}), mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
		j := s.begin("r1", "Max", *first)
		if c.then != nil {
			j.hears(t.Context(), c.then, "")
		}
		if j.said != c.said || j.turn != c.turn {
			t.Errorf("%s: its steps are for %q, %d, want %q, %d", name, j.said, j.turn, c.said, c.turn)
		}
		if c.then != nil && c.then.instead && (j.wish != c.said || j.from.theirs != c.said) {
			t.Errorf("%s: it works for %q, %q", name, j.wish, j.from.theirs)
		}
	}
	s := New(newBrain(func(*run) {}), mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
	if j := s.begin("r1", "Max", words{theirs: "show me", ours: true, nth: 3}); j.said != "" || j.wish != "" {
		t.Errorf("what this computer told its agent has it work for %q, %q", j.said, j.wish)
	}
}

// Its agent has to know that the line before was never said, and what the steps are for from then on.
func TestWhatTheyMeantIsToldInstead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(r *run) { r.awaits(); r.does(`press "one"`) })
		b.steers()
		who := &person{}
		s := New(b, mac, pretend.New(board("Board", "one")), who, nil, nil)
		s.Allow(true)
		wait := later(time.Second, func() {
			if err := s.Meant(t.Context(), "show me the board", "show me the bored"); err != nil {
				t.Error(err)
			}
		})
		if _, err := s.Heard(t.Context(), "show me the bored", true); err != nil {
			t.Fatal(err)
		}
		wait()
		if got, want := b.said[1].Text, "That was heard wrong: “show me the bored”. I said: show me the board"; got != want {
			t.Errorf("its agent is told %q, want %q", got, want)
		}
		if len(s.lines) != 2 {
			t.Errorf("it keeps %+v", s.lines)
		}
		if !slices.ContainsFunc(who.steps, func(st Step) bool { return st.Said == "show me the board" }) {
			t.Errorf("the steps are for %+v", who.steps)
		}
	})
}

// The site that an agent opens is told with that step alone, and not one that led on to another.
func TestASiteIsToldWithItsStep(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		page := act.Page{Loaded: true}
		chrome := board("Chrome", "one")
		chrome.Kind = act.Browser
		was := chrome.Draw
		chrome.Draw = func() []screen.Item {
			return append(was(), screen.Item{Kind: screen.Page, Name: "page", Enabled: true})
		}
		chrome.Page = func() act.Page { return page }
		chrome.Go = func(address string) {
			if page.Address = address; strings.Contains(address, "elsewhere") {
				page.Address = "https://signin.example/"
			}
		}
		b := newBrain(func(r *run) {
			r.does(`web "https://mail.google.com"`, `press "one"`, `web "https://elsewhere.example"`)
			_, _ = r.sees()
		})
		who := &person{}
		s := New(b, mac, pretend.New(chrome), who, nil, nil)
		s.Allow(true)
		if err := s.Say(t.Context(), "open mail.google.com and elsewhere.example"); err != nil {
			t.Fatal(err)
		}
		sites := map[string]string{}
		for _, st := range who.steps {
			if strings.HasPrefix(st.What, "Opened") || strings.HasPrefix(st.What, "Pressed") {
				sites[strings.Fields(st.What)[0]+" "+strings.Trim(strings.Fields(st.What)[1], ",“”")] = st.Opened.Address
			}
		}
		if len(sites) != 3 || sites["Opened mail.google.com"] != "https://mail.google.com" || sites["Pressed one"] != "" || sites["Opened elsewhere.example"] != "" {
			t.Errorf("the steps %q are told with the sites %q", who.did, sites)
		}
	})
}

// They have an app opened, and nothing more. It is told as this computer's doing. While an agent
// works here, or may not, it is not done, and an app that does not open is told as an error.
func TestAnAppIsOpenedWithNoAgent(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		app    string
		before func(s *Session)
		opens  bool
	}{
		"it opens":               {app: "Letters", opens: true},
		"it is gone":             {app: "Gone"},
		"an agent works here":    {app: "Letters", before: func(s *Session) { s.jobs["r0"] = &job{s: s, run: "r0"} }},
		"agents may use nothing": {app: "Letters", before: func(s *Session) { s.Allow(false) }},
	} {
		synctest.Test(t, func(t *testing.T) {
			on, who := pretend.New(board("Board", "one"), board("Letters", "from Priya")), &person{}
			b := newBrain(func(*run) {})
			s := New(b, mac, on, who, nil, nil)
			s.Allow(true)
			if c.before != nil {
				c.before(s)
			}
			err := s.OpensApp(t.Context(), c.app, "open "+c.app)
			if got := slices.Contains(on.Did(), "launch Letters"); got != c.opens || (err == nil) != c.opens {
				t.Errorf("%s: it was opened: %v, with %v", name, got, err)
			}
			if c.opens && (len(who.steps) != 3 || who.steps[1].What != "Opened Letters" || !who.steps[1].Own) {
				t.Errorf("%s: they are told %+v", name, who.steps)
			}
			if len(b.said) != 0 {
				t.Errorf("%s: an agent hears %+v", name, b.said)
			}
		})
	}
}

// Whoever hears what they say next is told what was opened with no agent, once and not for long.
func TestAnAgentHearsWhatWasOpenedWithoutIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(*run) {})
		s := New(b, mac, pretend.New(board("Board", "one"), board("Letters", "from Priya")), &person{}, nil, nil)
		s.Allow(true)
		told := func(said string) bool {
			if err := s.Say(t.Context(), said); err != nil {
				t.Fatal(err)
			}
			last := b.said[len(b.said)-1].Computer
			return last != nil && strings.HasPrefix(last.Screen, "(Just before, they said “open Letters”, and this computer opened Letters for it.)\n")
		}
		opens := func() {
			if err := s.OpensApp(t.Context(), "Letters", "open Letters"); err != nil {
				t.Fatal(err)
			}
		}
		if told("how are you") {
			t.Error("nothing was opened, and it is told")
		}
		if opens(); !told("no, the other one") || told("and now") {
			t.Error("it is not told once")
		}
		opens()
		if s.openedAlone(&words{ours: true}) != "" || !told("no, the other one") {
			t.Error("what this computer says itself takes it away")
		}
		opens()
		if time.Sleep(aloneFor + time.Second); told("no, the other one") {
			t.Error("it is told late")
		}
	})
}

// The line put right is taken back, also where they said more since.
func TestALineBeforeTheLastIsTakenBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := New(newBrain(func(*run) {}), mac, pretend.New(board("Board")), &person{}, nil, nil)
		first, last := &words{key: "a", theirs: "open the bored"}, &words{key: "b", theirs: "yes"}
		s.lifts(first, nil)
		s.lifts(last, nil)
		delete(s.aloft, "a")
		delete(s.aloft, "b")
		if err := s.Meant(t.Context(), "open the board", "open the bored"); err != nil {
			t.Fatal(err)
		}
		if !first.uttered[0].TakenBack() || last.uttered[0].TakenBack() {
			t.Error("the wrong line was taken back")
		}
	})
}

// A question open for a run that heard the line is withdrawn with it.
func TestAQuestionFromAWrongLineIsWithdrawn(t *testing.T) {
	t.Parallel()
	s := New(newBrain(func(*run) {}), mac, pretend.New(board("Board")), &person{}, nil, nil)
	w := &words{key: "a", theirs: "archive it"}
	s.lifts(w, nil)
	ctx, retract := context.WithCancelCause(t.Context())
	before := &words{key: "b", theirs: "open the bored"} // which was taken back before it was asked
	s.lifts(before, nil)
	before.uttered[0].TakeBack()
	s.jobs["r"] = &job{s: s, retract: retract, asksFor: append(slices.Clone(w.uttered), before.uttered...)}
	s.TakeBack("something else")
	if ctx.Err() != nil {
		t.Fatal("withdrawn for another line")
	}
	s.TakeBack("archive it")
	if ctx.Err() == nil {
		t.Fatal("it is still asked")
	}
}

// What they are asked for the wrong line goes, and nothing is sent, whether they say yes or not.
func TestNothingIsSentForAWrongLine(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{after(time.Minute, act.Answer{Yes: true})}}
		s, _, mail, _ := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			if got := r.told(t); got.Problem != heardOtherwise {
				t.Errorf("the agent is told %+v", got)
			}
		})
		wait := later(10*time.Second, func() { s.TakeBack("Tell Priya Friday works") })
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		wait()
		if len(mail.Sent) != 0 {
			t.Errorf("sent %+v", mail.Sent)
		}
	})
}

// A correction that reached nobody is kept as one.
func TestALostCorrectionIsKeptAsOne(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(*run) {})
		b.lost["That was heard wrong: “the bored”. I said: the board"] = errors.New("no way there")
		err := New(b, mac, pretend.New(board("Board")), &person{}, nil, nil).Meant(t.Context(), "the board", "the bored")
		var lost *UnsaidError
		if !errors.As(err, &lost) || lost.wrong != "the bored" || lost.Text != "the board" {
			t.Errorf("it is lost as %+v", err)
		}
	})
}

// Sent again, a correction still says that it is one.
func TestACorrectionSaidAgainIsStillOne(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(*run) {})
		s := New(b, mac, pretend.New(board("Board")), &person{}, nil, nil)
		if err := s.Again(t.Context(), &UnsaidError{Text: "the board", wrong: "the bored", key: "k"}); err != nil {
			t.Fatal(err)
		}
		if got, want := b.said[0].Text, "That was heard wrong: “the bored”. I said: the board"; got != want {
			t.Errorf("told %q, want %q", got, want)
		}
	})
}

// A name told that is in no window is an echo too, and a request that holds one is not.
func TestWhatOnlyNamesSomebodyToldIsAnEcho(t *testing.T) {
	t.Parallel()
	s := New(newBrain(func(*run) {}), mac, pretend.New(board("Board")), &person{}, nil, nil)
	s.Tells([]string{"Dana Kim", "Max"})
	for said, want := range map[string]bool{"Max.": true, "Dana Kim, Max": true, "Max, open Notes": false, "yes": false} {
		if s.echoes(said) != want {
			t.Errorf("%q: echo %v", said, !want)
		}
	}
}
