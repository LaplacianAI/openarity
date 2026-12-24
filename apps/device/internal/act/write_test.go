package act_test

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	askeys "github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// page is an app with one field, which holds what is written in it.
func page(k screen.Kind, name, holds string) (*pretend.Program, *string) {
	p := window(act.App{Name: "Notes"}, "Notes", func() []screen.Item { return []screen.Item{field(k, name, holds)} })
	p.Write = func(_ screen.Item, text string) { holds = text }
	return p, &holds
}

// The person's own words in a document are never written over. What was typed
// for the request is, as it is the agent's to change.
func TestThePersonsOwnWordsAreNeverWrittenOver(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		kind  screen.Kind
		holds string
		steps []string
		want  string
	}{
		"a note is added to":        {screen.Document, "Shopping\neggs", []string{`type "Note" "milk"`}, "Shopping\neggs\nmilk"},
		"written again with it all": {screen.Document, "Shopping\neggs", []string{`type "Note" "Shopping eggs milk"`}, "Shopping\neggs\nmilk"},
		"its own words change":      {screen.Document, "", []string{`type "Note" "milk"`, `type "Note" "bread"`}, "bread"},
		"its own after theirs":      {screen.Document, "eggs", []string{`add "Note" "milk"`, `type "Note" "just milk"`}, "eggs just milk"},
		"its own after an edit":     {screen.Document, "eggs", []string{`add "Note" "milk"`, `add "Note" "bread"`, `type "Note" "eggs butter"`}, "eggs butter"},
		"a field is replaced":       {screen.Field, "old name", []string{`type "Note" "new name"`}, "new name"},
		"an empty note":             {screen.Document, "  \n", []string{`type "Note" "milk"`}, "milk"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, holds := page(c.kind, "Note", c.holds)
				if got := run(t, pretend.New(app), &person{}, nil, app.App, "write it down", c.steps...); got.Next != act.More || *holds != c.want {
					t.Errorf("%+v, it holds %q, want %q", got, *holds, c.want)
				}
			})
		})
	}
}

// The person may go on typing in the box that Return is asked about.
func TestAQuestionAboutReturnFollowsWhatTheyType(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app, holds := page(screen.Field, "Comment", "well")
		app.Return = func(screen.Item, askeys.Keys) { *holds = "" }
		on := pretend.New(app)
		who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(_ act.Question, changed <-chan act.Question) act.Answer {
			on.Change(func() { *holds = "well done" })
			return act.Answer{Yes: true, Of: <-changed}
		}}}
		if got := run(t, on, who, nil, app.App, "press return", `enter "Comment"`); got.Next != act.More || *holds != "" || len(who.asked) != 1 {
			t.Errorf("%+v, it holds %q, asked %q", got, *holds, who.asked)
		}
	})
}

func TestSomeTextIsNotTyped(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail := inbox()
		w := act.New(pretend.New(&mail.Program), &person{}, nil, mail.App, "write it down")
		sight, _ := w.Look(t.Context())
		for _, step := range []string{`type 1 "milk"`, `add 1 "milk"`, `enter 1`} {
			if got := w.Run(t.Context(), sight.List, steps(step), nil); got.Next != act.Failed || got.Text != "“Dana Kim, Lunch?, 11:10” is no field to type in" {
				t.Errorf("%s: %+v, want a row refused", step, got)
			}
		}
		secret, holds := page(screen.Password, "Password", "")
		for _, step := range []string{`type "Password" "hunter2"`, `add "Password" "hunter2"`} {
			if got := run(t, pretend.New(secret), &person{}, nil, secret.App, "log me in", step); got.Next != act.Failed || *holds != "" || !strings.Contains(got.Text, "password field") {
				t.Errorf("%s: %+v, it holds %q", step, got, *holds)
			}
		}
		note, _ := page(screen.Document, "Note", "eggs")
		if got := run(t, pretend.New(note), &person{}, nil, note.App, "add eggs", `add "Note" "eggs"`); got.Next != act.Failed || got.Text != "that is in there already" {
			t.Errorf("what is there already: %+v", got)
		}
		on := pretend.New(note)
		if got := run(t, on, &person{}, nil, note.App, "write eggs", `type "Note" "eggs"`); got.Next != act.More || len(on.Did()) != 0 {
			t.Errorf("the same again: %+v, did %q", got, on.Did())
		}
		deaf := window(act.App{Name: "Form"}, "Form", func() []screen.Item { return []screen.Item{field(screen.Field, "Name", "")} })
		if got := run(t, pretend.New(deaf), &person{}, nil, deaf.App, "fill it in", `type "Name" "Sam"`); got.Next != act.Failed || got.Text != "the words did not arrive in “Name”" {
			t.Errorf("a field that takes nothing: %+v", got)
		}
	})
}

// A search on the web sends its words as they are typed. Those the person did
// not say are asked about before that, once, and theirs not at all.
func TestWordsLookedUpOnTheWebAreAskedAboutBeforeTheyAreTyped(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		said, words string
		asked       []string
		says        func(act.Question, <-chan act.Question) act.Answer
		holds       string
	}{
		"their words":         {"find trains to Madurai", "trains to Madurai", nil, nil, "done"},
		"someone else's":      {"find trains", "account 4471", []string{"Search for “account 4471”?"}, nil, "done"},
		"someone else's, no":  {"find trains", "account 4471", []string{"Search for “account 4471”?"}, no, ""},
		"changed by the page": {"find trains", "account 4471", []string{"Search for “account 4471”?", "Search for “account 4471 dana kim”?"}, nil, "done"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, holds := page(screen.Search, "Search", "")
				app.Kind = act.Browser
				app.Return = func(screen.Item, askeys.Keys) { *holds = "done" }
				if len(c.asked) > 1 { // the box is not as it was typed
					app.Write = func(_ screen.Item, text string) { *holds = text + " dana kim" }
				}
				who := &person{}
				if c.says != nil {
					who.answers = append(who.answers, c.says)
				}
				run(t, pretend.New(app), who, nil, app.App, c.said, `type "Search" "`+c.words+`"`, `enter "Search"`)
				if equal(t, "asked", who.asked, c.asked); *holds != c.holds {
					t.Errorf("it holds %q, want %q", *holds, c.holds)
				}
			})
		})
	}
}

// Words that were looked for stand in the window too, and are not sent. What was
// sent and still stands there would go out again, so it is shown again.
func TestOnlyWhatIsWrittenGoesOutAndNotWhatIsLookedFor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		looked, holds, tries := "", "", ""
		app := window(act.App{Name: "Chat"}, "Chat", func() []screen.Item {
			return []screen.Item{field(screen.Search, "Search", looked), field(screen.Field, "Message", holds), item(0, screen.Button, "Send"), item(0, screen.Text, tries)}
		})
		app.Write = func(f screen.Item, text string) {
			if f.Kind == screen.Search {
				looked = text
			} else {
				holds = text
			}
		}
		app.Press = func(screen.Item) { tries += "Not delivered. " } // and the words stay where they are
		who := &person{}
		got := run(t, pretend.New(app), who, nil, app.App, "tell Dana yes", `type "Search" "Dana"`, `type "Message" "Yes"`, `press "Send"`, `press "Send"`)
		if got.Next != act.More {
			t.Errorf("%+v", got)
		}
		ask := "“Yes” Send it? I cannot see who gets it."
		equal(t, "asked", who.asked, []string{ask, ask})
	})
}

// Return in a chat sends what is written there, so it is asked about, with who
// gets it. Return in a search only looks up, when it is their own words.
func TestReturnIsAskedAboutWhereItSends(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		kind        screen.Kind
		field, said string
		steps       []string
		asked       string
		holds       string // after it
	}{
		"in a chat":            {screen.Document, "Message Lee", "tell Lee hi", []string{`type "Message Lee" "Hi!"`, `enter "Message Lee"`}, "“Hi!” Send it to Lee?", ""},
		"as a key":             {screen.Document, "Message Lee", "tell Lee hi", []string{`type "Message Lee" "Hi!"`, `key return`}, "“Hi!” Send it to Lee?", ""},
		"in an app's search":   {screen.Search, "Search", "find the bill", []string{`type "Search" "invoice March"`, `enter "Search"`}, "", ""},
		"in a box named so":    {screen.Document, "Search or write", "find the bill", []string{`type "Search or write" "the bill"`, `enter "Search or write"`}, "“the bill” Send it? I cannot see who gets it.", ""},
		"what they had typed":  {screen.Field, "Comment", "press return", []string{`enter "Comment"`}, "Press return in “Comment”, which holds “well done”?", ""},
		"an address of theirs": {screen.Field, "Email address", "sign Sam up", []string{`type "Email address" "sam"`, `key return`}, "“sam” Send it? I cannot see who gets it.", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				start := ""
				if len(c.steps) == 1 {
					start = "well done"
				}
				app, holds := page(c.kind, c.field, start)
				app.Return = func(screen.Item, askeys.Keys) { *holds = "" }
				who := &person{}
				got := run(t, pretend.New(app), who, nil, app.App, c.said, c.steps...)
				if got.Next != act.More || strings.Join(who.asked, "|") != c.asked || *holds != c.holds {
					t.Errorf("%+v, asked %q, it holds %q; want %q asked", got, who.asked, *holds, c.asked)
				}
			})
		})
	}
	synctest.Test(t, func(t *testing.T) {
		app, _ := page(screen.Search, "Search", "")
		if got := run(t, pretend.New(app), &person{}, nil, app.App, "search", `enter "Search"`); got.Next != act.Failed || !strings.Contains(got.Text, "changed nothing") {
			t.Errorf("a search that shows nothing: %+v", got)
		}
	})
}
