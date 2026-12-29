package session

import (
	"context"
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
			if asked := len(homes.asked) > 0; asked == (name == "an agent works here" || name == "agents may use nothing") {
				t.Errorf("%s: it is asked where that is: %v", name, asked)
			}
			if got := slices.Contains(on.Did(), "launch Letters"); got != c.opens {
				t.Errorf("%s: it was opened: %v, by %q", name, got, on.Did())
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
