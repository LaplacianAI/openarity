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

// went is how something went, a line each.
func went(way []act.Went) (out []string) {
	for _, w := range way {
		out = append(out, strings.Join(strings.Fields(string(w.Do)+" "+string(w.Kind)+" "+strings.Join(w.Names, " or ")), " "))
	}
	return out
}

// desk is a computer with a mail app in front, whose window has some more things to
// press, a browser and some notes.
func desk() (*pretend.Computer, *pretend.Mail) {
	mail := inbox()
	letters := mail.Draw
	mail.Draw = func() []screen.Item {
		unread, dark := item(0, screen.Checkbox, "Unread only"), item(0, screen.Choice, "Dark")
		unread.State, dark.State = screen.Off, screen.Off
		return append(letters(), unread, dark, item(0, screen.Button, "Sync"), item(0, screen.Link, "Help"), field(screen.Search, "Search", ""))
	}
	mail.Menus = screen.Menus{
		item(-1, screen.MenuName, "View"), item(0, screen.Command, "New Viewer Window"), item(0, screen.Command, "Show Sidebar"),
	}
	mail.Menus[1].Hint, mail.Menus[2].State = "cmd+n", screen.On
	address := ""
	browser := window(act.App{Name: "Chrome", Kind: act.Browser}, "Tab", func() []screen.Item {
		return []screen.Item{item(0, screen.Page, "Linear"), item(1, screen.Link, "Inbox")}
	})
	browser.Go = func(a string) { address = a }
	browser.Page = func() act.Page { return act.Page{Address: address, Loaded: true} }
	notes := window(act.App{Name: "Notes"}, "Notes", func() []screen.Item { return []screen.Item{item(0, screen.Button, "New note")} })
	return pretend.New(&mail.Program, browser, notes), mail
}

// What was done with nobody asked and nothing written may go so again. It is noted by
// its name, whatever number it had, up to the first thing that was not.
func TestWhatWentFreelyIsNoted(t *testing.T) {
	t.Parallel()
	const priya = "press row Priya Nair, Friday, 10:12"
	for name, c := range map[string]struct {
		lines []string // with an empty one another run begins
		want  []string
	}{
		"up to what is written":             {[]string{`press 2`, `press "Reply"`, `type "Message" "Yes."`, `press 1`}, []string{priya, "press button Reply"}},
		"in two goes":                       {[]string{`press 2`, ``, `press "Reply"`}, []string{priya, "press button Reply"}},
		"up to a question":                  {[]string{`press 2`, `press "Archive"`, `press 1`}, []string{priya}},
		"up to what went wrong":             {[]string{`press 2`, `press "No such thing"`, ``, `press "Reply"`}, []string{priya}},
		"and no box that is ticked":         {[]string{`press 2`, `press "Unread only"`, `press "Reply"`}, []string{priya}},
		"but one of several":                {[]string{`press "Dark"`}, []string{"press choice Dark"}},
		"a button that is harmless":         {[]string{`press "Sync"`}, []string{"press button Sync"}},
		"a link":                            {[]string{`press "Help"`}, []string{"press link Help"}},
		"no box to type in":                 {[]string{`press 7`, `press "Sync"`}, nil},
		"a command":                         {[]string{`menu "View > New Viewer Window"`}, []string{"menu menu item New Viewer Window"}},
		"a command by its keys":             {[]string{`key cmd+n`}, []string{"menu menu item New Viewer Window"}},
		"none that is turned off and on":    {[]string{`menu "View > Show Sidebar"`, `press 2`}, nil},
		"no other keys":                     {[]string{`press 2`, `key down`, `press "Reply"`}, []string{priya}},
		"up to where it scrolls":            {[]string{`press 2`, `scroll down`, `press "Reply"`}, []string{priya}},
		"an app, and what is done there":    {[]string{`open "notes"`, `press "New note"`}, []string{"open Notes", "press button New note"}},
		"a site, and what is pressed there": {[]string{`web "https://www.linear.app/"`, `press "Inbox"`}, []string{"web www.linear.app", "press link Inbox"}},
		"no address that says more":         {[]string{`web "linear.app/inbox"`, `press "Inbox"`}, nil},
		"none that is not secure":           {[]string{`web "http://linear.app"`}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				on, mail := desk()
				w := act.New(on, &person{}, &judge{}, mail.App, "open notes, or linear dot app inbox")
				sight, err := w.Look(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				for _, lines := range strings.Split(strings.Join(c.lines, "\n"), "\n\n") {
					w.Run(t.Context(), sight.List, steps(strings.Split(lines, "\n")...), nil)
				}
				equal(t, "it went", went(w.Went()), c.want)
			})
		})
	}
}

// Asked the same again it goes the same way, by the names of today. Each thing is there
// at once, and is the one that is called so, or it goes no further.
func TestAskedAgainItGoesTheSameWay(t *testing.T) {
	t.Parallel()
	press := func(k screen.Kind, names ...string) act.Went {
		return act.Went{Do: askeys.Press, Kind: k, Names: names}
	}
	do := func(v askeys.Verb, k screen.Kind, name string) act.Went {
		return act.Went{Do: v, Kind: k, Names: []string{name}}
	}
	reply := press(screen.Button, "Reply")
	for name, c := range map[string]struct {
		way  []act.Went
		done []string
		why  string        // it went no further; "" is that all was done
		most time.Duration // that it may take
	}{
		"all of it": {
			[]act.Went{press(screen.Row, "Priya"), reply},
			[]string{"Pressed “Priya Nair, Friday, 10:12”", "Pressed “Reply”"},
			"", 400 * time.Millisecond,
		},
		"by the first name that is there": {
			[]act.Went{press(screen.Row, "Priya that", "Priya")}, []string{"Pressed “Priya Nair, Friday, 10:12”"}, "", 200 * time.Millisecond,
		},
		"an app":                     {[]act.Went{do(askeys.Open, "", "Notes"), press(screen.Button, "New note")}, []string{"Opened Notes", "Pressed “New note”, and nothing changed that can be seen"}, "", 1200 * time.Millisecond},
		"a site":                     {[]act.Went{do(askeys.Web, "", "linear.app")}, []string{"Opened linear.app"}, "", 200 * time.Millisecond},
		"a command":                  {[]act.Went{do(askeys.Menu, screen.Command, "New Viewer Window")}, []string{"Chose “New Viewer Window”, and nothing changed that can be seen"}, "", time.Second},
		"who is not there":           {[]act.Went{press(screen.Row, "Rita"), reply}, nil, "“Rita” is not there", 0},
		"what is there no more":      {[]act.Went{press(screen.Row, "Priya"), press(screen.Button, "Answer")}, []string{"Pressed “Priya Nair, Friday, 10:12”"}, "“Answer” is not there", 600 * time.Millisecond},
		"what has the name in it":    {[]act.Went{press(screen.Row, "Friday")}, nil, "“Friday” is not there", 0},
		"another thing of that name": {[]act.Went{press(screen.Link, "Sync")}, nil, "“Sync” is not there", 0},
		"two that begin so":          {[]act.Went{press(screen.Row, "Kim")}, nil, "“Kim” is not there", 0},
		"what needs a yes":           {[]act.Went{press(screen.Row, "Priya"), press(screen.Button, "Archive")}, []string{"Pressed “Priya Nair, Friday, 10:12”"}, "ask them", 400 * time.Millisecond},
		"an app that went":           {[]act.Went{do(askeys.Open, "", "Photoshop")}, nil, "there is no app “Photoshop”", 0},
		"what has no name":           {[]act.Went{{Do: askeys.Press, Kind: screen.Row}}, nil, "that has no name", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				on, mail := desk()
				mail.Inbox = append(mail.Inbox, pretend.Letter{From: "Kim Lee", Subject: "One"}, pretend.Letter{From: "Kim Roy", Subject: "Two"})
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{says("ask them")}}
				w := act.New(on, who, &judge{}, mail.App, "answer Priya that Monday works, in notes, or linear dot app")
				began := time.Now()
				done, err := w.Again(t.Context(), c.way)
				if took := time.Since(began); took > c.most {
					t.Errorf("it took %s, want %s at most", took, c.most)
				}
				equal(t, "done", done, c.done)
				if (err == nil) != (c.why == "") || err != nil && !strings.Contains(err.Error(), c.why) {
					t.Errorf("it ended with %v, want %q", err, c.why)
				}
				if len(who.asked) > 0 != (c.why == "ask them") {
					t.Errorf("asked %q", who.asked)
				}
			})
		})
	}
}

// A row is opened where it was, and nothing is done behind a box.
func TestAskedAgainItLooksWhereItIs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		boxed, opened := false, ""
		app := window(act.App{Name: "Notes"}, "Notes", func() []screen.Item {
			items := []screen.Item{item(0, screen.Row, "Budget, today"), item(0, screen.Text, "open: "+opened)}
			if boxed {
				items = append(items, item(0, screen.Dialog, "Save this note?"), item(3, screen.Button, "Save"))
			}
			return items
		})
		app.Open = func(it screen.Item) { opened = it.Name }
		way := []act.Went{{Do: askeys.Open, Kind: screen.Row, Names: []string{"Budget"}}}
		w := act.New(pretend.New(app), &person{}, nil, app.App, "open the budget")
		if done, err := w.Again(t.Context(), way); err != nil || len(done) != 1 || opened != "Budget, today" {
			t.Errorf("%q, %v, and %q is open", done, err, opened)
		}
		equal(t, "it went", went(w.Went()), []string{"open row Budget, today"})
		boxed, opened = true, ""
		if done, err := w.Again(t.Context(), way); err == nil || !strings.Contains(err.Error(), "a box is in front") || len(done) != 0 || opened != "" {
			t.Errorf("%q, %v, and %q is open; want nothing done behind the box", done, err, opened)
		}
	})
}

// An app may show at once that a mail is opened, and what can be done with it a moment
// later. That is waited for.
func TestAskedAgainItWaitsForWhatComes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var opened time.Time
		app := window(act.App{Name: "Mail"}, "Mail", func() []screen.Item {
			items := []screen.Item{item(0, screen.Row, "Dana Kim, Lunch?")}
			if !opened.IsZero() {
				items = append(items, item(0, screen.Text, "Loading"))
			}
			if !opened.IsZero() && time.Since(opened) > 250*time.Millisecond {
				items = append(items, item(0, screen.Button, "Reply"))
			}
			return items
		})
		app.Press = func(it screen.Item) {
			if opened.IsZero() {
				opened = time.Now()
			}
		}
		w := act.New(pretend.New(app), &person{}, nil, app.App, "reply to Dana")
		done, err := w.Again(t.Context(), []act.Went{{Do: askeys.Press, Kind: screen.Row, Names: []string{"Dana"}}, {Do: askeys.Press, Kind: screen.Button, Names: []string{"Reply"}}})
		if err != nil || len(done) != 2 {
			t.Errorf("done %q, %v; want both", done, err)
		}
	})
}

// What went that way may go so the time after as well, with what the agent did from
// there.
func TestTheWayGoesOnFromThere(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on, mail := desk()
		w := act.New(on, &person{keepOut: []string{"Notes"}}, nil, mail.App, "answer Priya, then open notes")
		if _, err := w.Again(t.Context(), []act.Went{{Do: askeys.Press, Kind: screen.Row, Names: []string{"Priya"}}}); err != nil {
			t.Fatal(err)
		}
		if done, err := w.Again(t.Context(), []act.Went{{Do: askeys.Open, Names: []string{"Notes"}}}); err == nil || len(done) != 1 {
			t.Errorf("done %q, %v: want it opened, as they named it, and not used", done, err)
		}
		// Whoever has it next asks them anew.
		sam := &person{}
		w.For(sam)
		if got := w.Run(t.Context(), screen.List{}, steps(`press "New note"`), nil); got.Next != act.More {
			t.Errorf("%+v, want it pressed once they allow it", got)
		}
		equal(t, "asked for it", sam.may, []string{"Notes"})
		equal(t, "it went", went(w.Went()), []string{"press row Priya Nair, Friday, 10:12", "open Notes", "press button New note"})
	})
}

// It ends where something comes before it, as before any other step.
func TestAKnownWayEndsAsTheySayMore(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on, mail := desk()
		who := &person{still: []func() error{func() error { return nil }, func() error { return errors.New("they said more") }}}
		w := act.New(on, who, nil, mail.App, "answer Priya")
		way := []act.Went{{Do: askeys.Press, Kind: screen.Row, Names: []string{"Priya"}}, {Do: askeys.Press, Kind: screen.Button, Names: []string{"Reply"}}}
		done, err := w.Again(t.Context(), way)
		equal(t, "done", done, []string{"Pressed “Priya Nair, Friday, 10:12”"})
		if err == nil || err.Error() != "they said more" {
			t.Errorf("it ended with %v", err)
		}
		// With no time left nothing is looked for.
		over, end := context.WithCancel(t.Context())
		end()
		if done, err := w.Again(over, way); err == nil || len(done) != 0 {
			t.Errorf("done %q, %v", done, err)
		}
	})
}
