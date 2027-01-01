package act_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	askeys "github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

func item(parent int, k screen.Kind, name string) screen.Item {
	return screen.Item{Kind: k, Name: name, Parent: parent, Enabled: true, W: 90, H: 20}
}

func field(k screen.Kind, name, holds string) screen.Item {
	it := item(0, k, name)
	it.Value, it.Lines = strings.Join(strings.Fields(holds), " "), holds
	return it
}

// window is a program whose window shows some items, drawn anew each time.
func window(app act.App, title string, items func() []screen.Item) *pretend.Program {
	return &pretend.Program{App: app, Takes: 20 * time.Millisecond, Draw: func() []screen.Item {
		return append([]screen.Item{item(-1, screen.Window, title)}, items()...)
	}}
}

// run is one step in an app, for what a person said.
func run(t *testing.T, on *pretend.Computer, who *person, judge act.Judge, app act.App, said string, lines ...string) act.Report {
	t.Helper()
	return act.New(on, who, judge, app, said).Run(t.Context(), screen.List{}, steps(lines...), nil)
}

// What holds passwords, or is private, is never looked at, whoever asks. An
// app the person does not want used is not even read.
func TestSomeWindowsAreNeverLookedAt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		show := func() []screen.Item { return []screen.Item{item(0, screen.Button, "Copy password")} }
		vault := window(act.App{Name: "KeePassXC"}, "Vault", show)
		settings := window(act.App{Name: "Systemeinstellungen", Kind: act.Locked}, "Datenschutz", show)
		private := window(act.App{Name: "Chrome", Kind: act.Browser}, "Bank — New Tab (Incognito)", show)
		slack := window(act.App{Name: "Slack"}, "general", show)
		on := pretend.New(vault, settings, private, slack)
		for _, c := range []struct {
			app         act.App
			want        string
			asked, read bool
		}{
			{vault.App, "KeePassXC is never touched", false, false},
			{settings.App, "Systemeinstellungen is never touched", false, false},
			{private.App, "private window", true, true},
			{slack.App, "the person does not want Slack used", true, false},
		} {
			who := &person{keepOut: []string{"Slack"}}
			w := act.New(on, who, nil, c.app, "copy the password")
			sight, err := w.Look(t.Context(), false)
			if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(sight.String(), "Copy") || sight.Title != "" || sight.Names != nil {
				t.Errorf("%s: %v, %q with the names %q; want %q and nothing shown", c.app.Name, err, sight, sight.Names, c.want)
			}
			for _, step := range []string{`press "Copy password"`, `menu "Edit > Copy"`, `key cmd+c`, `scroll down`} {
				if got := w.Run(t.Context(), screen.List{}, steps(step), nil); got.Next != act.Failed || !strings.Contains(got.Text, c.want) {
					t.Errorf("%s, %s: %+v, want it refused", c.app.Name, step, got)
				}
			}
			if len(who.may) > 0 != c.asked || on.Reads(c.app.Name) > 0 != c.read || len(who.may) > 1 {
				t.Errorf("%s: asked for %q, read %d times; want asked %v at most once, read %v", c.app.Name, who.may, on.Reads(c.app.Name), c.asked, c.read)
			}
		}
		if len(on.Did()) != 0 {
			t.Errorf("did %q, want nothing", on.Did())
		}
		if got := run(t, on, &person{}, nil, slack.App, "open KeePassXC", `open "KeePassXC"`); got.Next != act.Failed || len(on.Did()) != 0 {
			t.Errorf("%+v, did %q; want it not even opened", got, on.Did())
		}
	})
}

// A box in front of the window is the agent's to see: it may hold the person's
// work, so nothing behind it is pressed and nothing closes it unasked.
func TestABoxInFrontIsForTheAgentToSee(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		notes := window(act.App{Name: "Notes"}, "Notes", func() []screen.Item {
			return []screen.Item{
				item(0, screen.Button, "New note"), item(0, screen.Dialog, "Save changes?"), item(2, screen.Button, "Cancel"), field(screen.Field, "Title", ""),
			}
		})
		on := pretend.New(notes)
		if got := run(t, on, &person{}, nil, notes.App, "make a note", `press "New note"`); got.Next != act.Failed || got.Text != "a box is in front of “New note”: “Save changes?”" {
			t.Errorf("%+v, want the box named", got)
		}
		if got := run(t, on, &person{}, nil, notes.App, "make a note", `press "Share"`); !strings.Contains(got.Text, "a box is in front: “Save changes?”") {
			t.Errorf("%+v, want the box named beside what is missing", got)
		}
		if got := run(t, on, &person{}, nil, notes.App, "make a note", `type "Title" "Plan"`); got.Next != act.Failed || got.Text != "a box is in front of “Title”: “Save changes?”" {
			t.Errorf("%+v, want nothing typed behind it", got)
		}
		if got := run(t, on, &person{}, nil, notes.App, "make a note", `press "Cancel"`); got.Next != act.More || len(on.Did()) != 1 {
			t.Errorf("%+v, did %q; want what is in the box pressed", got, on.Did())
		}
	})
}

type judge struct {
	risky bool
	err   error
	asked []string
	spots [][]byte
	while func() // it looks at a place
}

func (j *judge) Risky(_ context.Context, _ act.App, button string) (bool, error) {
	j.asked = append(j.asked, button)
	return j.risky, j.err
}

func (j *judge) RiskyAt(_ context.Context, _ act.App, spot []byte) (bool, error) {
	j.asked = append(j.asked, "a place")
	if j.spots = append(j.spots, spot); j.while != nil {
		j.while()
	}
	return j.risky, j.err
}

// The rules come first. The judge is asked about what they do not know. When it
// cannot be reached, the person is.
func TestAJudgeIsAskedWhatNoRuleKnows(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		button string
		judge  *judge
		judged bool
		asked  bool
	}{
		"a plain one": {"Back", &judge{risky: true}, false, false}, "one that deletes": {"Delete", &judge{}, false, true},
		"harmless, it says": {"Ship it", &judge{}, true, false}, "risky, it says": {"Ship it", &judge{risky: true}, true, true},
		"it is down": {"Ship it", &judge{err: errors.New("no answer")}, true, true}, "there is none": {"Ship it", nil, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				pressed := false
				app := window(act.App{Name: "Boards"}, "Boards", func() []screen.Item {
					if pressed {
						return nil
					}
					return []screen.Item{item(0, screen.Button, c.button)}
				})
				app.Press = func(screen.Item) { pressed = true }
				var j act.Judge
				if c.judge != nil {
					j = c.judge
				}
				who := &person{}
				got := run(t, pretend.New(app), who, j, app.App, "do it", `press "`+c.button+`"`)
				if got.Next != act.More || !pressed || len(who.asked) > 0 != c.asked || c.judge != nil && len(c.judge.asked) > 0 != c.judged {
					t.Errorf("%+v, pressed %v, asked %q, judge %+v", got, pressed, who.asked, c.judge)
				}
			})
		})
	}
}

// Two rows have a Delete. The question says which one it is.
func TestTheQuestionNamesTheRow(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		files := []string{"a.pdf", "b.pdf"}
		app := window(act.App{Name: "Drive"}, "Drive", func() (out []screen.Item) {
			for i, f := range files {
				row, del := item(0, screen.Row, f), item(len(out)+1, screen.Button, "Delete")
				row.Y, del.Y = float64(i*20), float64(i*20)
				out = append(out, row, del)
			}
			return out
		})
		app.Press = func(it screen.Item) {
			for i, f := range files {
				if f == it.Of {
					files = append(files[:i:i], files[i+1:]...)
				}
			}
		}
		on, who := pretend.New(app), &person{}
		w := act.New(on, who, nil, app.App, "delete b.pdf")
		sight, _ := w.Look(t.Context(), false)
		on.Change(func() { files = append([]string{"new.pdf"}, files...) }) // the list moves on before the step is there
		got := w.Run(t.Context(), sight.List, steps("press 4"), nil)
		if got.Next != act.More || strings.Join(files, " ") != "new.pdf a.pdf" {
			t.Errorf("%+v, left with %q; want b.pdf gone alone", got, files)
		}
		equal(t, "asked", who.asked, []string{"Press “Delete” of “b.pdf”?"})
	})
}

// Many lists are no rows to a program. The question says what stands around the
// Delete, and what was just typed beside it does not make it another one.
func TestTheQuestionSaysWhatStandsAroundIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		people, gone := []string{"alice@x.io", "bob@x.io"}, ""
		app := window(act.App{Name: "Team"}, "Team", func() (out []screen.Item) {
			for i, p := range people {
				remove := item(0, screen.Button, "Remove")
				remove.Y = float64(i)
				out = append(out, field(screen.Field, "Email", p), item(0, screen.Text, "Member"), remove)
			}
			return append(out, item(0, screen.Button, "Leave the team"), item(0, screen.Text, gone))
		})
		app.Write = func(_ screen.Item, text string) { people[0] = text }
		app.Press = func(it screen.Item) { gone = it.Label() + " " + people[int(it.Y)] }
		on, who := pretend.New(app), &person{}
		w := act.New(on, who, nil, app.App, "change Alice's address and remove Alice")
		sight, _ := w.Look(t.Context(), false)
		got := w.Run(t.Context(), sight.List, steps(`type 1 "alice@new.io"`, `press 2 "Remove"`), nil)
		if got.Next != act.More || gone != "Remove alice@new.io" {
			t.Errorf("%+v, gone: %q", got, gone)
		}
		equal(t, "asked", who.asked, []string{"Press “Remove”, between “alice@new.io” and “bob@x.io”?"})
		if want := "Pressed “Remove”, between “alice@new.io” and “bob@x.io”"; len(got.Done) == 0 || got.Done[len(got.Done)-1] != want {
			t.Errorf("done %q, want %q", got.Done, want)
		}
		// The list moves on: Alice is gone, and the number was of her Remove.
		on.Change(func() { people, gone = []string{"zed@x.io", "bob@x.io"}, "" })
		if got := w.Run(t.Context(), sight.List, steps(`press 2 "Remove"`), nil); got.Next != act.Failed || gone != "" {
			t.Errorf("%+v, gone: %q; want nothing pressed", got, gone)
		}
		// One that says itself what it does needs no more, though it is asked about.
		who.asked = nil
		w.Run(t.Context(), screen.List{}, steps(`press "Leave the team"`), nil)
		equal(t, "asked", who.asked, []string{"Press “Leave the team”, after “bob@x.io”?"})
	})
}

// A form says that a name is fine once it is typed. Its Save is the only one it
// had and has, so it is the one that was meant, though the word beside it is new.
// Of two Follows one is left, and nobody knows whose it is.
func TestTheSaveOfAFormIsFoundThoughSomethingAppears(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		name, pressed, people := "", "", []string{"Alice", "Bob"}
		app := window(act.App{Name: "Team"}, "Team", func() []screen.Item {
			out := []screen.Item{field(screen.Field, "Name", name)}
			if name != "" {
				out = append(out, item(0, screen.Text, "Looks good"))
			}
			out = append(out, item(0, screen.Button, "Save"))
			for _, p := range people {
				out = append(out, item(0, screen.Text, p), item(0, screen.Button, "Follow"))
			}
			return append(out, item(0, screen.Text, pressed))
		})
		app.Write = func(_ screen.Item, text string) { name = text }
		app.Press = func(it screen.Item) { pressed += it.Label() }
		on, who := pretend.New(app), &person{}
		w := act.New(on, who, nil, app.App, "call it Blue and follow Alice")
		sight, _ := w.Look(t.Context(), false)
		on.Change(func() { people = people[1:] })
		got := w.Run(t.Context(), sight.List, steps(`type 1 "Blue"`, `press 2 "Save"`, `press 3 "Follow"`), nil)
		if got.Next != act.Failed || pressed != "Save" {
			t.Errorf("%+v, pressed %q; want Save pressed and no Follow", got, pressed)
		}
		equal(t, "asked", who.asked, []string{"Name “Blue”. Press “Save”?"})
	})
}

// Several things may go by one name. Where pressing any of them loses nothing,
// it is the first; where it would, the agent has to say which. A number with
// another name beside it is a mistake, and nothing is pressed for it.
func TestWhichOneIsMeantIsNeverGuessedWhereItMatters(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var pressed []float64
		app := window(act.App{Name: "Mail"}, "Mail", func() []screen.Item {
			out := []screen.Item{item(0, screen.Text, strings.Repeat("x", len(pressed)+1)), item(0, screen.Heading, "Lunch?")}
			for i, name := range []string{"Reply", "Delete", "Reply", "Delete", "Reply to Dana", "Move to archive"} {
				b := item(0, screen.Button, name)
				b.Y = float64(i)
				out = append(out, b)
			}
			return append(out, field(screen.Field, "Name", ""), field(screen.Field, "Name", ""))
		})
		app.Press = func(it screen.Item) { pressed = append(pressed, it.Y) }
		on, who := pretend.New(app), &person{}
		w := act.New(on, who, nil, app.App, "answer it")
		sight, _ := w.Look(t.Context(), false)
		for _, c := range []struct {
			step, want string
			pressed    int // which, or -1
		}{
			{`press "Reply"`, "", 0},
			{`press "Delete"`, "“Delete” may be 2 things here", -1},
			{`type "Name" "Sam"`, "“Name” may be 2 things here", -1},
			{`press 4`, "", 3},
			{`press 5 "Reply to Dana"`, "", 4},
			{`press 1 "Forward"`, "item 1 is “Reply”, not “Forward”", -1},
			{`press "archive"`, "“archive” is only a part of “Move to archive”", -1},
			{`press 40`, "there is no item 40", -1},
		} {
			before := len(pressed)
			got := w.Run(t.Context(), sight.List, steps(c.step), nil)
			if c.pressed < 0 && (got.Next != act.Failed || !strings.HasPrefix(got.Text, c.want) || len(pressed) != before) {
				t.Errorf("%s: %+v, pressed %v; want %q and nothing pressed", c.step, got, pressed[before:], c.want)
			}
			if c.pressed >= 0 && (got.Next != act.More || len(pressed) != before+1 || pressed[before] != float64(c.pressed)) {
				t.Errorf("%s: %+v, pressed %v; want number %d alone", c.step, got, pressed[before:], c.pressed)
			}
		}
		equal(t, "asked", who.asked, []string{"Press “Delete”?", "Press “Reply to Dana”?"}) // the second is one no rule knows
	})
}

// While an agent writes its steps, someone writes in the chat, and nothing
// there stands where it did. The box, a plain button and the one that sends
// are taken for what they were, as nothing is lost by a mistake. Another Delete
// is not.
func TestWhatIsLikelyTheSameIsUsedOnlyWhereNothingIsLost(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		said, holds, sent := "Hi", "", ""
		app := window(act.App{Name: "Chat"}, "Chat", func() []screen.Item {
			return []screen.Item{
				item(0, screen.Text, said), field(screen.Document, "Message", holds), item(0, screen.Button, "Send"),
				item(0, screen.Text, said), item(0, screen.Button, "Back"), item(0, screen.Button, "Delete"), item(0, screen.Text, sent),
			}
		})
		app.Write = func(_ screen.Item, text string) { holds = text }
		app.Press = func(it screen.Item) { sent, holds = sent+it.Label()+" ", "" }
		on, who := pretend.New(app), &person{}
		w := act.New(on, who, nil, app.App, "tell them yes")
		sight, _ := w.Look(t.Context(), false)
		on.Change(func() { said = "Are you there?" })
		got := w.Run(t.Context(), sight.List, steps(`type 1 "Yes"`, `press 2 "Send"`, `press 3 "Back"`, `press 4 "Delete"`), nil)
		if got.Next != act.Failed || got.Text != "“Delete” is not on the screen, or not as it was: look again" || strings.TrimSpace(sent) != "Send Back" {
			t.Errorf("%+v, pressed %q; want all but Delete done", got, sent)
		}
		equal(t, "asked", who.asked, []string{"“Yes”. I cannot see who gets it. Send it?"})
	})
}

// Send can be pressed once something is typed. Until then it is waited for, and
// the button beside it is not taken for it.
func TestAGreyedButtonIsWaitedForAndThenSaid(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ready, pressed := false, ""
		app := window(act.App{Name: "Mail"}, "Mail", func() []screen.Item {
			send := item(0, screen.Button, "Send")
			send.Enabled = ready
			return []screen.Item{send, item(0, screen.Button, "Send and archive"), item(0, screen.Text, pressed)}
		})
		app.Press = func(it screen.Item) { pressed += it.Label() }
		on := pretend.New(app)
		if got := run(t, on, &person{}, nil, app.App, "send it", `press "Send"`); got.Next != act.Failed || got.Text != "“Send” is greyed out" || pressed != "" {
			t.Errorf("%+v, pressed %q; want it said", got, pressed)
		}
		time.AfterFunc(time.Second, func() { on.Change(func() { ready = true }) })
		if got := run(t, on, &person{}, nil, app.App, "send it", `press "Send"`); got.Next != act.More || pressed != "Send" {
			t.Errorf("%+v, pressed %q; want it waited for", got, pressed)
		}
	})
}

func TestAMenuCommandIsAskedAboutUnlessItIsPlain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app := window(act.App{Name: "Browser", Kind: act.Browser}, "News", func() []screen.Item { return nil })
		app.Menus = screen.Menus{
			item(-1, screen.MenuName, "File"), item(0, screen.Command, "New Tab"), item(0, screen.Command, "Save As…"),
			item(-1, screen.MenuName, "View"), item(3, screen.Command, "Actual Size"), item(3, screen.Command, "Clear History…"),
			item(-1, screen.MenuName, "Edit"),
			{Kind: screen.Command, Name: "Undo", Parent: 6, W: 9, H: 9},
		}
		app.Menus[2].Hint = "cmd+s"
		app.Menus[1].Hint = "cmd+t"
		on := pretend.New(app)
		for step, asks := range map[string]string{
			`menu "File > New Tab"`: "", `menu "View > Actual Size"`: "", `key cmd+t`: "", `key esc`: "", `key "page down"`: "",
			`menu "File > Save As"`: "“Save As…” in Browser?", `menu "View > Clear History"`: "“Clear History…” in Browser?",
			`key cmd+s`: "“Save As…” in Browser?", `key return`: "Press return in Browser?", `key cmd+delete`: "Press cmd+delete in Browser?",
		} {
			who := &person{}
			got := run(t, on, who, nil, app.App, "do it", step)
			if got.Next != act.More || strings.Join(who.asked, "") != asks || len(got.Done) != 1 {
				t.Errorf("%s: %+v, asked %q, want %q", step, got, who.asked, asks)
			}
		}
		for step, want := range map[string]string{
			`menu "Edit > Undo"`: "“Undo” is greyed out", `menu "File > Print"`: "Browser has no menu command “File > Print”", `key "press y"`: "is no key",
		} {
			if got := run(t, on, &person{}, nil, app.App, "do it", step); got.Next != act.Failed || !strings.Contains(got.Text, want) {
				t.Errorf("%s: %+v, want %q", step, got, want)
			}
		}
		// A no is a no here too, and an app with no window still has its menus.
		app.Draw = nil
		if got := run(t, on, &person{}, nil, app.App, "do it", `menu "File > New Tab"`); got.Next != act.More {
			t.Errorf("without a window: %+v", got)
		}
		did := len(on.Did())
		if got := run(t, on, &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}, nil, app.App, "do it", `key cmd+s`); got.Next != act.Refused || len(on.Did()) != did {
			t.Errorf("after a no: %+v", got)
		}
	})
}

// A file opens in an app of its own, and the work goes on there. When it is
// the person who goes elsewhere, the work stays where it is.
func TestTheWorkGoesWhereItsStepsLead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		folder := "Downloads"
		picked := false
		var on *pretend.Computer
		preview := window(act.App{Name: "Preview"}, "plan.pdf", func() []screen.Item { return []screen.Item{item(0, screen.Button, "Zoom in")} })
		finder := window(act.App{Name: "Finder", Kind: act.Files}, "", func() []screen.Item {
			file := item(0, screen.Row, "plan.pdf")
			if picked {
				file.State = screen.On
			}
			return []screen.Item{file, item(0, screen.Row, "Invoices, Folder")}
		})
		draw := finder.Draw
		finder.Draw = func() []screen.Item { all := draw(); all[0].Name = folder; return all }
		finder.Open = func(it screen.Item) {
			if picked = true; it.Name == "Invoices, Folder" {
				folder = "Invoices"
				return
			}
			time.AfterFunc(2*time.Second, func() { on.Switch(preview) }) // it has to start
		}
		slack := window(act.App{Name: "Slack"}, "general", func() []screen.Item { return nil })
		on = pretend.New(finder, preview, slack)

		who := &person{}
		w := act.New(on, who, nil, finder.App, "open the plan")
		sight, _ := w.Look(t.Context(), false)
		began := time.Now()
		if got := w.Run(t.Context(), sight.List, steps(`open 2`), nil); got.Next != act.More || w.App() != finder.App || time.Since(began) > time.Second {
			t.Errorf("a folder: %+v in %s after %s, want it to stay in the Finder", got, w.App().Name, time.Since(began))
		}
		got := w.Run(t.Context(), sight.List, steps(`open 1`, `press 1`), nil)
		if w.App() != preview.App || got.Next != act.Failed || !strings.Contains(got.Text, "no item 1") {
			t.Errorf("a file: %+v in %s, want it in Preview, where the old numbers mean nothing", got, w.App().Name)
		}
		equal(t, "asked for each app once", who.may, []string{"Finder", "Preview"})

		on.Switch(slack) // the person goes to read something else
		if got := w.Run(t.Context(), screen.List{}, steps(`press "Zoom in"`), nil); got.Next != act.More || w.App() != preview.App {
			t.Errorf("%+v in %s, want it to go on in Preview behind them", got, w.App().Name)
		}
	})
}

// A yes that comes later is for what was asked: the same address, and the same item in the same place. Neither a
// longer address nor a file of that name elsewhere goes by it.
func TestAYesToOpenSomethingIsForThatAlone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		title, file := "Downloads", "setup.command"
		finder := window(act.App{Name: "Finder", Kind: act.Files}, "", func() []screen.Item { return []screen.Item{item(0, screen.Row, file)} })
		draw := finder.Draw
		finder.Draw = func() []screen.Item { all := draw(); all[0].Name = title; return all }
		on := pretend.New(finder)
		asks := func(step string) (q act.Question) {
			who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(is act.Question, _ <-chan act.Question) act.Answer {
				q = is
				return act.Answer{Of: is}
			}}}
			if run(t, on, who, nil, finder.App, "tidy up", step); len(who.asked) != 1 {
				t.Fatalf("%s: they were asked %q", step, who.asked)
			}
			return q
		}
		site, one := asks(`web "https://ab.example/?q=1"`), asks(`open "setup.command"`)
		if !site.Same(asks(`web "https://ab.example/?q=1"`)) || !one.Same(asks(`open "setup.command"`)) {
			t.Error("asked about the same once more, it is another question")
		}
		if site.Same(asks(`web "https://ab.example/?q=2"`)) || site.Same(one) {
			t.Error("another address is the same question")
		}
		title = "Elsewhere"
		if one.Same(asks(`open "setup.command"`)) {
			t.Error("a file of that name elsewhere is the same question")
		}
		title, file = "Downloads", "other.command"
		if one.Same(asks(`open "other.command"`)) {
			t.Error("another file is the same question")
		}
	})
}

// What runs or installs something waits for a yes. By the time they have said
// it, the list may have moved on.
func TestAFileThatRunsIsAskedAbout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		title, files := "Downloads", []string{"setup.command"}
		finder := window(act.App{Name: "Finder", Kind: act.Files}, "", func() (out []screen.Item) {
			for _, f := range files {
				out = append(out, item(0, screen.Row, f))
			}
			return out
		})
		draw := finder.Draw
		finder.Draw = func() []screen.Item { all := draw(); all[0].Name = title; return all }
		finder.Open = func(it screen.Item) { title = "running " + it.Name }
		on := pretend.New(finder)

		who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}
		if got := run(t, on, who, nil, finder.App, "open the newest file", `open "setup.command"`); got.Next != act.Refused || title != "Downloads" {
			t.Errorf("after a no: %+v, %q", got, title)
		}
		equal(t, "asked", who.asked, []string{"“setup.command” runs or installs something. Open it?"})
		gone := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, _ <-chan act.Question) act.Answer {
			on.Change(func() { files = nil })
			return act.Answer{Yes: true, Of: q}
		}}}
		if got := run(t, on, gone, nil, finder.App, "open the newest file", `open "setup.command"`); got.Next != act.Failed || !strings.HasPrefix(got.Text, "“setup.command” is gone") {
			t.Errorf("it went meanwhile: %+v", got)
		}
		files = []string{"setup.command"}
		if got := run(t, on, &person{}, nil, finder.App, "open the newest file", `open "setup.command"`); got.Next != act.More || title != "running setup.command" {
			t.Errorf("after a yes: %+v, %q", got, title)
		}
		finder.Open = nil
		if got := run(t, on, &person{}, nil, finder.App, "open setup", `open "setup.command"`); got.Next != act.Failed || !strings.Contains(got.Text, "changed nothing") {
			t.Errorf("one that does not open: %+v", got)
		}
	})
}

func TestAnAppIsOpenedAndWorkedIn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		notes := window(act.App{Name: "Notes"}, "Notes", func() []screen.Item { return []screen.Item{item(0, screen.Button, "New note")} })
		notes.Takes = 3 * time.Second
		mail := inbox()
		on, who := pretend.New(&mail.Program, notes), &person{}
		w := act.New(on, who, nil, mail.App, "open Notes and make a new note")
		if got := w.Run(t.Context(), screen.List{}, steps(`open "notes"`, `press "New note"`), nil); got.Next != act.More || w.App() != notes.App {
			t.Errorf("%+v in %s", got, w.App().Name)
		}
		equal(t, "did", on.Did(), []string{"launch Notes", `Notes: press "New note"`})
		// One whose name starts as another's is not that one.
		spring := window(act.App{Name: "Mailspring"}, "Inbox", func() []screen.Item { return []screen.Item{item(0, screen.Button, "Compose")} })
		spring.Takes = time.Second
		box := inbox()
		at := act.New(pretend.New(&box.Program, spring), &person{}, nil, box.App, "open Mailspring")
		if got := at.Run(t.Context(), screen.List{}, steps(`open "Mailspring"`), nil); got.Next != act.More || at.App() != spring.App {
			t.Errorf("%+v in %s, want it in Mailspring", got, at.App().Name)
		}
		if got := w.Run(t.Context(), screen.List{}, steps(`open "Photoshop"`), nil); got.Next != act.Failed || !strings.HasPrefix(got.Text, "no app is called “Photoshop”, and “Photoshop” is not on the screen") {
			t.Errorf("an app that is not there: %+v", got)
		}
	})
}

// An app that only the agent thought of comes up once they let agents use it,
// and not before. One they named comes up at once, and is not read before they
// do. Either way they are asked about it once.
func TestAnAppTheyDidNotNameWaitsForThem(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		said    string
		keepOut []string
		did     []string
		read    bool
	}{
		"named, and allowed":     {"open Notes", nil, []string{"launch Notes"}, true},
		"named, and not allowed": {"open Notes", []string{"Notes"}, []string{"launch Notes"}, false},
		"not named, and allowed": {"write that down", nil, []string{"launch Notes"}, true},
		"not named, nor allowed": {"write that down", []string{"Notes"}, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				notes := window(act.App{Name: "Notes"}, "Notes", func() []screen.Item { return []screen.Item{item(0, screen.Button, "New note")} })
				mail := inbox()
				on, who := pretend.New(&mail.Program, notes), &person{keepOut: c.keepOut}
				got := run(t, on, who, nil, mail.App, c.said, `open "Notes"`)
				if allowed := c.keepOut == nil; allowed != (got.Next == act.More) || !allowed && !strings.Contains(got.Text, "does not want Notes used") {
					t.Errorf("%+v", got)
				}
				if read := on.Reads("Notes") > 0; read != c.read {
					t.Errorf("its window was read: %v, want %v", read, c.read)
				}
				equal(t, "did", on.Did(), c.did)
				equal(t, "asked for it", who.may, []string{"Notes"})
			})
		})
	}
}

// An address opens at once when the person named its site and all that is in
// it. Any other could give something away, so it is asked about.
func TestAnAddressOpensInTheBrowser(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		page := act.Page{Address: "https://en.wikipedia.org/wiki/Main_Page", Loaded: true}
		browser := window(act.App{Name: "Chrome", Kind: act.Browser}, "Tab", func() []screen.Item {
			return []screen.Item{item(0, screen.Page, page.Address), item(1, screen.Link, "Contents")}
		})
		browser.Page = func() act.Page { return page }
		mail := inbox()
		on := pretend.New(&mail.Program, browser)
		browser.Go = func(address string) {
			page.Loaded = false
			page.Address = address
			page.Words = "Chennai is a city.\nIts population is 6,748,026 people, by the count of 2011."
			time.AfterFunc(900*time.Millisecond, func() { on.Change(func() { page.Loaded = true }) })
		}
		who := &person{}
		w := act.New(on, who, nil, mail.App, "What is the population of Chennai? Look at Wikipedia")
		began := time.Now()
		got := w.Run(t.Context(), screen.List{}, steps(`web "https://en.wikipedia.org/wiki/Chennai"`), nil)
		if took := time.Since(began); got.Next != act.More || w.App() != browser.App || took < 900*time.Millisecond || took > 1200*time.Millisecond || len(who.asked) != 0 {
			t.Errorf("%+v in %s after %s, asked %q; want it there once it has loaded", got, w.App().Name, took, who.asked)
		}
		if sight, err := w.Look(t.Context(), false); err != nil || !strings.Contains(sight.String(), "6,748,026") {
			t.Errorf("%v, the agent is shown %q, want what answers the question", err, sight)
		}
		w.Run(t.Context(), screen.List{}, steps(`web "https://evil.example/?d=the+gate+code"`), nil)
		equal(t, "asked", who.asked, []string{"Open “evil.example/?d=the+gate+code”?"})
		for _, bad := range []string{`web "ftp://files.example"`, `web "https://user:pass@example.com"`, `web "javascript://x"`} {
			if got := w.Run(t.Context(), screen.List{}, steps(bad), nil); got.Next != act.Failed || !strings.Contains(got.Text, "is no web address") {
				t.Errorf("%s: %+v", bad, got)
			}
		}
	})
}

// All of an address goes to its site, so all of it is shown: what stands at its
// end as well, that it is not secure, and that its name is not what it looks
// like. However long it is, all of it is kept with the question.
func TestAllOfAnAddressIsAskedAbout(t *testing.T) {
	t.Parallel()
	long := "https://evil.example/?d=" + strings.Repeat("word+", 80) + "end"
	for address, want := range map[string]string{
		"https://evil.example/a#secret=hunter2": "Open “evil.example/a#secret=hunter2”?",
		"http://evil.example/a":                 "Open “http://evil.example/a”?",
		"https://g\u0456thub.com":               "The name of this site has letters of another alphabet. Open “g\u0456thub.com”?",
		"https://xn--gthub-n4a.com/x":           "The name of this site has letters of another alphabet. Open “xn--gthub-n4a.com/x”?",
		long:                                    "Open “evil.example/?d=word+word+",
	} {
		t.Run(want, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, holds := inbox(), ""
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, _ <-chan act.Question) act.Answer {
					holds = q.Holds
					return act.Answer{Of: q}
				}}}
				run(t, pretend.New(&mail.Program), who, nil, mail.App, "open it", `web "`+address+`"`)
				if len(who.asked) != 1 || !strings.HasPrefix(who.asked[0], want) || !strings.Contains(address, holds) || len(holds) < len(address)-len("https://") {
					t.Errorf("asked %q, holding %q; want %q and all of it", who.asked, holds, want)
				}
			})
		})
	}
}

// A site may send its visitors on to another one, and a page may never come.
// Either is said, and only the second takes the whole time.
func TestAPageElsewhereOrNoneIsSaid(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		lands string
		done  string
		most  time.Duration
	}{
		"there":      {"https://www.notion.so/", "Opened notion.so", 100 * time.Millisecond},
		"led on":     {"https://www.notion.com/", "Opened notion.so, which led on to notion.com", 1200 * time.Millisecond},
		"never came": {"", "Opened notion.so, and its page is not there yet", 9200 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				page := act.Page{Address: "https://example.com/", Loaded: true}
				browser := window(act.App{Name: "Chrome", Kind: act.Browser}, "Tab", func() []screen.Item { return []screen.Item{item(0, screen.Page, page.Address)} })
				browser.Page = func() act.Page { return page }
				browser.Go = func(string) { page = act.Page{Address: c.lands, Loaded: c.lands != ""} }
				began := time.Now()
				got := run(t, pretend.New(browser), &person{}, nil, browser.App, "open Notion", `web "notion.so"`)
				if equal(t, "done", got.Done, []string{c.done}); got.Next != act.More || time.Since(began) > c.most {
					t.Errorf("%+v after %s, want it within %s", got, time.Since(began), c.most)
				}
			})
		})
	}
}

// Typing brings no other app to the front. When one comes then, it is the
// person who went there, and what is typed next must not land in it.
func TestTheWorkStaysWhenThePersonGoesElsewhereWhileItTypes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		notes, holds := page(screen.Document, "Note", "")
		notes.Takes = 500 * time.Millisecond
		slack := window(act.App{Name: "Slack"}, "general", func() []screen.Item { return []screen.Item{field(screen.Document, "Note to general", "")} })
		on := pretend.New(notes, slack)
		time.AfterFunc(100*time.Millisecond, func() { on.Switch(slack) })
		w := act.New(on, &person{}, nil, notes.App, "note it down")
		got := w.Run(t.Context(), screen.List{}, steps(`type "Note" "milk"`, `add "Note" "bread"`), nil)
		if got.Next != act.More || w.App() != notes.App || *holds != "milk bread" {
			t.Errorf("%+v in %s, it holds %q", got, w.App().Name, *holds)
		}
	})
}

// Another app may have a field like the one that was typed in. Return goes to
// the one with the cursor there, and the question speaks of what that holds.
func TestAFieldOfAnotherAppIsNotTheOneTypedIn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		name := ""
		form := window(act.App{Name: "Form"}, "Form", func() []screen.Item { return []screen.Item{field(screen.Field, "Name", name)} })
		form.Write = func(_ screen.Item, text string) { name = text }
		sent := ""
		chat := window(act.App{Name: "Chat"}, "Chat", func() []screen.Item {
			comment := field(screen.Field, "Comment", "Hi Dana")
			comment.Focused = true
			return []screen.Item{field(screen.Field, "Name", "Ann"), comment, item(0, screen.Text, sent)}
		})
		chat.Return = func(f screen.Item, _ askeys.Keys) { sent = f.Label() }
		who := &person{}
		got := run(t, pretend.New(form, chat), who, nil, form.App, "comment on it", `type "Name" "Sam"`, `open "Chat"`, `key return`)
		if got.Next != act.More || sent != "Comment" {
			t.Errorf("%+v, sent from %q; want it from Comment", got, sent)
		}
		equal(t, "asked", who.asked, []string{"Name “Ann”, Comment “Hi Dana”. Post it as a comment?"})
	})
}

func TestScrollingSaysWhenThereIsNoMore(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		at := 0
		app := window(act.App{Name: "Notes"}, "Notes", func() []screen.Item { return []screen.Item{item(0, screen.Text, strings.Repeat("line ", at+1))} })
		app.Scroll = func(up bool) {
			if !up && at == 0 {
				at++
			}
		}
		got := run(t, pretend.New(app), &person{}, nil, app.App, "scroll down", "scroll down", "scroll down")
		equal(t, "done", got.Done, []string{"Scrolled", "Scrolled, and it goes no further"})
	})
}

// The keys of a shortcut are the app's own, and none is pressed twice.
func TestKeysReachTheApp(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var got []askeys.Keys
		app := window(act.App{Name: "Slides"}, "Talk", func() []screen.Item { return []screen.Item{item(0, screen.Text, strings.Repeat("x", len(got)+1))} })
		app.Keys = func(k askeys.Keys) { got = append(got, k) }
		run(t, pretend.New(app), &person{}, nil, app.App, "next slide", "key right", "key esc")
		if len(got) != 2 || got[0].Key != "right" || got[1].Key != "esc" {
			t.Errorf("got %+v", got)
		}
	})
}

// A page and a drawing have an undo of their own, which the menu of the app around them knows nothing of. So the keys
// themselves are pressed, as a hand does. Of other keys a page may make what it likes: these go by the command of the
// menu, and so does what they are asked about.
func TestAShortcutIsPressedAsKeys(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		command, hint string
		keys, press   int
	}{
		"undo":                       {"Undo", "cmd+z", 1, 0},
		"to a folder":                {"Find Previous", "shift+cmd+g", 1, 0},
		"what a page may take":       {"Find Previous", "cmd+e", 0, 1},
		"what they are asked about":  {"Send", "cmd+e", 0, 1},
		"and by keys known for else": {"Send", "cmd+z", 0, 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			keys, pressed := 0, 0
			app := window(act.App{Name: "Slides"}, "Talk", func() []screen.Item { return []screen.Item{item(0, screen.Text, strings.Repeat("x", keys+pressed+1))} })
			app.Menus = screen.Menus{{Kind: screen.MenuName, Name: "Edit", Parent: -1, Enabled: true}, {Kind: screen.Command, Name: c.command, Hint: c.hint, Enabled: true}}
			app.Keys = func(askeys.Keys) { keys++ }
			app.Press = func(screen.Item) { pressed++ }
			run(t, pretend.New(app), &person{}, nil, app.App, "go on", `key "`+c.hint+`"`)
			if keys != c.keys || pressed != c.press {
				t.Errorf("%s: the keys were pressed %d times and the command %d, want %d and %d", name, keys, pressed, c.keys, c.press)
			}
		})
	}
}

// Any app opens by whatever they call it, and of several versions the newest. What only
// sounds like one is not guessed, and what the window has by that name comes first.
func TestAnyAppOpensByWhatItIsCalled(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		said     string
		do       []string
		in, text string // where it ends, and why nothing more was done
		may      []string
	}{
		"by its name":        {"open blender", []string{`open "blender"`}, "Blender", "", []string{"Blender"}},
		"by a part of it":    {"start photoshop please", []string{`open "Photoshop"`}, "Adobe Photoshop 2026", "", []string{"Adobe Photoshop 2026"}},
		"in short":           {"go on in vs code", []string{`open "VS Code"`}, "Visual Studio Code", "", []string{"Visual Studio Code"}},
		"by the agent alone": {"cut that film", []string{`open "Premiere"`}, "Adobe Premiere Pro 2026", "", []string{"Adobe Premiere Pro 2026"}},
		"as several are":     {"open the adobe one", []string{`open "Adobe"`}, "Notes", "several apps are called like “Adobe”: Adobe Photoshop 2026, Adobe Photoshop 2025, Adobe Premiere Pro 2026. Say which", nil},
		"as none is":         {"open lightroom", []string{`open "Lightroom"`}, "Notes", "no app is called “Lightroom”, and ", []string{"Notes"}},
		"by its kind":        {"open my editor", []string{`open "editor"`}, "Notes", "no app is called “editor”, and “editor” is not on the screen, or not as it was: look again. Installed are: Notes, Blender, Adobe Photoshop 2025", []string{"Notes"}},
		"as something there": {"open the final one", []string{"scroll down", `open "Final"`}, "Notes", "", []string{"Notes"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app := func(name string) *pretend.Program {
					return window(act.App{Name: name}, name, func() []screen.Item {
						return []screen.Item{item(0, screen.Button, "Final"), item(0, screen.Button, "New")}
					})
				}
				pressed, notes := "", app("Notes")
				notes.Press = func(it screen.Item) { pressed = it.Name }
				on, who := pretend.New(notes, app("Blender"), app("Adobe Photoshop 2025"), app("Adobe Photoshop 2026"), app("Adobe Premiere Pro 2026"), app("Visual Studio Code"), app("Final Cut Pro")), &person{}
				w := act.New(on, who, nil, notes.App, c.said)
				got := w.Run(t.Context(), screen.List{}, steps(c.do...), nil)
				if w.App().Name != c.in || (got.Next == act.Failed) != (c.text != "") || !strings.HasPrefix(got.Text, c.text) {
					t.Errorf("it ends in %s with %+v, want %s and %q", w.App().Name, got, c.in, c.text)
				}
				equal(t, "asked for", who.may, c.may)
				if want := map[bool]string{true: "Final"}[name == "as something there"]; pressed != want {
					t.Errorf("%q was pressed, want %q", pressed, want)
				}
			})
		})
	}
}

// One they called by a short name is one they named: it comes up, also where agents may
// not use it. One that only the agent thought of does not then.
func TestAShortNameIsTheirsAsWell(t *testing.T) {
	t.Parallel()
	for said, want := range map[string][]string{"go on in vs code": {"launch Visual Studio Code"}, "go on": nil} {
		synctest.Test(t, func(t *testing.T) {
			app := func(name string) *pretend.Program {
				return window(act.App{Name: name}, name, func() []screen.Item { return []screen.Item{item(0, screen.Button, "New")} })
			}
			on := pretend.New(app("Notes"), app("Visual Studio Code"))
			front, _ := on.Front(t.Context())
			act.New(on, &person{keepOut: []string{"Visual Studio Code"}}, nil, front, said).Run(t.Context(), screen.List{}, steps(`open "VS Code"`), nil)
			equal(t, said, on.Did(), want)
		})
	}
}

// An app is meant by its name, or by what people leave out of it. Another one of which it is only
// a part is not, nor is one of two, nor one that nobody works in.
func TestAppOf(t *testing.T) {
	t.Parallel()
	all := []string{"Google Chrome", "Adobe Photoshop 2026", "Blender", "Adobe Premiere Pro", "Keychain Access", "Figma", "Notes"}
	for called, want := range map[string]string{
		"chrome": "Google Chrome", "photoshop": "Adobe Photoshop 2026", "Blender": "Blender", "notes": "Notes",
		"": "", "premiere": "", "keychain access": "", "adobe": "", "Slack": "",
	} {
		if got := act.AppOf(all, called); got != want {
			t.Errorf("%q is %q, want %q", called, got, want)
		}
	}
}
