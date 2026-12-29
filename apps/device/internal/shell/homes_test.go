package shell

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// begins is where something begins, by a word in it.
func begins(_ context.Context, said string, _ []string) understand.Place {
	for word, is := range map[string]understand.Place{"mail": understand.Mail, "free on": understand.Calendar, "news on": understand.Chat, "shoes": understand.Web, "folder": understand.Files} {
		if strings.Contains(said, word) {
			return is
		}
	}
	return understand.Nowhere
}

// An agent opens their mail the first time. From then on it opens by itself as they ask for it,
// before the agent has their words, and is on show as this Mac's doing.
//
//nolint:paralleltest // the key store is the process's
func TestTheirMailOpensByItselfTheSecondTime(t *testing.T) {
	folder := t.TempDir()
	s := newTeam(t, func(r *run) {
		if r.asked == "check my mail" {
			r.does(`press "Priya Nair"`)
			r.sees()
		}
		r.writes("a", "Two new ones.")
	})
	desk := &pretend.Program{App: act.App{Name: "Desk"}}
	var on *pretend.Computer
	a := starts(t, s, func(o *Options) { o.Begins, o.Folder = begins, folder })
	a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
	a.does(Does{Do: DoSay, Text: "check my mail"})
	a.until("the first is answered", func(now Shows) bool { return !now.Busy && says("Two new ones.")(now) })
	if h, is := a.choices.home(understand.Mail); !is || h != (act.Home{App: "Mail"}) {
		t.Fatalf("their mail is kept as %+v, %v", h, is)
	}
	if b, err := os.ReadFile(filepath.Join(folder, "choices.json")); err != nil || !strings.Contains(string(b), `"homes"`) {
		t.Errorf("it is not in the file: %s, %v", b, err)
	}

	mail := pretend.NewMail(pretend.Letter{From: "Priya Nair", Subject: "Friday", At: "10:12", Text: "Hello"})
	on = pretend.New(desk, &mail.Program)
	b := starts(t, s, func(o *Options) { o.Begins, o.Folder, o.Hands = begins, folder, on })
	b.does(Does{Do: DoSay, Text: "is there any mail"})
	now := b.until("the second is answered", func(now Shows) bool { return !now.Busy && says("Two new ones.")(now) })
	equal(t, "it shows", lines(now), []string{"said is there any mail", "step This Mac: Opened Mail", "agent Max: Two new ones."})
	if got := on.Did(); !slices.Equal(got, []string{"launch Mail"}) {
		t.Errorf("it did %q", got)
	}
	last := s.said[len(s.said)-1]
	if last.Computer == nil || !strings.HasPrefix(last.Computer.Screen, "(This computer has just opened their mail.") || !strings.Contains(last.Computer.Screen, "Priya Nair") {
		t.Errorf("its agent is shown %+v", last.Computer)
	}
}

// Where something of theirs is: as it is kept, or with the one that they name. What nobody knows
// opens nothing.
func TestWhereTheirThingsAre(t *testing.T) {
	t.Parallel()
	gmail := act.Home{App: "Chrome", Address: "https://mail.google.com", Called: "Gmail"}
	program := func(name string) *pretend.Program { return &pretend.Program{App: act.App{Name: name}} }
	for _, c := range []struct {
		said   string
		kept   map[understand.Place]act.Home
		want   act.Home
		called string
	}{
		{"check my mail", map[understand.Place]act.Home{understand.Mail: gmail}, gmail, "mail"},
		{"check my mail in Gmail", map[understand.Place]act.Home{understand.Mail: gmail}, gmail, "mail"},
		{"check my mail in Outlook", map[understand.Place]act.Home{understand.Mail: gmail}, act.Home{Address: "https://outlook.live.com", Called: "Outlook"}, "Outlook"},
		{"check my mail", nil, act.Home{}, ""},
		{"check my Gmail mail", nil, act.Home{Address: "https://mail.google.com", Called: "Gmail"}, "Gmail"},
		{"am I free on Friday", map[understand.Place]act.Home{understand.Mail: gmail}, act.Home{}, ""},
		{"am I free on Friday", map[understand.Place]act.Home{understand.Calendar: {App: "Calendar"}}, act.Home{App: "Calendar"}, "calendar"},
		{"any news on Slack", map[understand.Place]act.Home{understand.Chat: {App: "WhatsApp"}}, act.Home{App: "Slack"}, "Slack"},
		{"any news on Discord", nil, act.Home{Address: "https://discord.com", Called: "Discord"}, "Discord"},
		{"search for red shoes & socks", nil, act.Home{Address: "https://www.google.com/search?q=red+shoes+%26+socks"}, "search"},
		{"I want new shoes", nil, act.Home{}, ""},
		{"make a folder", nil, act.Home{}, ""},
		{"tell me a joke", map[understand.Place]act.Home{understand.Mail: gmail}, act.Home{}, ""},
	} {
		s := New(Options{System: &dana{}, Hands: pretend.New(program("Desk"), program("Slack")), Begins: begins, Show: func(Shows) {}})
		for of, h := range c.kept {
			if err := s.choices.setHome(of, h); err != nil {
				t.Fatal(err)
			}
		}
		got, called, is := homes{s}.For(t.Context(), c.said)
		if got != c.want || is && called != c.called || is != (c.called != "") {
			t.Errorf("%q with %v is at %+v, %q, %v; want %+v, %q", c.said, c.kept, got, called, is, c.want, c.called)
		}
	}
}

// What an agent opens is kept the first time, and not what this computer did itself, nor a site
// that is nobody's mail. What they have there already stays.
func TestAHomeIsLearnedOnce(t *testing.T) {
	t.Parallel()
	s := New(Options{System: &dana{}, Hands: desk(), Begins: begins, Show: func(Shows) {}})
	kept := func(of understand.Place) act.Home { h, _ := s.choices.home(of); return h }
	for _, st := range []session.Step{{App: "Chrome", Site: "news.example"}, {App: "Mail", Own: true}, {App: "Chrome"}} {
		if s.learnsHome(st); len(s.choices.Homes) != 0 {
			t.Errorf("%+v is kept as %+v", st, s.choices.Homes)
		}
	}
	s.learnsHome(session.Step{App: "Chrome", Site: "mail.google.com"})
	s.learnsHome(session.Step{App: "Mail"})
	s.learnsHome(session.Step{App: "Slack"})
	if got := kept(understand.Mail); got != (act.Home{App: "Chrome", Address: "https://mail.google.com", Called: "Gmail"}) {
		t.Errorf("their mail is %+v", got)
	}
	if got := kept(understand.Chat); got != (act.Home{App: "Slack"}) {
		t.Errorf("their chat is %+v", got)
	}
	off := New(Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}})
	if off.learnsHome(session.Step{App: "Mail"}); len(off.choices.Homes) != 0 {
		t.Error("it is kept though nothing opens by it")
	}
}
