package understand

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

func did(do steps.Verb, k screen.Kind, name string) act.Went {
	return act.Went{Do: do, Kind: k, Names: []string{name}}
}

var (
	dana    = did(steps.Press, screen.Row, "Dana Kim, Lunch?, 11:10")
	reply   = did(steps.Press, screen.Button, "Reply")
	compose = did(steps.Press, screen.Button, "Compose")
	linear  = did(steps.Web, "", "linear.app")
)

// names is what a way goes by.
func names(way []act.Went) string {
	var out []string
	for _, w := range way {
		out = append(out, strings.Join(w.Names, " or "))
	}
	return strings.Join(out, "; ")
}

// Something said is known again by how it begins, up to the last word that a press
// went by, with any name for the one in it. What they went on with may be anything, but
// has to be there where it was.
func TestAskedTheSameAgain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		said string
		went []act.Went
		kept string            // of what they said; "" is that it is not known the next time
		then map[string]string // what they say then, and what is gone by; "" is nothing
	}{
		{"Reply to Dana that Friday works for me", []act.Went{dana, reply}, "reply to * that …", map[string]string{
			"reply to Priya that Monday is fine": "priya; Reply", "Reply to Priya Nair that it's late": "priya nair; Reply",
			"reply to Priya": "", "reply to Priya that": "", "reply to Priya and archive it": "",
			"reply to the team that Friday works": "", "answer Priya that Friday works": "", "reply that Friday works": "",
		}},
		{"Reply to Dana", []act.Went{dana, reply}, "reply to *", map[string]string{
			"reply to Priya": "priya; Reply", "Reply to Priya, please": "", "reply to Priya that Monday is fine": "",
		}},
		{"tell Dana the build is broken", []act.Went{dana}, "tell * …", map[string]string{
			"tell Priya it works again":              "priya it works or priya", // nothing is called the first "tell Priya Nair hello there": "priya nair hello or priya nair or priya",
			"tell Priya in the design channel hello": "", "tell Priya that it works": "", "tell me more": "", "tell Priya": "",
		}},
		{"What does Dana want?", []act.Went{dana}, "what does * …", map[string]string{
			"what does Priya say about the contract": "priya", "what does the contract say": "",
		}},
		{"Open Dana's mail", []act.Went{dana}, "open * 's mail", map[string]string{
			"open Priya's mail": "priya", "open Priya's calendar": "", "open Priya": "", "open the mail": "",
		}},
		{"Open Dana", []act.Went{dana}, "open *", map[string]string{"open Priya": "priya", "open Priya's calendar": "priya's calendar", "open Priya's": ""}},
		{"Reply that it works", []act.Went{reply}, "reply that …", map[string]string{
			"reply that Monday works": "Reply", "reply to Priya that Monday works": "", "reply all that Monday works": "",
		}},
		{"answer this", []act.Went{reply}, "answer this", map[string]string{"answer this": "Reply", "answer this one": "", "answer that": ""}},
		{"open Linear", []act.Went{linear}, "open linear", map[string]string{"Open Linear!": "linear.app", "open Slack": ""}},
		{"go to Dana's notes", []act.Went{did(steps.Press, screen.Link, "Dana's notes")}, "go to *", map[string]string{"go to Priya's notes": "priya's notes", "go to Priya": "priya"}},
		// Nothing to go by the next time, or it might be another thing.
		{"Reply to Dana that Friday works", []act.Went{reply}, "", nil}, // her mail was open, and who knows what is then
		{"reply all, it works", []act.Went{reply}, "", nil},
		{"answer Dana", []act.Went{reply}, "", nil},
		{"write Dana about the budget", []act.Went{compose}, "", nil},
		{"open Dana's mail from Friday", []act.Went{dana}, "", nil},
		{"open the second mail", []act.Went{dana}, "", nil},
		{"open the one about lunch", []act.Went{dana}, "", nil}, // it does not begin with that
		{"Dana", []act.Went{dana}, "", nil},
		{"Reply to Dana", nil, "", nil},
		{"Reply to Dana", []act.Went{compose, compose, compose, dana, reply}, "", nil},
		{"Reply to Dana about Priya", []act.Went{dana, did(steps.Press, screen.Link, "Priya Nair"), reply}, "", nil},
		// A mail that nothing they said names is where it ends: another stands there then.
		{"reply that it works", []act.Went{reply, dana, compose}, "reply that …", map[string]string{"reply that Monday works": "Reply"}},
	} {
		w, err := OpenWays("")
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Keep("Mail", c.said, c.went); err != nil {
			t.Fatal(err)
		}
		kept := ""
		for _, k := range w.all {
			if kept = k.Said; k.More {
				kept += " …"
			}
		}
		if kept != c.kept {
			t.Errorf("%q: %q is kept, want %q", c.said, kept, c.kept)
		}
		for said, want := range c.then {
			if got := names(w.Way("Mail", said)); got != want {
				t.Errorf("after %q, %q goes by %q, want %q", c.said, said, got, want)
			}
		}
	}
}

// It is known in the app they said it in. An app or a site comes up from anywhere.
func TestAWayIsOfItsApp(t *testing.T) {
	t.Parallel()
	w, _ := OpenWays("")
	_ = w.Keep("Mail", "reply to Dana", []act.Went{dana, reply})
	_ = w.Keep("Mail", "open Linear", []act.Went{linear, did(steps.Press, screen.Link, "Inbox")})
	for said, want := range map[string]string{"reply to Dana": "", "open Linear": "linear.app"} {
		if got := names(w.Way("Slack", said)); got != want {
			t.Errorf("in another app %q goes by %q, want %q", said, got, want)
		}
	}
}

// Of several that fit, the one that says most is meant.
func TestTheNearestWayIsGone(t *testing.T) {
	t.Parallel()
	w, _ := OpenWays("")
	_ = w.Keep("Mail", "open Settings", []act.Went{did(steps.Press, screen.Button, "Settings"), did(steps.Press, screen.Button, "General")})
	_ = w.Keep("Mail", "open Dana", []act.Went{dana})
	for said, want := range map[string]string{"open settings": "Settings; General", "open Priya": "priya"} {
		if got := names(w.Way("Mail", said)); got != want {
			t.Errorf("%q goes by %q, want %q", said, got, want)
		}
	}
	// How it went the last time counts, and what is forgotten is that one alone.
	_ = w.Keep("Mail", "open Kim", []act.Went{did(steps.Open, screen.Row, "Kim Lee, One")})
	if got := w.Way("Mail", "open Priya"); len(w.all) != 2 || len(got) != 1 || got[0].Do != steps.Open {
		t.Errorf("%d are kept, and it goes by %+v; want the newer in place of the older", len(w.all), got)
	}
	_ = w.Keep("Mail", "open settings", nil)
	if w.Way("Mail", "open Priya") == nil || names(w.Way("Mail", "open settings")) != "settings" {
		t.Errorf("%+v is left, want the other", w.all)
	}
	if err := w.Forget(); err != nil || w.Way("Mail", "open Priya") != nil {
		t.Errorf("%v, %+v is left, want nothing", err, w.all)
	}
}

// They outlive the program in a file that only this person may read, and that says
// neither whom they wrote to nor what.
func TestWaysAreKeptInAFile(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "ways.json")
	w, err := OpenWays(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Keep("Mail", "Reply to Dana that the merger is off", []act.Went{dana, reply}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"dana", "lunch", "merger"} {
		if strings.Contains(strings.ToLower(string(b)), private) {
			t.Errorf("the file says %q: %s", private, b)
		}
	}
	if at, err := os.Stat(file); err != nil || at.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v: want it for its person alone", at.Mode(), err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(file), ".*")); len(left) > 0 {
		t.Errorf("%q is left over", left)
	}
	again, err := OpenWays(file)
	if err != nil || names(again.Way("Mail", "reply to Priya that Monday is off")) != "priya; Reply" {
		t.Errorf("%v, %+v; want it known by the next program", err, again)
	}
	// Two months later it is known no more, and with the next one it is gone.
	again.all[0].Last = time.Now().Add(-keptFor - time.Hour)
	if got := again.Way("Mail", "reply to Priya that Monday is off"); got != nil {
		t.Errorf("after two months: %+v", got)
	}
	if err := again.Keep("Mail", "open Linear", []act.Went{linear}); err != nil || len(again.all) != 1 {
		t.Errorf("%v, %+v; want the old one gone", err, again.all)
	}
	// One that makes no sense is begun anew. One that cannot be read is not.
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if w, err := OpenWays(file); err != nil || len(w.all) != 0 {
		t.Errorf("%+v, %v; want none", w, err)
	}
	if _, err := OpenWays(t.TempDir()); err == nil {
		t.Error("a folder is no file, want an error")
	}
	// What cannot be put in its place leaves nothing behind.
	taken := filepath.Join(t.TempDir(), "ways.json")
	other, _ := OpenWays(taken)
	if err := os.MkdirAll(filepath.Join(taken, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := other.Keep("Mail", "reply to Dana", []act.Went{dana, reply}); err == nil {
		t.Error("it was put over a folder")
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(taken), ".*")); len(left) > 0 {
		t.Errorf("%q is left over", left)
	}
	gone, _ := OpenWays(filepath.Join(t.TempDir(), "no folder", "ways.json"))
	if err := gone.Keep("Mail", "reply to Dana", []act.Went{dana, reply}); err == nil || gone.Way("Mail", "reply to Priya") == nil {
		t.Errorf("%v; want an error, and it known until the program ends", err)
	}
}

func TestTheOldestWaysGoFirst(t *testing.T) {
	t.Parallel()
	w, _ := OpenWays("")
	for i := range waysMost + 1 {
		if err := w.Keep(strings.Repeat("a", i+1), "reply to Dana", []act.Went{dana, reply}); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.all) != waysMost || w.all[0].App != "aa" {
		t.Errorf("%d are kept, the first of %q; want the last %d", len(w.all), w.all[0].App, waysMost)
	}
}

// With the window switched off nothing goes ahead, and with no ways there is none.
func TestTheMindHasTheWays(t *testing.T) {
	t.Parallel()
	w, _ := OpenWays("")
	on, off, none := Mind{Ways: w}, Mind{Window: Window{Off: true}, Ways: w}, Mind{}
	off.Keep("Mail", "reply to Dana", []act.Went{dana, reply})
	none.Keep("Mail", "reply to Dana", []act.Went{dana, reply})
	for name, c := range map[string]struct {
		mind Mind
		want string
	}{"on": {on, "priya; Reply"}, "off": {off, ""}, "none": {none, ""}} {
		if got := names(c.mind.Way("Mail", "reply to Priya")); got != c.want {
			t.Errorf("%s: it goes by %q, want %q", name, got, c.want)
		}
	}
}

// What the file holds is read as it is, also where someone wrote in it.
func TestAWayOfNothing(t *testing.T) {
	t.Parallel()
	w := &Ways{}
	if err := json.Unmarshal([]byte(`[{"app":"Mail","said":"","went":null,"last":"2100-01-01T00:00:00Z"},{"app":"Mail","said":"* *","went":[{"do":"press"}],"last":"2100-01-01T00:00:00Z"}]`), &w.all); err != nil {
		t.Fatal(err)
	}
	for _, said := range []string{"", "!", "a", "reply to Dana", "* *"} {
		if got := w.Way("Mail", said); slices.ContainsFunc(got, func(g act.Went) bool { return len(g.Names) > 0 }) {
			t.Errorf("%q goes by %+v", said, got)
		}
	}
}
