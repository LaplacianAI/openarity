package shell

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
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
	s.front = []string{"Dana Kym"}
	for heard, want := range map[string]string{
		" ask Prabakaran ":          "ask Prabhakaran",
		"Mute":                      "Mute",                      // which is done
		"I am Harinee Q Prabakaran": "I am Harini Q Prabhakaran", // each by itself, as "Q" is one letter
		"ask Reviwer and Minakshi":  "ask Reviewer and Meenakshi",
		"Scrol down":                "Scrol down",
		"":                          "",
	} {
		if got, _ := s.spells(heard); got != want {
			t.Errorf("%q becomes %q, want %q", heard, got, want)
		}
	}
	s.front = []string{"Minakshi Rao"}
	if got, _ := s.spells("ask Minakshi"); got != "ask Minakshi" {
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
		"mended in their first words": {[]string{"reply to Preeya Nair |300", "that friday works |2000"}, true, "reply to Priya Nair…"},
	} {
		t.Run(name, func(t *testing.T) {
			s, m := newTeam(t, func(r *run) {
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
