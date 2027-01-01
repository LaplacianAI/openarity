package shell

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech/pretend"
)

// mic is a microphone that a test speaks into, and the ear that hears it.
type mic struct {
	pretend.Voice
	err    error         // why it hears nothing
	asks   chan struct{} // until it is closed they are asked whether this app may
	away   atomic.Bool   // the ear is on its way
	doubts atomic.Bool   // it is sure of nothing
	fails  atomic.Bool   // it hears nothing any more
	told   atomic.Value  // the names that it was told last
	shown  atomic.Int32  // how often they were shown where to allow it
	ons    atomic.Int32  // how often it was on
	alone  atomic.Bool   // it leaves out what this computer says itself
	leaves atomic.Int32  // how often it was told to

	mu   sync.Mutex
	into chan []byte // while it is on
	off  <-chan struct{}
}

func (m *mic) There() bool { return !m.away.Load() }

func (m *mic) Words(_ context.Context, sound []byte, how speech.How) (words string, unsure bool, err error) {
	if m.fails.Load() {
		return "", false, errors.New("no such ear")
	}
	m.told.Store(how.Names)
	return m.Hears(sound), m.doubts.Load(), nil
}

func (m *mic) Allow(context.Context) error { m.shown.Add(1); return nil }

func (m *mic) Alone() bool { return m.alone.Load() }

func (m *mic) LeaveOut() { m.leaves.Add(1) }

func (m *mic) Listen(ctx context.Context) (<-chan []byte, error) {
	if m.asks != nil {
		select {
		case <-m.asks:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if m.err != nil {
		return nil, m.err
	}
	m.ons.Add(1)
	out, into := make(chan []byte), make(chan []byte)
	go func() {
		defer close(out)
		for {
			select {
			case piece, more := <-into:
				if !more {
					return
				}
				select {
				case out <- piece:
				case <-ctx.Done():
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.into, m.off = into, ctx.Done()
	return out, nil
}

// says has a script said into it (pretend.Voice), as fast as it is heard, and is whether it
// was on for all of that.
func (m *mic) says(script string) bool { return m.sounds(m.Says(script)) }

// sounds has some sound come to it, whatever that is.
func (m *mic) sounds(sound []byte) bool {
	m.mu.Lock()
	into, off := m.into, m.off
	m.mu.Unlock()
	for piece := range slices.Chunk(sound, 640) {
		select {
		case into <- piece:
		case <-off:
			return false
		}
	}
	return true
}

// hears starts the app with a microphone, and unmutes it.
func hears(t *testing.T, s *team, m *mic) *app {
	t.Helper()
	a := starts(t, s, func(o *Options) { o.Microphone, o.Ear = m, m })
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice != nil && now.Voice.On })
	m.says("|400") // it knows the room
	return a
}

func talks(now Shows) bool { return now.Voice != nil && now.Voice.Talks }

func (s *team) heard() (all []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.said {
		all = append(all, w.Text)
	}
	return all
}

// What they say is on show while they say it, and goes out once they are done.
//
//nolint:paralleltest // the key store is the process's
func TestWhatTheySayAloud(t *testing.T) {
	s, m := newTeam(t, func(r *run) { r.writes("1", "Nothing.") }), &mic{}
	a := starts(t, s, func(o *Options) { o.Microphone, o.Ear = m, m })
	if v := a.until("it is linked", func(now Shows) bool { return now.Linked != nil }).Voice; v == nil || v.On || m.ons.Load() != 0 {
		t.Fatalf("it is %+v before they want that, and the microphone was on %d times", v, m.ons.Load())
	}
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice.On })
	m.says("|400 what is new")
	if now := a.until("some of it is there", func(now Shows) bool { return now.Voice.Words != "" }); !now.Voice.Talks || !strings.HasPrefix(now.Voice.Words, "what") && !strings.HasPrefix(now.Voice.Words, "?") {
		t.Errorf("while they talk it is %+v", now.Voice)
	}
	m.says("|1500")
	now := a.until("it is answered", says("Nothing."))
	if equal(t, "they hear", s.heard(), []string{"what is new"}); now.Voice.Talks || now.Voice.Words != "" || !now.Voice.On {
		t.Errorf("then it is %+v", now.Voice)
	}
	equal(t, "it shows", lines(a.until("all is over", func(now Shows) bool { return !now.Busy })), []string{"said what is new", "agent Max: Nothing."})
	m.says("and |60 today |1500")
	s.until(t, "they go on", func() bool { return len(s.said) == 2 })
	if n := m.ons.Load(); n != 1 {
		t.Errorf("the microphone was on %d times, want that it stays on", n)
	}
}

// An agent begins on the first words, and has the rest once they are done. On show it is
// one thing they said.
//
//nolint:paralleltest // the key store is the process's
func TestAnAgentBeginsOnTheFirstWords(t *testing.T) {
	works := make(chan struct{})
	s, m := newTeam(t, func(r *run) {
		if r.asked == "reply to Priya…" {
			r.does(`press "Priya Nair"`)
		}
		<-works
	}), &mic{}
	a := hears(t, s, m)
	a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
	m.says("reply to Priya |300")
	s.until(t, "the first words are there", func() bool { return len(s.said) == 1 })
	if now := a.until("her mail is open while they still talk", says("Pressed “Priya Nair, Friday, 10:12”")); !talks(now) {
		t.Errorf("they are done: %+v", now.Voice)
	}
	m.says("that Friday works |2000")
	s.until(t, "the rest is there", func() bool { return len(s.said) == 2 })
	equal(t, "they hear", s.heard(), []string{"reply to Priya…", "…that Friday works"})
	now := a.until("all of it is on show", says("reply to Priya that Friday works"))
	equal(t, "it shows", lines(now), []string{"said reply to Priya that Friday works", "step Max: Pressed “Priya Nair, Friday, 10:12”"})
	close(works)
}

// hearing is what an ear tells of what they say: the words so far, with a | after those that are sure to
// stay, and a / where they paused.
func (a *app) hearing(all ...string) {
	a.t.Helper()
	talks := &talk{s: a.Shell}
	talks.hears(a.t.Context(), speech.Heard{})
	last := ""
	for _, said := range all {
		sure, more, _ := strings.Cut(said, "|")
		h := speech.Heard{Words: sure + more, Sure: strings.TrimSpace(sure)}
		if before, paused := strings.CutSuffix(said, "/"); paused {
			h = speech.Heard{Words: before, Sure: before, Pause: true}
		}
		last = h.Words
		talks.hears(a.t.Context(), h)
	}
	talks.hears(a.t.Context(), speech.Heard{Words: last, Sure: last, Done: true})
}

// Whatever they want is begun on as soon as it is known that they say more. What they said in one go is
// one thing, and what is for nobody here, or could not be turned round, waits for its end.
//
//nolint:paralleltest // the key store is the process's
func TestItBeginsWhileTheyTalk(t *testing.T) {
	const paint, tab = "can you paint this photo", " in the other tab"
	for name, c := range map[string]struct {
		hears []string
		none  bool // it is for no agent
		want  []string
	}{
		"after a pause":         {[]string{"can| you", paint + "/", paint + "| in", paint + " in| the other tab", paint + tab + "/"}, false, []string{paint + "…", "…in the other tab"}},
		"in one go, and short":  {[]string{"can you| paint", paint + "/"}, false, []string{paint}},
		"after another pause":   {[]string{"paint this/", "paint this| sunset", "paint this sunset photo/", "paint this sunset photo| in", "paint this sunset photo in the tab/"}, false, []string{"paint this sunset photo…", "…in the tab"}},
		"without a pause":       {[]string{"paint this photo| of me", "paint this photo of me in| the other", "paint this photo of me in the other| tab and", "paint this photo of me in the other tab and| use yellow", "paint this photo of me in the other tab and use yellow/"}, false, []string{"paint this photo of me in the other…", "…tab and use yellow"}},
		"it is heard otherwise": {[]string{"can you paint this foe/", "can you paint this| photo in", paint + tab + "/"}, false, []string{paint + tab}},
		"it cannot be undone":   {[]string{"delete the old mails/", "delete the old mails| from", "delete the old mails from last week/"}, false, []string{"delete the old mails from last week"}},
		"for nobody here":       {[]string{"I am coming home/", "I am coming home| in", "I am coming home in| five", "I am coming home in five| minutes", "I am coming home in five minutes/"}, true, nil},
	} {
		s, weighed := newTeam(t, func(r *run) { r.writes("1", "Yes.") }), atomic.Int64{}
		a := starts(t, s, func(o *Options) {
			o.Meant = func(context.Context, string, bool) bool { weighed.Add(1); return !c.none }
		})
		a.hearing(c.hears...)
		s.until(t, name+": all of it is there", func() bool { return len(s.said) >= len(c.want) })
		time.Sleep(50 * time.Millisecond)
		equal(t, name+": they hear", s.heard(), c.want)
		if n := weighed.Load(); n > 2 {
			t.Errorf("%s: it was weighed %d times", name, n)
		}
	}
}

// What they say in one go is weighed, and goes out whole. Whoever works on it has each look at once: nobody
// is waited for.
//
//nolint:paralleltest // the key store is the process's
func TestALookOnAWholeSentenceIsAnsweredAtOnce(t *testing.T) {
	for _, weighed := range []bool{true, false} {
		s := newTeam(t, func(r *run) {
			_ = r.sees()
			_ = r.sees()
			r.writes("1", "It is painted.")
		})
		a := starts(t, s, func(o *Options) {
			if weighed {
				o.Meant = func(context.Context, string, bool) bool { return true }
			}
		})
		a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
		began := time.Now()
		a.hearing("draw myself| in", "draw myself in the paint shop/")
		a.until("it is answered", says("It is painted."))
		if took := time.Since(began); took > 6*time.Second { // the second look waits for something new
			t.Errorf("weighed %v: after %s", weighed, took)
		}
		equal(t, "they hear", s.heard(), []string{"draw myself in the paint shop"})
	}
}

// Where nothing is asked, what would be is still not done before they are through: they may be about to
// say "but only as a draft".
//
//nolint:paralleltest // the key store is the process's
func TestAYesByItselfWaitsUntilTheyAreDone(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, s, nil)
	if err := a.choices.setWay(WayFull, time.Now().Add(time.Hour), time.Now()); err != nil {
		t.Fatal(err)
	}
	over, got := make(chan struct{}), make(chan bool, 1)
	a.change(func() { a.talking = over })
	go func() {
		is, err := person{a.Shell, t.Context()}.Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send"}, nil)
		got <- is.Yes && err == nil
	}()
	select {
	case <-got:
		t.Fatal("it goes ahead while they still talk")
	case <-time.After(200 * time.Millisecond):
	}
	a.change(func() { a.talking = nil; close(over) })
	select {
	case yes := <-got:
		if !yes {
			t.Error("it does not go ahead once they are done")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it never goes ahead")
	}
}

// They take back half a sentence with a stop, or its end is not heard. Nobody goes on with the first words.
//
//nolint:paralleltest // the key store is the process's
func TestHalfASentenceIsNothingToGoBy(t *testing.T) {
	for name, last := range map[string]speech.Heard{
		"they stop it":           {Words: "open the report no stop", Sure: "open the report no stop", Done: true},
		"the rest was not heard": {Words: "open the report", Done: true, Failed: errors.New("the ear is gone")},
	} {
		s := newTeam(t, func(r *run) { _ = r.sees() })
		a := starts(t, s, nil)
		a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
		talks := &talk{s: a.Shell}
		talks.hears(t.Context(), speech.Heard{})
		talks.hears(t.Context(), speech.Heard{Words: "open the report", Sure: "open the report", Pause: true})
		s.until(t, "the first words are out", func() bool { return len(s.said) == 1 })
		talks.hears(t.Context(), last)
		// It may be asked twice, by the stop and as the words are given up. One that is over is as good.
		s.until(t, name+": it is asked to end", func() bool { return slices.Contains(s.stopped, "r1") })
		equal(t, name+": they hear", s.heard(), []string{"open the report…"})
	}
}

// They paused after it, and that was all. Whoever began on it and looks is not kept waiting for more.
//
//nolint:paralleltest // the key store is the process's
func TestThatWasAllOfIt(t *testing.T) {
	s := newTeam(t, func(r *run) {
		_ = r.sees()
		r.writes("1", "The report is open.")
	})
	a := starts(t, s, nil)
	a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
	began := time.Now()
	a.hearing("open the report/")
	a.until("it is answered", says("The report is open."))
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("after %s", took)
	}
	equal(t, "they hear", s.heard(), []string{"open the report…"})
}

// What begins as something to open may go on as anything.
//
//nolint:paralleltest // the key store is the process's
func TestHowAPauseIsTaken(t *testing.T) {
	for name, c := range map[string]struct {
		first, rest string
		want        []string
		stopped     bool
		on          bool // it hears them still
	}{
		"nothing to begin on":       {"tell Priya |300", "that Friday works |2000", []string{"tell Priya that Friday works"}, false, true},
		"nothing more":              {"open the mail |300", "|2000", []string{"open the mail…"}, false, true},
		"heard otherwise by then":   {"open the mail |300", "today |2000", []string{"open the mail…", "I said: open the mall today"}, false, true},
		"they stop it":              {"open the mail |300", "no stop |2000", []string{"open the mail…"}, true, true},
		"they stop, and that alone": {"no |120 stop |2000", "|100", nil, true, true},
		"they mute it":              {"open the mail |300", "mute |2000", []string{"open the mail…"}, false, false},
		"mute alone":                {"mute |2000", "", nil, false, false},
		"it is to sleep":            {"go to sleep |300", "|2000", nil, false, false}, // which begins as a place to go to
	} {
		works := make(chan struct{})
		s, m := newTeam(t, func(*run) { <-works }), &mic{}
		e := &otherwise{mic: m}
		a := starts(t, s, func(o *Options) { o.Microphone, o.Ear = m, e })
		a.does(Does{Do: DoHear, Yes: true})
		a.until("it hears them", func(now Shows) bool { return now.Voice.On })
		if name == "they stop, and that alone" { // there has to be something to stop
			a.does(Does{Do: DoSay, Text: "wait for me"})
			a.until("an agent is at work", func(now Shows) bool { return now.Busy })
		}
		m.says("|400 " + c.first)
		if len(c.want) > 0 && strings.HasSuffix(c.want[0], "…") {
			s.until(t, name+": the first words are there", func() bool { return len(s.said) == 1 })
		}
		e.now.Store(name == "heard otherwise by then")
		if c.rest != "" {
			m.says(c.rest)
		}
		a.until(name+": they are done", func(now Shows) bool { return !talks(now) })
		want := c.want
		if name == "they stop, and that alone" {
			want = []string{"wait for me"}
		}
		s.until(t, name+": all of it is there", func() bool { return len(s.said) >= len(want) })
		time.Sleep(50 * time.Millisecond)
		equal(t, name+": they hear", s.heard(), want)
		s.mu.Lock()
		if stopped := len(s.stopped) > 0; stopped != c.stopped {
			t.Errorf("%s: %q were asked to end, want that: %v", name, s.stopped, c.stopped)
		}
		s.mu.Unlock()
		if on := a.until("", func(Shows) bool { return true }).Voice.On; on != c.on {
			t.Errorf("%s: it hears them: %v, want %v", name, on, c.on)
		}
		close(works)
	}
}

// otherwise is an ear that makes something else of a word later on.
type otherwise struct {
	*mic
	now atomic.Bool
}

func (e *otherwise) Words(_ context.Context, sound []byte, _ speech.How) (words string, unsure bool, err error) {
	got := e.Hears(sound)
	if e.now.Load() {
		got = strings.ReplaceAll(got, "mail", "mall")
	}
	return got, false, nil
}

// A yes that it is not sure of sends nothing. They are asked once more, and told why. A no
// loses nothing.
//
//nolint:paralleltest // the key store is the process's
func TestAYesThatItMayHaveMisheard(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := hears(t, s, m)
	got := make(chan act.Answer, 1)
	asks := func() *Ask {
		go func() {
			is, _ := (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send"}, nil)
			got <- is
		}()
		return a.asked("Send “Friday”?")
	}
	last := asks()
	m.doubts.Store(true)
	for range 2 { // nor the second time
		time.Sleep(longEnough)
		m.says("yes |2000")
		now := a.until("they are asked again", func(now Shows) bool { return now.Ask != nil && now.Ask.ID != last.ID }).Ask
		if now.Small != "It may have heard you wrong. Say it once more." {
			t.Errorf("it says %q", now.Small)
		}
		last = now
	}
	m.doubts.Store(false)
	time.Sleep(longEnough)
	m.says("yes |2000")
	if is := <-got; !is.Yes {
		t.Errorf("then it is taken as %+v", is)
	}
	a.until("it is not asked any more", func(now Shows) bool { return now.Ask == nil })
	asks()
	m.doubts.Store(true)
	time.Sleep(longEnough)
	m.says("no |2000")
	if is := <-got; is.Yes || is.Said != "" {
		t.Errorf("a no is taken as %+v", is)
	}
	m.says("what is new |2000")
	s.until(t, "what is no answer goes out all the same", func() bool { return len(s.said) == 1 })
}

// "Okay" and "yeah" are said all day, to whoever is in the room or on the phone. Said aloud
// they are no yes to a question that is open: they are asked once more, and told what is one.
// Typed they are, as nobody types to somebody else here.
//
//nolint:paralleltest // the key store is the process's
func TestAYesToSomebodyElse(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := hears(t, s, m)
	got := make(chan act.Answer, 1)
	asks := func() *Ask {
		go func() {
			is, _ := (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send"}, nil)
			got <- is
		}()
		return a.asked("Send “Friday”?")
	}
	last := asks()
	for _, said := range []string{"okay", "yeah sure"} {
		time.Sleep(longEnough)
		m.says(said + " |2000")
		now := a.until("they are asked again", func(now Shows) bool { return now.Ask != nil && now.Ask.ID != last.ID }).Ask
		if now.Small != "Was that for this? Say “yes” then, or what the button says." {
			t.Errorf("after %q it says %q", said, now.Small)
		}
		last = now
	}
	time.Sleep(longEnough)
	m.says("yeah send it |2000")
	if is := <-got; !is.Yes {
		t.Errorf("then it is taken as %+v", is)
	}
	a.until("it is not asked any more", func(now Shows) bool { return now.Ask == nil })
	last = asks()
	a.does(Does{Do: DoSay, Text: "okay", Ask: last.ID, MS: 900})
	if is := <-got; !is.Yes {
		t.Errorf("typed it is taken as %+v", is)
	}
	go func() { // what this one says is said of anything
		is, _ := (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Press ⌘⌫ in Finder?", Yes: "Press ⌘⌫"}, nil)
		got <- is
	}()
	last = a.asked("Press ⌘⌫ in Finder?")
	time.Sleep(longEnough)
	m.says("okay |2000")
	if now := a.until("they are asked again", func(now Shows) bool { return now.Ask != nil && now.Ask.ID != last.ID }).Ask; now.Small != "Was that for this? Say “yes” then." {
		t.Errorf("it says %q", now.Small)
	}
	time.Sleep(longEnough)
	m.says("yes |2000")
	if is := <-got; !is.Yes {
		t.Errorf("then it is taken as %+v", is)
	}
	equal(t, "they hear", s.heard(), nil)
}

// The first words were not taken. Then all of it goes out, and nothing has gone wrong. Where
// that is not taken either, all of it is kept.
//
//nolint:paralleltest // the key store is the process's
func TestFirstWordsThatGotLost(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := hears(t, s, m)
	s.change(func() { s.refuses = "reply to Priya…" })
	m.says("reply to Priya |300")
	a.until("the first words are on show", says("reply to Priya…"))
	time.Sleep(100 * time.Millisecond)
	m.says("that Friday works |2000")
	s.until(t, "all of it is there", func() bool { return len(s.said) == 1 })
	time.Sleep(100 * time.Millisecond)
	equal(t, "they hear", s.heard(), []string{"reply to Priya that Friday works"})
	if now := a.until("they are done", func(now Shows) bool { return !talks(now) }); now.Kept != "" {
		t.Errorf("it says that %q reached nobody", now.Kept)
	}

	s.change(func() { s.refuses = "open the mail…" })
	m.says("open the mail |300")
	a.until("the first words are on show", says("open the mail…"))
	time.Sleep(100 * time.Millisecond)
	s.change(func() { s.refuses = "open the mail from Dana" })
	m.says("from Dana |2000")
	a.until("all of it is kept", func(now Shows) bool { return now.Kept == "open the mail from Dana" })

	for page, rest := range map[string]string{"page": "|2000", "chat": "stop |2000", "list": "mute |2000"} {
		first := "open the " + page + "…"
		s.change(func() { s.refuses = first })
		m.says("open the " + page + " |300")
		a.until("the first words are on show", says(first))
		m.says(rest)
		a.until("with nothing more to say to an agent the first words are kept: "+rest, func(now Shows) bool { return now.Kept == first })
		if a.does(Does{Do: DoHear, Yes: true}); page == "list" {
			a.until("it hears them again", func(now Shows) bool { return now.Voice.On })
			m.says("|400")
		}
	}
}

// The ear fails in the middle. Half of what they said is told to nobody.
//
//nolint:paralleltest // the key store is the process's
func TestAnEarThatIsLost(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := hears(t, s, m)
	m.says("tell Priya that")
	a.until("some of it is there", func(now Shows) bool { return now.Voice.Words != "" })
	m.fails.Store(true)
	m.says("Friday works |3000") // it may wait for more, after "that"
	now := a.until("they are told", says("Say it again."))
	if e := now.Talk[len(now.Talk)-1]; e.Title != "Not all of that was heard" || !strings.HasPrefix(e.Text, "It heard “") {
		t.Errorf("they are told %+v", e)
	}
	time.Sleep(50 * time.Millisecond)
	equal(t, "they hear", s.heard(), nil)
	if talks(now) || !now.Voice.On {
		t.Errorf("it is %+v", now.Voice)
	}
}

// It is told whom they can turn to and what stands in the window. With a question open it is
// told no button: that one's name is a yes.
//
//nolint:paralleltest // the key store is the process's
func TestWhatAnEarIsTold(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := starts(t, s, func(o *Options) { o.Microphone, o.Ear, o.Me = m, m, "Dr. Dana \u202eQ. Kim" })
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice != nil && now.Voice.On })
	m.says("|400") // it knows the room
	told := func(what string, is func(names []string) bool) {
		t.Helper()
		m.told.Store([]string(nil))
		var names []string
		for range 20 { // they are looked up while they talk
			m.says("one two three")
			if names, _ = m.told.Load().([]string); len(names) > 0 {
				break
			}
		}
		m.says("|2000")
		a.until("nobody talks, so nothing is told any more", func(now Shows) bool { return !talks(now) })
		if !is(names) {
			t.Errorf("%s: it is told %q", what, names)
		}
	}
	told("before they let agents use Mail", func(names []string) bool { return slices.Equal(names, []string{"Dr Dana Q Kim", "Max"}) })
	a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
	a.until("they do", func(now Shows) bool { return len(now.Apps) == 1 && now.Apps[0].May })
	told("then", func(names []string) bool {
		return slices.Equal(names, []string{"Dr Dana Q Kim", "Max", "Priya Nair, Friday, 10:12"})
	})
	go func() {
		_, _ = (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Reply"}, nil)
	}()
	a.asked("Send “Friday”?")
	told("with a question open", func(names []string) bool { return slices.Equal(names, []string{"Dr Dana Q Kim", "Max"}) })
}

// Nobody is asked anything in the middle of what they say: they would answer it without
// having read it.
//
//nolint:paralleltest // the key store is the process's
func TestNobodyIsAskedWhileTheyTalk(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := hears(t, s, m)
	m.says("this is about")
	a.until("they talk", talks)
	got := make(chan act.Answer, 1)
	go func() {
		is, _ := (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send"}, nil)
		got <- is
	}()
	ctx, quit := context.WithCancel(t.Context())
	gone := make(chan error, 1)
	go func() {
		_, err := (person{a.Shell, ctx}).Ask(ctx, act.Question{Text: "Delete it?", Yes: "Delete"}, nil)
		gone <- err
	}()
	time.Sleep(100 * time.Millisecond)
	if now := a.until("", func(Shows) bool { return true }); now.Ask != nil || !talks(now) {
		t.Errorf("they are asked %+v while they talk: %+v", now.Ask, now.Voice)
	}
	quit()
	select {
	case err := <-gone:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("it is over with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("a question that nobody wants any more waits still")
	}
	m.says("something else |2000")
	ask := a.asked("Send “Friday”?")
	a.does(Does{Do: DoAnswer, Ask: ask.ID, MS: 900})
	if is := <-got; is.Yes {
		t.Errorf("answered %+v", is)
	}
}

// They answer aloud what they are asked.
//
//nolint:paralleltest // the key store is the process's
func TestAnAnswerCanBeSaid(t *testing.T) {
	for name, c := range map[string]struct {
		after time.Duration // it is on show, until they begin
		says  string
		want  act.Answer
		again bool
	}{
		"yes":            {700 * time.Millisecond, "yes |2000", act.Answer{Yes: true}, false},
		"no":             {700 * time.Millisecond, "no |2000", act.Answer{}, false},
		"another wish":   {700 * time.Millisecond, "make it Saturday |2000", act.Answer{Said: "make it Saturday"}, false},
		"as it comes up": {0, "yes |2000", act.Answer{Yes: true}, true},
	} {
		s, m := newTeam(t, func(*run) {}), &mic{}
		a := hears(t, s, m)
		got := make(chan act.Answer, 1)
		go func() {
			is, _ := (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send"}, nil)
			got <- is
		}()
		first := a.asked("Send “Friday”?")
		time.Sleep(c.after)
		m.says(c.says)
		if c.again {
			a.until(name+": they are asked again", func(now Shows) bool { return now.Ask != nil && now.Ask.ID != first.ID })
			m.says(c.says)
		}
		select {
		case is := <-got:
			if is.Yes != c.want.Yes || is.Said != c.want.Said {
				t.Errorf("%s: it is taken as %+v, want %+v", name, is, c.want)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: nothing was answered", name)
		}
		equal(t, name+": agents hear", s.heard(), nil)
	}
}

// What they say to a question is an answer, whatever it begins like. Nobody begins on that.
//
//nolint:paralleltest // the key store is the process's
func TestAnAnswerIsNotBegunOn(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := hears(t, s, m)
	got := make(chan act.Answer, 1)
	go func() {
		is, _ := (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send"}, nil)
		got <- is
	}()
	a.asked("Send “Friday”?")
	time.Sleep(longEnough)
	m.says("open the mail |300")
	a.until("that much is heard", func(now Shows) bool { return now.Voice.Words == "open the mail" })
	time.Sleep(100 * time.Millisecond)
	m.says("first |2000")
	if is := <-got; is.Said != "open the mail first" {
		t.Errorf("it is taken as %+v", is)
	}
	equal(t, "agents hear", s.heard(), nil)
}

// Muted, the microphone is off. What they said right before that counts.
//
//nolint:paralleltest // the key store is the process's
func TestMutedIsOff(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := hears(t, s, m)
	m.says("reply that Friday works |120")
	a.until("they talk", talks)
	a.does(Does{Do: DoHear})
	a.until("it is muted", func(now Shows) bool { return !now.Voice.On })
	s.until(t, "what they said is there", func() bool { return len(s.said) == 1 })
	equal(t, "they hear", s.heard(), []string{"reply that Friday works"})
	if m.says("this is for nobody |2000") {
		t.Error("the microphone is on still")
	}
	a.does(Does{Do: DoHear}) // it is already
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them again", func(now Shows) bool { return now.Voice.On })
	a.does(Does{Do: DoHear, Yes: true})
	m.says("|400 this is not for")
	a.until("they talk", talks)
	a.does(Does{Do: DoHear})
	a.until("it is muted in the middle of a word", func(now Shows) bool { return !now.Voice.On && !talks(now) })
	time.Sleep(100 * time.Millisecond)
	if equal(t, "they hear", s.heard(), []string{"reply that Friday works"}); m.ons.Load() != 2 {
		t.Errorf("the microphone was on %d times, want twice", m.ons.Load())
	}
}

// Whoever signs the computer out is not listened to any more.
//
//nolint:paralleltest // the key store is the process's
func TestNobodyIsHeardOnceItIsSignedOut(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := hears(t, s, m)
	a.does(Does{Do: DoForget})
	now := a.until("it is signed out", func(now Shows) bool { return now.Linked == nil })
	if now.Voice == nil || now.Voice.On || m.says("this is for nobody |2000") {
		t.Errorf("it is %+v, and the microphone is on", now.Voice)
	}
	a.does(Does{Do: DoHear, Yes: true})
	a.until("they are told why it stays muted", says("Link this Mac to your team first."))
	if n := m.ons.Load(); n != 1 {
		t.Errorf("the microphone was on %d times, want once", n)
	}
}

// Whoever presses it again and again has it as they pressed it last.
//
//nolint:paralleltest // the key store is the process's
func TestTheLastPressCounts(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := hears(t, s, m)
	for i := range 9 { // it hears them: so the last one has it hear them
		a.does(Does{Do: DoHear, Yes: i%2 == 0})
	}
	time.Sleep(200 * time.Millisecond)
	if now := a.until("", func(Shows) bool { return true }); !now.Voice.On {
		t.Error("it is muted, and they pressed it to hear them")
	}
	m.says("|400 what is new |2000")
	s.until(t, "it hears them", func() bool { return len(s.said) == 1 })
	for i := range 20 { // muted from elsewhere, and they unmute it at once
		on := m.ons.Load()
		a.mu.Lock()
		a.mute()
		a.mu.Unlock()
		a.does(Does{Do: DoHear, Yes: true})
		for began := time.Now(); m.ons.Load() == on; time.Sleep(time.Millisecond) {
			if time.Since(began) > 5*time.Second {
				t.Fatalf("%d: nobody took what they pressed", i)
			}
		}
	}
}

// Where it cannot hear them they are told why, and what to do.
//
//nolint:paralleltest // the key store is the process's
func TestWhyItCannotHearThem(t *testing.T) {
	for name, c := range map[string]struct {
		m    *mic
		away bool
		want string
		does string
	}{
		"the system does not let it": {&mic{err: speech.ErrDeaf}, false, "It can’t hear you. The system does not let it use the microphone.", DoMic},
		"there is none":              {&mic{err: errors.New("no microphone\nis there")}, false, "It can’t hear you. no microphone is there", ""},
		"its ear is on its way":      {&mic{}, true, "It can’t hear you yet. What it hears with is not there yet. You can type meanwhile.", ""},
	} {
		c.m.away.Store(c.away)
		a := starts(t, newTeam(t, func(*run) {}), func(o *Options) { o.Microphone, o.Ear = c.m, c.m })
		a.does(Does{Do: DoHear, Yes: true})
		now := a.until(name, func(now Shows) bool { return len(now.Talk) > 0 })
		if e := now.Talk[0]; e.Title+". "+e.Text != c.want || e.Do != c.does || now.Voice.On || c.m.ons.Load() != 0 {
			t.Errorf("%s: they are told %+v, and it is %+v", name, e, now.Voice)
		}
		if now.Voice.Comes != c.away {
			t.Errorf("%s: it is %+v", name, now.Voice)
		}
		if c.away {
			c.m.away.Store(false)
			a.until("it is there", func(now Shows) bool { return !now.Voice.Comes })
		}
		if c.does == "" {
			continue
		}
		a.does(Does{Do: c.does})
		for began := time.Now(); c.m.shown.Load() == 0; time.Sleep(5 * time.Millisecond) {
			if time.Since(began) > 5*time.Second {
				t.Fatal("they are not shown where")
			}
		}
	}

	m := &mic{}
	a := hears(t, newTeam(t, func(*run) {}), m)
	m.mu.Lock()
	close(m.into) // it is pulled out
	m.mu.Unlock()
	if now := a.until("it is gone", says("The microphone is gone.")); now.Voice.On {
		t.Errorf("it is %+v", now.Voice)
	}
}

// The system asks them, and they take their time. They can think better of it.
//
//nolint:paralleltest // the key store is the process's
func TestTheyAreAskedForTheMicrophone(t *testing.T) {
	m := &mic{asks: make(chan struct{})}
	a := starts(t, newTeam(t, func(*run) {}), func(o *Options) { o.Microphone, o.Ear = m, m })
	a.does(Does{Do: DoHear, Yes: true})
	time.Sleep(50 * time.Millisecond)
	a.does(Does{Do: DoHear})
	time.Sleep(50 * time.Millisecond)
	if now := a.until("", func(Shows) bool { return true }); now.Voice.On || len(now.Talk) != 0 {
		t.Errorf("it is %+v, and shows %q", now.Voice, lines(now))
	}
	a.does(Does{Do: DoHear, Yes: true})
	time.Sleep(50 * time.Millisecond)
	close(m.asks)
	a.until("they said yes", func(now Shows) bool { return now.Voice.On })
}

// Nothing hears them where one of the two is missing, and nothing says that it does.
func TestNoVoiceWithoutAnEar(t *testing.T) {
	t.Parallel()
	for _, o := range []Options{{Microphone: &mic{}}, {Ear: &mic{}}, {}} {
		o.System, o.Hands, o.Show = &dana{}, desk(), func(Shows) {}
		s := New(o)
		if s.listens(t.Context()); s.now.Voice != nil {
			t.Errorf("with %+v it is %+v", o, s.now.Voice)
		}
	}
}

// What they say before their team was reached is kept, and all of it.
//
//nolint:paralleltest // the key store is the process's
func TestWhatTheySayToNobodyIsKept(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	s.change(func() { s.away = true })
	if err := keys.Save(keys.Link{Server: s.URL, Team: "Acme", Device: "Dana’s MacBook Air", Key: "oad_key"}); err != nil {
		t.Fatal(err)
	}
	a := starts(t, nil, func(o *Options) { o.Microphone, o.Ear = m, m })
	a.until("it is away", func(now Shows) bool { return now.Lost })
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice != nil && now.Voice.On })
	m.says("|400 reply to Priya |300 that Friday works |2000")
	a.until("it is kept", func(now Shows) bool { return now.Kept == "reply to Priya that Friday works" })
}

// longEnough is after how long a yes that they say counts for a question.
const longEnough = settles + heardIn + 100*time.Millisecond

// It may be a quarter of a second before it is known that they talk. A yes that they began before
// they can have read the question counts for nothing, also with that taken into account.
//
//nolint:paralleltest // the key store is the process's
func TestAYesThatIsJustTooSoon(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := hears(t, s, m)
	got := make(chan act.Answer, 1)
	go func() {
		is, _ := (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send"}, nil)
		got <- is
	}()
	last := a.asked("Send “Friday”?")
	time.Sleep(settles + 50*time.Millisecond)
	m.says("yes |2000")
	now := a.until("they are asked again", func(now Shows) bool { return now.Ask != nil && now.Ask.ID != last.ID }).Ask
	if !strings.HasPrefix(now.Small, "That came before you can have read this.") || len(got) != 0 {
		t.Errorf("it says %q, and %d answers are in", now.Small, len(got))
	}
	time.Sleep(longEnough)
	m.says("yes |2000")
	if is := <-got; !is.Yes {
		t.Errorf("then it is taken as %+v", is)
	}
}
