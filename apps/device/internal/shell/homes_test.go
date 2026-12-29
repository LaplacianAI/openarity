package shell

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// begins is at the place where they said something with the same telling word.
func begins(_ context.Context, said string, all []understand.Place, _ []string) (int, bool) {
	for i, p := range all {
		for _, before := range p.Said {
			for _, w := range words.Telling(before) {
				if w != "open" && slices.Contains(words.Telling(said), w) {
					return i, true
				}
			}
		}
	}
	return 0, false
}

var (
	blorp = act.Home{App: "Blorp"} // which nobody knows, and least of all this app
	page  = act.Home{App: "Chrome", Address: "https://quux.example/board", Called: "Quux"}
)

// An agent opens an app that nobody has heard of the first time. From then on it opens by itself as
// they ask for the like, before the agent has their words, and is on show as this Mac's doing.
//
//nolint:paralleltest // the key store is the process's
func TestAnyPlaceOpensByItselfTheSecondTime(t *testing.T) {
	folder := t.TempDir()
	s := newTeam(t, func(r *run) {
		if r.asked == "show me the zibbles" {
			r.does(`open "Blorp"`)
			r.sees()
		}
		r.writes("a", "Two of them.")
	})
	on := withApps("Desk", "Blorp")
	a := starts(t, s, func(o *Options) { o.Begins, o.Folder, o.Hands = begins, folder, on })
	a.does(Does{Do: DoApp, Text: "Blorp", Yes: true})
	a.does(Does{Do: DoSay, Text: "show me the zibbles"})
	now := a.until("the first is answered", func(now Shows) bool { return !now.Busy && says("Two of them.")(now) })
	if len(now.Homes) != 1 || now.Homes[0].Is != "Blorp" || !slices.Equal(now.Homes[0].Said, []string{"show me the zibbles"}) {
		t.Fatalf("it is kept as %+v", now.Homes)
	}
	if b, err := os.ReadFile(filepath.Join(folder, "choices.json")); err != nil || !strings.Contains(string(b), `"spots"`) {
		t.Errorf("it is not in the file: %s, %v", b, err)
	}

	on = withApps("Desk", "Blorp")
	b := starts(t, s, func(o *Options) { o.Begins, o.Folder, o.Hands = begins, folder, on })
	b.does(Does{Do: DoSay, Text: "are there new zibbles"})
	now = b.until("the second is answered", func(now Shows) bool { return !now.Busy && says("Two of them.")(now) })
	equal(t, "it shows", lines(now), []string{"said are there new zibbles", "step This Mac: Opened Blorp", "agent Max: Two of them."})
	last := s.said[len(s.said)-1]
	if last.Computer == nil || !strings.HasPrefix(last.Computer.Screen, "(This computer has just opened Blorp.") {
		t.Errorf("its agent is shown %+v", last.Computer)
	}
}

// What is learned of what they say one after the other, as each has something opened.
func TestWhatIsLearned(t *testing.T) {
	t.Parallel()
	type then struct {
		said  string
		opens []act.Home
	}
	for name, c := range map[string]struct {
		all  []then
		want string
	}{
		"two apps and a site":        {[]then{{"open my notes", []act.Home{{App: "Notes"}}}, {"what is due today", []act.Home{page}}}, `Quux, in Chrome: what is due today | Notes: open my notes`},
		"the first is where it is":   {[]then{{"copy the table into my report", []act.Home{{App: "Sheets"}, {App: "Docs"}}}}, "Sheets: copy the table into my report"},
		"it was wrong":               {[]then{{"can you open my zibbles", []act.Home{blorp}}, {"Oh no! Open it from the browser.", []act.Home{page}}}, "Quux, in Chrome: can you open my zibbles"},
		"it was wrong twice":         {[]then{{"open my zibbles", []act.Home{blorp}}, {"no, in Notes", []act.Home{{App: "Notes"}}}, {"no, on the site", []act.Home{page}}}, "Quux, in Chrome: open my zibbles"},
		"another wish is no no":      {[]then{{"open my zibbles", []act.Home{blorp}}, {"now open the board", []act.Home{page}}}, "Quux, in Chrome: now open the board | Blorp: open my zibbles"},
		"what else it had stays":     {[]then{{"open my zibbles", []act.Home{blorp}}, {"make a bloop", []act.Home{blorp}}, {"no, in the browser", []act.Home{page}}}, "Quux, in Chrome: make a bloop | Blorp: open my zibbles"},
		"the last three it was for":  {[]then{{"one", []act.Home{blorp}}, {"two", []act.Home{blorp}}, {"three", []act.Home{blorp}}, {"Two.", []act.Home{blorp}}, {"four", []act.Home{blorp}}}, "Blorp: three, Two, four"},
		"nothing opened":             {[]then{{"how are you", []act.Home{{}}}}, ""},
		"too long to be about place": {[]then{{strings.Repeat("and so on ", 7), []act.Home{blorp}}}, ""},
	} {
		s := New(Options{System: &dana{}, Hands: desk(), Begins: begins, Show: func(Shows) {}})
		for _, one := range c.all {
			s.change(func() { s.begins(one.said) })
			for _, h := range one.opens {
				s.learnsHome(session.Step{Opened: h})
			}
		}
		var got []string
		for _, h := range s.now.Homes {
			got = append(got, h.Is+": "+strings.Join(h.Said, ", "))
		}
		if g := strings.Join(got, " | "); g != c.want {
			t.Errorf("%s: it knows\n%s\nwant\n%s", name, g, c.want)
		}
	}
	s := New(Options{System: &dana{}, Hands: desk(), Begins: begins, Show: func(Shows) {}})
	s.change(func() { s.begins("open my zibbles") })
	if s.learnsHome(session.Step{Opened: blorp, Own: true}); len(s.choices.spots()) != 0 {
		t.Error("what this computer opened itself is learned")
	}
	for i := range spotsMost + 5 {
		_, _ = s.choices.goesTo(act.Home{App: strings.Repeat("a", i+1)}, "x", 0)
	}
	if all := s.choices.spots(); len(all) != spotsMost || all[0].App != strings.Repeat("a", spotsMost+5) {
		t.Errorf("%d are kept, the first of which is %+v", len(all), all[0])
	}
}

// They have a place changed to another app, or forgotten, and it stays so.
func TestAPlaceIsChangedOrForgotten(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	shell := func() *Shell {
		return New(Options{System: &dana{}, Hands: desk(), Folder: folder, Begins: begins, Show: func(Shows) {}})
	}
	s := shell()
	for said, h := range map[string]act.Home{"open my zibbles": blorp, "what is due": page} {
		s.change(func() { s.begins(said) })
		s.learnsHome(session.Step{Opened: h})
	}
	id := func(is string) string {
		i := slices.IndexFunc(s.now.Homes, func(h Home) bool { return h.Is == is })
		if i < 0 {
			t.Fatalf("%s is not among %+v", is, s.now.Homes)
		}
		return s.now.Homes[i].ID
	}
	s.settlesHome(id("Quux, in Chrome"), "Notes")
	s.settlesHome(id("Blorp"), "")
	s.settlesHome("99", "Notes")
	if again := shell().now.Homes; len(again) != 1 || again[0].Is != "Notes" || !slices.Equal(again[0].Said, []string{"what is due"}) {
		t.Errorf("the next time there are %+v", again)
	}
	if got, _, is := (homes{s}).For(t.Context(), "is something due"); !is || got != (act.Home{App: "Notes"}) {
		t.Errorf("then it opens %+v, %v", got, is)
	}
	if _, _, is := (homes{s}).For(t.Context(), "tell me a joke"); is {
		t.Error("a joke opens something")
	}
}

// "Open notes" is the app Notes, until they said that theirs are elsewhere.
func TestWhatTheyCallSoComesBeforeAnAppOfThatName(t *testing.T) {
	t.Parallel()
	s := New(Options{System: &dana{}, Hands: withApps("Desk"), Begins: begins, Show: func(Shows) {}})
	s.apps = []string{"Notes", "Chrome"}
	if got := s.appIn("open notes"); got != "Notes" {
		t.Errorf("it is %q", got)
	}
	s.change(func() { s.begins("open my notes") })
	s.learnsHome(session.Step{Opened: act.Home{App: "Notes"}})
	if got := s.appIn("open notes"); got != "Notes" {
		t.Errorf("theirs are there, and it is %q", got)
	}
	s.change(func() { s.begins("can you open my notes") })
	s.learnsHome(session.Step{Opened: page})
	if got := s.appIn("open notes"); got != "" {
		t.Errorf("then it is %q still", got)
	}
	if got := s.appIn("open Chrome"); got != "Chrome" {
		t.Errorf("another one is %q", got)
	}
}

// apps are some that people have, and what is in them: none of these is in what this app does.
var apps = regexp.MustCompile(`(?i)\b(?:gmail|outlook|slack|whatsapp|telegram|discord|thunderbird|safari|photoshop|blender|figma|spotify|notion|linear|jira|excel|inbox|calendar|e-?mails?)\b`)

// This app knows no app and no site by its name: what there is it learns from the computer, and
// from the person. Only what it never touches is known, and a few sites where people search.
func TestItKnowsNoAppByName(t *testing.T) {
	t.Parallel()
	looked := 0
	err := filepath.WalkDir("../..", func(path string, d os.DirEntry, err error) error {
		path = filepath.ToSlash(path)
		code := strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") || strings.Contains(path, "/Sources/Window/")
		if err != nil || d.IsDir() || !code || strings.HasSuffix(path, "internal/act/rules.go") || strings.Contains(path, "/pretend/") || strings.Contains(path, "handstest") || strings.Contains(path, "testapp") {
			return err
		}
		b, err := os.ReadFile(path) //nolint:gosec // of this repository
		if err != nil {
			return err
		}
		looked++
		for i, line := range strings.Split(string(b), "\n") {
			if does, _, _ := strings.Cut(line, "// "); apps.MatchString(does) && !strings.HasPrefix(strings.TrimSpace(line), "//") {
				t.Errorf("%s:%d names %q: %s", path, i+1, apps.FindString(does), strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil || looked < 100 {
		t.Errorf("%d files are looked at, with %v", looked, err)
	}
}
