package shell

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
)

// knowing starts the app with a microphone, unmuted, where the smaller jobs may be given to somebody.
func knowing(t *testing.T, s *team, m *mic) *app {
	t.Helper()
	a := starts(t, s, func(o *Options) {
		o.Microphone, o.Ear = m, m
		o.Who = providers.New(providers.Own{Ear: m}, keys.Of)
	})
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice != nil && now.Voice.On })
	m.says("|400") // it knows the room
	return a
}

func called(all []Known) (names []string) {
	for _, k := range all {
		names = append(names, k.Name)
	}
	return names
}

// The list is what a wrong name is healed by, so it outlives this app, and another team is none of
// its business.
func TestTheNamesTheyKeep(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	c := loadChoices(folder)
	c.goFor("https://a.example.com Acme")
	for _, name := range []string{"Aruvi", "Meenakshi", "Tailscale"} {
		if err := c.knows(Known{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.knows(Known{Name: "meenakshi", Fixed: "2026-12-30"}); err != nil { // the same, written otherwise
		t.Fatal(err)
	}
	if err := c.cameUp("Ask aruvi’s team"); err != nil {
		t.Fatal(err)
	}
	c = loadChoices(folder)
	c.goFor("https://b.example.com Other")
	if got, want := called(c.names()), []string{"Aruvi", "meenakshi", "Tailscale"}; !slices.Equal(got, want) {
		t.Errorf("it has %q, want %q", got, want)
	}
	if err := c.forgets("Aruvi"); err != nil {
		t.Fatal(err)
	}
	if got, want := called(loadChoices(folder).names()), []string{"meenakshi", "Tailscale"}; !slices.Equal(got, want) {
		t.Errorf("then it has %q, want %q", got, want)
	}
}

// Whoever listens hears what it was told where nobody said it, so an answer is never among that.
func TestWhatIsNoNameHere(t *testing.T) {
	t.Parallel()
	s := New(Options{System: &dana{}, Show: func(Shows) {}, Folder: t.TempDir()})
	for name, why := range map[string]string{
		"yes": "answer", "scroll down": "answer", "Send": "answer", "stop": "answer", "go ahead": "answer", "4821 9377": "answer", "999": "answer", "12:30": "answer",
		strings.Repeat("a", letterMost+1): "too long", " .": "", "": "",
	} {
		if got := s.learns(name, false); !strings.Contains(got, why) || why == "" && got != "" {
			t.Errorf("%q is refused with %q, want %q in that", name, got, why)
		}
	}
	if got := s.choices.names(); len(got) != 0 {
		t.Errorf("it keeps %+v", got)
	}
	for i := range knownMost {
		if why := s.learns(fmt.Sprint("Name ", i), false); why != "" {
			t.Fatal(why)
		}
	}
	if why := s.learns("One more", false); !strings.Contains(why, "full") {
		t.Errorf("one more is refused with %q", why)
	}
	if why := s.learns("name 3", true); why != "" || s.choices.names()[0].Fixed == "" { // it is there already
		t.Errorf("one that it has is refused with %q, or not kept as put right: %+v", why, s.choices.names()[0])
	}
	if s.learns("Name 3", false); s.choices.names()[0].Fixed == "" {
		t.Error("it is not known any more that they put it right")
	}
}

// Some who listen take no more than so many, so what they need most comes first.
func TestWhoListensIsToldTheListInOrder(t *testing.T) {
	t.Parallel()
	s := New(Options{System: &dana{}, Show: func(Shows) {}, Folder: t.TempDir(), Me: "Dana Kim"})
	s.called = []string{"Max", "Dana Kim"}
	for i := range knownTold + 5 {
		s.learns(fmt.Sprint("Name ", i), false)
	}
	s.learns("Priya", false)
	s.learns("max", false) // an agent
	got := s.names(t.Context())
	if want := []string{"Dana Kim", "Max", "Priya", "Name 44"}; !slices.Equal(got[:4], want) || len(got) != 2+knownTold-1 {
		t.Errorf("it is told %d: %q, want %q first", len(got), got, want)
	}
	// What is a yes to the question is none of that.
	s.open = &asked{shown: []shown{{id: 1, q: act.Question{Yes: "Priya"}}}}
	if got = s.names(t.Context()); slices.Contains(got, "Priya") || !slices.Contains(got, "Name 44") {
		t.Errorf("with a button Priya it is told %q", got)
	}
}

func TestAnAddedNameIsOnShow(t *testing.T) {
	a := knowing(t, newTeam(t, func(*run) {}), &mic{})
	a.does(Does{Do: DoKnow, Text: " Priya.  Nair ", Yes: true})
	a.until("it is there", func(now Shows) bool {
		return now.Models != nil && slices.Equal(now.Models.Known, []Known{{Name: "Priya Nair"}})
	})
	a.does(Does{Do: DoKnow, Text: "yes", Yes: true})
	a.until("they are told why not", func(now Shows) bool {
		return strings.Contains(now.Models.Unknown, "answer") && len(now.Models.Known) == 1
	})
	a.does(Does{Do: DoKnow, Text: "Priya Nair"})
	a.until("it is gone, and the why too", func(now Shows) bool { return len(now.Models.Known) == 0 && now.Models.Unknown == "" })
}

// What was heard is on its way already as they see that it is wrong. So its agent is told, and what
// they put right is heard right from then on.
func TestWhatWasHeardWrongIsPutRight(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := knowing(t, s, m)
	for _, name := range []string{"Naxi", "Aruvi"} {
		a.does(Does{Do: DoKnow, Text: name, Yes: true})
	}
	m.says("ask me naxi whether the build is green |2000")
	line := func(now Shows) int {
		return slices.IndexFunc(now.Talk, func(e Entry) bool { return e.Kind == Said && e.Aloud })
	}
	now := a.until("it is on show as heard", func(now Shows) bool { return line(now) >= 0 && !talks(now) })
	s.until(t, "it goes out", func() bool { return len(s.said) == 1 })
	id, heard := strconv.Itoa(now.Talk[line(now)].ID), now.Talk[line(now)].Text
	if !strings.Contains(heard, "naxi") {
		t.Fatalf("it heard %q", heard)
	}
	if got := called(a.choices.names()); !slices.Equal(got, []string{"Naxi", "Aruvi"}) { // since it came up
		t.Errorf("it has %q", got)
	}
	a.does(Does{Do: DoRight, By: id, Text: heard})
	a.until("nothing in it is new", func(now Shows) bool { return now.Right != nil && now.Right.Of == id && len(now.Right.Names) == 0 })
	meant := "Ask Aruvi, Max or Confirm, Meenakshi and Bala, Chitra, Devi whether the build is green"
	a.does(Does{Do: DoRight, By: id, Text: meant})
	a.until("the names are offered", func(now Shows) bool {
		return now.Right != nil && slices.Equal(now.Right.Names, []string{"Meenakshi", "Bala", "Chitra"})
	})
	a.does(Does{Do: DoRight, By: id, Text: meant, Yes: true, Names: []string{"Meenakshi", "Somebody"}}) // and not Bala
	now = a.until("it is on show as they meant it", func(now Shows) bool {
		return now.Right == nil && slices.ContainsFunc(now.Talk, func(e Entry) bool { return e.Kind == Said && e.Text == meant && !e.Aloud })
	})
	if want := []Known{{Name: "Meenakshi", Fixed: time.Now().Format(time.DateOnly)}, {Name: "Naxi"}, {Name: "Aruvi"}}; !slices.Equal(now.Models.Known, want) {
		t.Errorf("it knows %+v, want %+v", now.Models.Known, want)
	}
	s.until(t, "its agent is told", func() bool { return len(s.said) == 2 })
	if got, want := s.heard()[1], "That was heard wrong: “ask me naxi whether the build is green”. I said: "+meant; got != want {
		t.Errorf("it is told %q, want %q", got, want)
	}
}

func TestPuttingALineRightOtherwise(t *testing.T) {
	for name, c := range map[string]struct {
		text string
		note bool // it did not go out, and is on show as that
		want []string
	}{
		"as it was heard":     {"open the bored", false, nil},
		"nothing":             {" ", false, nil},
		"what did not go out": {"open the board", true, []string{"open the board"}},
		"that, as it was":     {"open the bored", true, []string{"open the bored"}},
		"a line that is gone": {"open the board", false, []string{"open the board"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTeam(t, func(*run) {})
			a := hears(t, s, &mic{})
			id := 0
			a.change(func() {
				if id = a.enter(Entry{Kind: Said, Text: "open the bored", Aloud: true}); c.note {
					id = a.enter(Entry{Kind: Note, Text: "“open the bored” …", Do: DoSay, Of: "open the bored"})
				}
			})
			if name == "a line that is gone" {
				id = 999
			}
			a.does(Does{Do: DoRight, By: strconv.Itoa(id), Text: c.text, Yes: true})
			if c.want != nil {
				s.until(t, "it goes out", func() bool { return len(s.said) > 0 })
			} else {
				time.Sleep(150 * time.Millisecond)
			}
			if got := s.heard(); !slices.Equal(got, c.want) {
				t.Errorf("%q goes out, want %q", got, c.want)
			}
		})
	}
}

// A correction that is quick takes the line back all the same, and goes to no agent.
func TestAQuickCorrectionSendsNoCorrection(t *testing.T) {
	for _, text := range []string{"mute", "go back"} {
		t.Run(text, func(t *testing.T) {
			s := newTeam(t, func(*run) {})
			a := hears(t, s, &mic{})
			id := 0
			a.change(func() { id = a.enter(Entry{Kind: Said, Text: "open the bored", Aloud: true}) })
			a.does(Does{Do: DoRight, By: strconv.Itoa(id), Text: text, Yes: true})
			time.Sleep(150 * time.Millisecond)
			if got := s.heard(); len(got) != 0 {
				t.Errorf("%q goes out", got)
			}
		})
	}
}

// It takes back all the same what was heard: a question that came of it goes.
func TestAQuickCorrectionTakesBackTheQuestion(t *testing.T) {
	s, m := newTeam(t, func(r *run) {
		r.does(`press "Priya Nair"`, `press "Reply"`, `type "Message" "Friday works."`, `press "Send"`)
	}), &mic{}
	a := hears(t, s, m)
	a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
	a.until("agents may use Mail", func(now Shows) bool { return len(now.Apps) == 1 && now.Apps[0].May })
	m.says("tell priya that friday works |2000")
	a.asked("Friday works")
	now := a.until("nobody talks", func(now Shows) bool { return !talks(now) && now.Ask != nil })
	at := slices.IndexFunc(now.Talk, func(e Entry) bool { return e.Kind == Said })
	a.does(Does{Do: DoRight, By: strconv.Itoa(now.Talk[at].ID), Text: "go back", Yes: true})
	a.until("they are asked no more", func(now Shows) bool { return now.Ask == nil })
	if len(a.mail.Sent) != 0 {
		t.Errorf("it sent %+v", a.mail.Sent)
	}
}

// The window has its places, however many names they keep.
func TestTheWindowHasItsPlaces(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := hears(t, s, &mic{})
	a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
	a.until("agents may use Mail", func(now Shows) bool { return len(now.Apps) == 1 && now.Apps[0].May })
	for i := range knownTold {
		a.learns(fmt.Sprint("Name ", i), false)
	}
	got := a.names(t.Context())
	window := slices.IndexFunc(got, func(n string) bool { return strings.HasPrefix(n, "Priya Nair, ") })
	if window != namesMost-windowKept || len(got) != 1+knownTold+1 { // Max, the list, and the one name of the window: it leaves the rest their places
		t.Errorf("%d are told, and the window's is number %d: %q", len(got), window, got)
	}
	for i := range 40 {
		a.mail.Inbox = append(a.mail.Inbox, pretend.Letter{From: fmt.Sprint("From ", i), Subject: "Hello", At: "9:00"})
	}
	if got = a.names(t.Context()); len(got) != namesMost || strings.HasPrefix(got[namesMost-1], "Name ") {
		t.Errorf("with a full window %d are told: %q", len(got), got)
	}
}

// A name that they want remembered and that is not is told of, as the switch said it would be.
func TestANameThatIsNotRememberedIsSaid(t *testing.T) {
	for name, e := range map[string]Entry{
		"it went out": {Kind: Said, Text: "ask me naxi", Aloud: true},
		"it did not":  {Kind: Note, Text: "“ask me naxi” …", Do: DoSay, Of: "ask me naxi"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTeam(t, func(*run) {})
			a := hears(t, s, &mic{})
			for i := range knownMost {
				a.choices.Names = append(a.choices.Names, Known{Name: fmt.Sprint("Name ", i)})
			}
			id := 0
			a.change(func() { id = a.enter(e) })
			told := func(now Shows) bool {
				return slices.ContainsFunc(now.Talk, func(e Entry) bool { return e.Title == "Not remembered" && strings.Contains(e.Text, "full") })
			}
			a.does(Does{Do: DoRight, By: strconv.Itoa(id), Text: "ask Meenakshi", Yes: true, Names: []string{"Meenakshi"}})
			s.until(t, "it goes out all the same", func() bool { return len(s.said) == 1 })
			a.until("they are told, also once that is on show", func(now Shows) bool {
				return told(now) && slices.ContainsFunc(now.Talk, func(e Entry) bool { return e.Text == "ask Meenakshi" })
			})
			a.does(Does{Do: DoSay, Text: "hello"})
			a.until("that is over as they say something else", func(now Shows) bool {
				return !told(now) && slices.ContainsFunc(now.Talk, func(e Entry) bool { return e.Text == "hello" })
			})
		})
	}
}
