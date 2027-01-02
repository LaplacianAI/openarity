package act_test

import (
	"cmp"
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

// A page may draw its hint in a box as if it were text there. Nobody wrote that: the box is
// empty, what goes in it is all it holds, and may be written anew.
func TestAHintIsNoText(t *testing.T) {
	t.Parallel()
	const hint = "Write a message"
	for name, c := range map[string]struct {
		kind  screen.Kind
		holds string
		steps []string
		want  string
		says  string // "" is that it was done
	}{
		"typed in":                 {screen.Document, "", []string{`type "Box" "Hello"`}, "Hello", ""},
		"added to":                 {screen.Document, "", []string{`add "Box" "Hello"`}, "Hello", ""},
		"written anew":             {screen.Document, "", []string{`type "Box" "Hello"`, `type "Box" "Bye"`}, "Bye", ""},
		"in a field of one line":   {screen.Field, "", []string{`type "Box" "Hello"`}, "Hello", ""},
		"typed in, the same words": {screen.Document, "", []string{`type "Box" "` + hint + `"`}, hint, ""},
		"emptied":                  {screen.Document, "", []string{`type "Box" ""`, `type "Box" "Hello"`}, "Hello", ""},
		"what is theirs, emptied":  {screen.Document, "Dear Sam", []string{`type "Box" ""`}, "Dear Sam", "what “Box” holds was not typed for this, and stays"},
		"what was typed, emptied":  {screen.Document, "", []string{`type "Box" "Hello"`, `type "Box" ""`}, "", ""},
		"and a field, emptied":     {screen.Field, "Sam", []string{`type "Box" ""`}, "", ""},
		"theirs, by the same word": {screen.Document, hint + " to Sam", []string{`type "Box" "Hello"`}, hint + " to Sam Hello", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				holds := c.holds
				p := window(act.App{Name: "Chat"}, "Chat", func() []screen.Item { return []screen.Item{field(c.kind, "Box", cmp.Or(holds, hint))} })
				p.Write = func(_ screen.Item, text string) {
					if holds == "" && text == "Hello" {
						t.Error("all that the box shows was to go, and it may be theirs")
					}
					holds = strings.TrimPrefix(text, hint)
				}
				if holds != "" {
					p.Write = func(_ screen.Item, text string) { holds = text }
				}
				p.Blank = func(screen.Item) bool { return holds == "" }
				got := run(t, pretend.New(p), &person{}, nil, p.App, "write to them", c.steps...)
				if got.Text != c.says && c.says != "" || (got.Next == act.Failed) != (c.says != "") || holds != c.want {
					t.Errorf("%+v, it holds %q, want %q", got, holds, c.want)
				}
			})
		})
	}
}

// Words that are the same as the hint show either way, so the box is asked whether they are there.
func TestWordsThatAreTheHintAreLookedFor(t *testing.T) {
	t.Parallel()
	for name, takes := range map[string]bool{"it takes them": true, "it takes nothing": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				const hint = "Write a message"
				blank := true
				p := window(act.App{Name: "Chat"}, "Chat", func() []screen.Item { return []screen.Item{field(screen.Document, "Box", hint)} })
				p.Write = func(screen.Item, string) { blank = !takes }
				p.Blank = func(screen.Item) bool { return blank }
				got := run(t, pretend.New(p), &person{}, nil, p.App, "write to them", `type "Box" "`+hint+`"`)
				if (got.Next != act.Failed) != takes || !takes && got.Text != "the words did not arrive in “Box”" {
					t.Errorf("%+v", got)
				}
			})
		})
	}
}

// The person may go on typing in the box that Return is asked about, or move the
// window. The question follows both.
func TestAQuestionAboutReturnFollowsWhatTheyType(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		kind       screen.Kind
		name, then string // what is asked once they typed on
	}{
		{screen.Field, "Comment", "“well done”. Post it as a comment?"},
		{screen.Search, "Search", "Search the web for “well done”?"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, holds := page(c.kind, c.name, "well")
				down, draw := 0.0, app.Draw
				app.Draw = func() []screen.Item {
					out := draw()
					out[1].Y = down
					return out
				}
				app.Kind = act.Browser
				app.Return = func(screen.Item, askeys.Keys) { *holds = "" }
				on := pretend.New(app)
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(_ act.Question, changed <-chan act.Question) act.Answer {
					on.Change(func() { *holds, down = "well done", 300 })
					now := <-changed
					if now.Text != c.then || now.Item.Y != 300 {
						t.Errorf("the question became %q at %v, want %q at 300", now.Text, now.Item.Y, c.then)
					}
					return act.Answer{Yes: true, Of: now}
				}}}
				if got := run(t, on, who, nil, app.App, "press return", `enter "`+c.name+`"`); got.Next != act.More || *holds != "" || len(who.asked) != 1 {
					t.Errorf("%+v, it holds %q, asked %q", got, *holds, who.asked)
				}
			})
		})
	}
}

func TestSomeTextIsNotTyped(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail := inbox()
		w := act.New(pretend.New(&mail.Program), &person{}, nil, mail.App, "write it down")
		sight, _ := w.Look(t.Context(), false)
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
		"someone else's":      {"find trains", "account 4471", []string{"Search the web for “account 4471”?"}, nil, "done"},
		"someone else's, no":  {"find trains", "account 4471", []string{"Search the web for “account 4471”?"}, no, ""},
		"changed by the page": {"find trains", "account 4471", []string{"Search the web for “account 4471”?", "Search the web for “account 4471 dana kim”?"}, nil, "done"},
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

// The question says where words that are looked up go: to the web, by a
// browser's own field, or to the site of the page that the box is in. A box that
// only may be one to search in is asked about as well.
func TestAQuestionAboutASearchSaysWhereItGoes(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"Address and search bar":    "Search the web for “account 4471”?",
		"Search":                    "Search shop.example.com for “account 4471”?",
		"What shall we search for?": "Search shop.example.com for “account 4471”?",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app := window(act.App{Name: "Chrome", Kind: act.Browser}, "Shop", func() []screen.Item {
					in := func(k screen.Kind, name string) screen.Item {
						it := field(k, name, "")
						it.Parent = 2
						return it
					}
					return []screen.Item{field(screen.Field, "Address and search bar", ""), item(0, screen.Page, "Shop"), in(screen.Search, "Search"), in(screen.Field, "What shall we search for?")}
				})
				app.Page = func() act.Page {
					return act.Page{Address: "https://www.shop.example.com/things?of=mine", Loaded: true}
				}
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}
				run(t, pretend.New(app), who, nil, app.App, "find trains", `type "`+name+`" "account 4471"`)
				equal(t, "asked", who.asked, []string{want})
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
		ask := "“Yes”. I cannot see who gets it. Send it?"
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
		"in a box named so":    {screen.Document, "Search or write", "find the bill", []string{`type "Search or write" "the bill"`, `enter "Search or write"`}, "“the bill”. I cannot see who gets it. Send it?", ""},
		"what they had typed":  {screen.Field, "Comment", "press return", []string{`enter "Comment"`}, "“well done”. Post it as a comment?", ""},
		"an address of theirs": {screen.Field, "Email address", "sign Sam up", []string{`type "Email address" "sam"`, `key return`}, "Email address “sam”. Press return?", ""},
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
