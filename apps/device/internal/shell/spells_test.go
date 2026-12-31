package shell

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

func mended(now Shows) *Entry {
	for _, e := range now.Talk {
		if e.Kind == Said && len(e.Mends) > 0 {
			return &e
		}
	}
	return nil
}

// What their agents are told is what is on show, and there it says what was heard: a name that was
// changed behind their back would be taken for what they said.
func TestANameIsWrittenAsTheyWriteIt(t *testing.T) {
	for name, c := range map[string]struct {
		says []string
		want []string // that their agents hear
		at   int
	}{
		"all at once":        {[]string{"ask Minakshi whether the build is green |2000"}, []string{"ask Meenakshi whether the build is green"}, 4},
		"the first words go": {[]string{"open Minakshi |300", "today |2000"}, []string{"open Meenakshi…", "…today"}, 5},
	} {
		t.Run(name, func(t *testing.T) {
			s, m := newTeam(t, func(*run) {}), &mic{}
			a := knowing(t, s, m)
			a.does(Does{Do: DoKnow, Text: "Meenakshi", Yes: true})
			a.until("it is on the list, and names are written so", func(now Shows) bool { return len(now.Models.Known) == 1 && now.Models.Spells })
			for i, part := range c.says {
				m.says(part)
				s.until(t, "it goes out", func() bool { return len(s.said) > i })
			}
			now := a.until("nobody talks", func(now Shows) bool { return !talks(now) && mended(now) != nil })
			if got, want := mended(now).Mends, []understand.Mend{{At: c.at, Name: "Meenakshi", Heard: "Minakshi"}}; !slices.Equal(got, want) {
				t.Errorf("it shows %+v, want %+v", got, want)
			}
			if got := s.heard(); !slices.Equal(got, c.want) {
				t.Errorf("they hear %q, want %q", got, c.want)
			}
			if got := a.choices.names()[0].Times; got != 1 {
				t.Errorf("that was %d times", got)
			}
			if a.does(Does{Do: DoKnow, Text: "Meenakshi", Yes: true}); a.choices.names()[0].Times != 1 {
				t.Error("it is not known any more how often, as they add it again")
			}
		})
	}
}

// Their own name, and those of their agents, are on no list.
func TestWhoseNamesAreWrittenSo(t *testing.T) {
	t.Parallel()
	s := New(Options{System: &dana{}, Show: func(Shows) {}, Folder: t.TempDir(), Me: "Harini Q. Prabhakaran"})
	s.called = []string{"Reviewer", "Muute"}
	s.learns("Meenakshi", false)
	s.apps = []string{"Minakshee"}
	for heard, want := range map[string]string{
		" ask Prabakaran ":          "ask Prabhakaran",
		"Mute":                      "Mute",                      // which is done
		"I am Harinee Q Prabakaran": "I am Harini Q Prabhakaran", // each by itself, as "Q" is one letter
		"ask Reviwer and Minakshi":  "ask Reviewer and Meenakshi",
		"Scrol down":                "Scrol down",
		"":                          "",
	} {
		if got, _ := s.spells(heard, "12 row “Dana Kym”"); got != want {
			t.Errorf("%q becomes %q, want %q", heard, got, want)
		}
	}
	if got, _ := s.spells("open Minakshee", ""); got != "open Minakshee" {
		t.Errorf("an app becomes %q", got)
	}
	if got, _ := s.spells("ask Minakshi", "Minakshi Rao, Lunch?"); got != "ask Minakshi" {
		t.Errorf("one in the window becomes %q", got)
	}
}

func TestNamesAreLeftAsHeard(t *testing.T) {
	s, m, folder := newTeam(t, func(*run) {}), &mic{}, t.TempDir()
	a := starts(t, s, func(o *Options) {
		o.Microphone, o.Ear, o.Folder = m, m, folder
		o.Who = providers.New(providers.Own{Ear: m}, keys.Of)
	})
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice != nil && now.Voice.On })
	m.says("|400")
	a.does(Does{Do: DoKnow, Text: "Meenakshi", Yes: true})
	a.does(Does{Do: DoSpell})
	a.until("it is switched off", func(now Shows) bool { return !now.Models.Spells })
	m.says("ask Minakshi whether the build is green |2000")
	s.until(t, "it goes out", func() bool { return len(s.said) == 1 })
	if got, want := s.heard()[0], "ask Minakshi whether the build is green"; got != want {
		t.Errorf("they hear %q, want %q", got, want)
	}
	if !loadChoices(folder).asHeard() {
		t.Error("that is not kept")
	}
	a.does(Does{Do: DoSpell, Yes: true})
	a.until("it is on again", func(now Shows) bool { return now.Models.Spells })
}

// Whoever stands in the window in front is who they mean, and is left as heard.
func TestANameInTheWindowInFrontStays(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	a := hears(t, s, m)
	a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
	a.does(Does{Do: DoKnow, Text: "Preeya Nair", Yes: true})
	a.until("agents may use Mail", func(now Shows) bool { return len(now.Apps) == 1 && now.Apps[0].May })
	m.says("ask Priya Nair whether friday works |2000")
	s.until(t, "it goes out", func() bool { return len(s.said) == 1 })
	if got, want := s.heard()[0], "ask Priya Nair whether friday works"; got != want {
		t.Errorf("they hear %q, want %q", got, want)
	}
}

// sure takes whatever it is asked for what they said.
type sure struct{}

func (sure) Ask(_ context.Context, _ understand.Facts, q understand.Question) (map[string]float64, error) {
	all := map[string]float64{}
	for _, a := range q.Answers {
		all[a.Name] = 1
	}
	return all, nil
}

// It may have been somebody else whom they named. So nothing goes to a name that was not heard
// without a question, also where they are asked for little; and an answer to it stays as it is.
func TestAMendedNameGivesNoLeave(t *testing.T) {
	for name, c := range map[string]struct {
		says  []string
		asks  bool
		hears string // its agent, first
	}{
		"as it was heard":             {[]string{"tell Priya Nair that friday works |2000"}, false, ""},
		"mended":                      {[]string{"tell Preeya Nair that friday works |2000"}, true, "tell Priya Nair that friday works"},
		"mended in the rest":          {[]string{"open the mail |300", "and tell Preeya Nair that friday works |2000"}, true, "open the mail…"},
		"mended in their first words": {[]string{"reply to Preeya Nair |300", "that friday works |2000"}, true, "reply to Priya Nair…"},
	} {
		t.Run(name, func(t *testing.T) {
			s, m := newTeam(t, func(r *run) {
				if name == "mended in the rest" && !strings.Contains(r.asked, "tell") {
					return
				}
				r.does(`press "Priya Nair"`, `press "Reply"`, `type "Message" "Friday works."`, `press "Send"`)
			}), &mic{}
			a := starts(t, s, func(o *Options) { o.Microphone, o.Ear, o.Told = m, m, understand.Told{Model: sure{}}.Is })
			a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
			a.does(Does{Do: DoAsks, Text: string(WayAuto)})
			a.does(Does{Do: DoKnow, Text: "Priya Nair", Yes: true})
			a.does(Does{Do: DoKnow, Text: "Friday", Yes: true})
			a.does(Does{Do: DoHear, Yes: true})
			a.until("it hears them", func(now Shows) bool {
				return now.Voice != nil && now.Voice.On && len(now.Apps) == 1 && now.Asks.Way == WayAuto
			})
			m.says("|400")
			for i, part := range c.says {
				m.says(part)
				s.until(t, "it goes out", func() bool { return len(s.said) > i })
			}
			if !c.asks {
				a.until("it is sent", func(now Shows) bool {
					if now.Ask != nil {
						t.Error("they are asked")
					}
					return slices.ContainsFunc(now.Talk, func(e Entry) bool { return e.Kind == Step && strings.HasPrefix(e.Text, "Pressed “Send”") })
				})
				return
			}
			a.asked("Friday works")
			if got := s.heard()[0]; got != c.hears {
				t.Errorf("its agent hears %q", got)
			}
			m.says("say it to Preeya Nair instead |2000")
			s.until(t, "they say more", func() bool { return len(s.said) == len(c.says)+1 })
			if got := s.heard()[len(c.says)]; got != "say it to Preeya Nair instead" {
				t.Errorf("as they are asked it hears %q", got)
			}
		})
	}
}

// It is on show with what was heard, and to send it all the same, to have it said again, or to put
// another word in it right is no word about whom they meant.
func TestAMendedNameGivesNoLeaveLaterEither(t *testing.T) {
	line := "tell Preeya Nair that friday works"
	reads := "tell Priya Nair that friday works"
	at := func(now Shows, is func(e Entry) bool) *Entry {
		if i := slices.IndexFunc(now.Talk, is); i >= 0 {
			return &now.Talk[i]
		}
		return nil
	}
	unsent := func(e Entry) bool { return e.Do == DoSay && len(e.Mends) == 1 }
	for name, c := range map[string]struct {
		meant bool // for an agent, as far as it can tell
		lost  bool // the first time it goes out
		does  func(a *app)
		hears string
	}{
		"they send it all the same": {false, false, func(a *app) {
			now := a.until("it is not sent, and says what was heard", func(now Shows) bool { return at(now, unsent) != nil })
			a.does(Does{Do: DoSay, Text: at(now, unsent).Of})
		}, reads},
		"they write on it, and send it": {false, false, func(a *app) {
			now := a.until("it is not sent", func(now Shows) bool { return at(now, unsent) != nil })
			a.does(Does{Do: DoRight, By: strconv.Itoa(at(now, unsent).ID), Text: "please " + reads, Yes: true})
		}, "please " + reads},
		"it is said again": {true, true, func(a *app) {
			a.until("it reached nobody", func(now Shows) bool { return now.Kept == reads })
			a.does(Does{Do: DoAgain})
		}, reads},
		"they put another word right": {true, false, func(a *app) {
			said := func(e Entry) bool { return e.Kind == Said && e.Text == reads }
			now := a.until("it is on show", func(now Shows) bool { return at(now, said) != nil && !talks(now) })
			a.does(Does{Do: DoRight, By: strconv.Itoa(at(now, said).ID), Text: "tell Priya Nair that Friday works", Yes: true})
		}, "That was heard wrong: “" + reads + "”. I said: tell Priya Nair that Friday works"},
	} {
		t.Run(name, func(t *testing.T) {
			s, m := newTeam(t, func(r *run) {
				if name == "they put another word right" && !strings.HasPrefix(r.asked, "That was") {
					return
				}
				r.does(`press "Priya Nair"`, `press "Reply"`, `type "Message" "Friday works."`, `press "Send"`)
			}), &mic{}
			if c.lost {
				s.change(func() { s.refuses = reads })
			}
			a := starts(t, s, func(o *Options) {
				o.Microphone, o.Ear, o.Told = m, m, understand.Told{Model: sure{}}.Is
				o.Meant = func(context.Context, string, bool) bool { return c.meant }
			})
			a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
			a.does(Does{Do: DoAsks, Text: string(WayAuto)})
			a.does(Does{Do: DoKnow, Text: "Priya Nair", Yes: true})
			a.does(Does{Do: DoHear, Yes: true})
			a.until("it hears them", func(now Shows) bool {
				return now.Voice != nil && now.Voice.On && len(now.Apps) == 1 && now.Asks.Way == WayAuto
			})
			m.says("|400")
			m.says(line + " |2000")
			if c.lost {
				a.until("it reached nobody", func(now Shows) bool { return now.Kept == reads })
				s.change(func() { s.refuses = "" })
			}
			c.does(a)
			a.asked("Friday works")
			if all := s.heard(); !slices.Contains(all, c.hears) {
				t.Errorf("its agent hears %q, want %q", all, c.hears)
			}
		})
	}
}

// Where the window takes long to be read nobody knows whether the name stands there: it stays as heard,
// and nobody waits for long. A line with no name in it does not wait at all.
func TestANameStaysWhereTheWindowIsNotRead(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := hears(t, s, &mic{})
	a.does(Does{Do: DoKnow, Text: "Meenakshi", Yes: true})
	a.until("it is on the list", func(Shows) bool { return len(a.choices.names()) == 1 })
	slow := &talk{s: a.Shell, d: Does{ready: &session.Ready{}}}
	began := time.Now()
	if got, mends := slow.spells("open the board", true); got != "open the board" || mends != nil || time.Since(began) > frontIn/2 {
		t.Errorf("after %s it is %q", time.Since(began), got)
	}
	if got, mends := slow.spells("ask Minakshi", true); got != "ask Minakshi" || mends != nil || time.Since(began) < frontIn || time.Since(began) > 5*frontIn {
		t.Errorf("after %s it is %q with %+v", time.Since(began), got, mends)
	}
	began = time.Now()
	if got, _ := slow.spells("ask Minakshi today", true); got != "ask Minakshi today" || time.Since(began) > frontIn/2 {
		t.Errorf("after %s more it is %q: that was settled", time.Since(began), got)
	}
	if got, _ := (&talk{s: a.Shell}).spells("ask Minakshi", true); got != "ask Meenakshi" {
		t.Errorf("with no window it is %q", got)
	}
}
