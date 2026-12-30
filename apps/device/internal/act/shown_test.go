package act_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

func text(parent int, s string) screen.Item {
	it := item(parent, screen.Text, "")
	it.Value = s
	return it
}

func hinted(says, hint string) screen.Item {
	it := text(0, says)
	it.Hint = hint
	return it
}

// beside is a word of a line, so far from its left.
func beside(says string, x float64) screen.Item {
	it := text(0, says)
	it.X, it.Y, it.W = x, 300, 30
	return it
}

// calm is a judge who finds one thing risky, and no pictures.
type calm struct{}

func (calm) Risky(_ context.Context, _ act.App, button string) (bool, error) {
	return button == "Blorp it", nil
}
func (calm) RiskyAt(context.Context, act.App, []byte) (bool, error) { return false, nil }

// What a page shows as plain words can be pressed by them, by the same rules as a button.
func TestPlainWordsArePressed(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		step, pressed, asked, fails string
	}{
		"an entry of a list":        {`press "Lake House Trip"`, "Lake House Trip", "", ""},
		"by a part of it":           {`press "Trip"`, "Lake House Trip", "", ""},
		"which of two":              {`press "Lake"`, "", "", "“Lake” may be 2 things here: “Lake House Trip”, “Lake Cleaners”. Say all the words of the one you mean"},
		"what deletes is asked for": {`press "Delete chat"`, "Delete chat", "Delete chat", ""},
		"and not by a part":         {`press "chat"`, "", "", "“chat” is only a part of “Delete chat”"},
		"whatever its letters are":  {`press "delete chat"`, "Delete chat", "Delete chat", ""},
		"in two parts too":          {`press "Got it, pay now"`, "Got it, pay now", "Press “Got it, pay now”", ""},
		"by what a judge finds":     {`press "Cabin"`, "Cabin", "Press “Cabin”", ""},
		"a plain word":              {`press "Continue"`, "Continue", "Press “Continue”", ""},
		"what its hint makes of it": {`press "Lakeside"`, "Lakeside", "Press “Lakeside”", ""},
		"what its words are":        {`press "account"`, "", "", "“account” is only a part of “Delete account”"},
		"a word of a line":          {`press "now"`, "now", "Press “now”", ""},
		"what is in a group":        {`press "Card"`, "Card", "Press “Card”", ""},
		"one of two alike":          {`press "Open"`, "", "", "“Open” stands there 2 times: look with picture, and click the one you mean"},
		"what holds a button":       {`press "Your plan"`, "", "", "“Your plan” is not on the screen"},
		"a field gets the cursor":   {`press "Name"`, "Name", "", ""},
		"what is not there":         {`press "Nobody"`, "", "", "“Nobody” is not on the screen"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				pressed, at := "", 0.0
				app := window(act.App{Name: "Chats", Kind: act.Browser}, "Chats", func() []screen.Item {
					moves := text(0, "Now open")
					moves.Y = at
					return []screen.Item{text(0, "Lake House Trip"), text(0, "Lake Cleaners"), text(0, "Delete chat"), text(0, "Got it,"), text(0, "pay now"), hinted("Lakeside", "Delete all"), hinted("Delete account", "Opens settings"), hinted("Cabin", "Blorp it"), text(0, "Continue"), text(0, "Open"), text(0, "Open"), text(0, "Your plan"), item(12, screen.Button, "End plan"), beside("Pay", 0), beside("now", 34), beside("Later", 200), item(0, screen.Group, "Card"), text(17, "Delete photo"), item(0, screen.Button, "Mute"), field(screen.Field, "Name", ""), moves}
				})
				app.Press = func(it screen.Item) { pressed, at = it.Label(), at+50 }
				who := &person{}
				got := run(t, pretend.New(app), who, calm{}, app.App, "open it", c.step)
				if asked := strings.Join(who.asked, "|"); pressed != c.pressed || !strings.Contains(asked, c.asked) || c.asked == "" && asked != "" {
					t.Errorf("pressed %q, asked %q, want %q and %q", pressed, asked, c.pressed, c.asked)
				}
				if (got.Next == act.Failed) != (c.fails != "") || !strings.Contains(got.Text, c.fails) {
					t.Errorf("it says %+v, want %q", got, c.fails)
				}
			})
		})
	}
}

// A box of a form is written anew, and what was in it is told, so that it can be put back. What
// they began to write to somebody, a note, and what is too long to have been shown stay.
func TestAFormIsFilledInAnew(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("word ", 90)
	for name, c := range map[string]struct {
		box, was, want string
		beside         []screen.Item
		unread         bool // its agent was not shown what is there by now
	}{
		"about oneself":         {"About you", "Old words", "New words", []screen.Item{field(screen.Field, "City", "Madurai")}, false},
		"what it did not see":   {"About you", "Old words", "Old words New words", []screen.Item{field(screen.Field, "City", "Madurai")}, true},
		"a comment":             {"Add a comment", "Old words", "Old words New words", []screen.Item{field(screen.Field, "Title", "Friday")}, false},
		"a description":         {"Description", "Old words", "Old words New words", []screen.Item{field(screen.Field, "Title", "Friday")}, false},
		"a message":             {"Message", "Old words", "Old words New words", []screen.Item{field(screen.Field, "Subject", "Friday")}, false},
		"a note":                {"Note", "Old words", "Old words New words", []screen.Item{field(screen.Search, "Search", "")}, false},
		"a letter":              {"Text", "Old words", "Old words New words", []screen.Item{field(screen.Field, "Subject", "Friday"), field(screen.Field, "To", "lee@example.com")}, false},
		"beside a box in front": {"About you", "Old words", "Old words New words", []screen.Item{item(0, screen.Page, "A page"), func() screen.Item { it := field(screen.Field, "City", ""); it.Parent = 1; return it }()}, false},
		"more than it was told": {"About you", long, strings.TrimSpace(long) + " New words", []screen.Item{field(screen.Field, "City", "Madurai")}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				holds := c.was
				app := window(act.App{Name: "Pages"}, "Profile", func() []screen.Item { return append(slices.Clone(c.beside), field(screen.Document, c.box, holds)) })
				app.Write = func(_ screen.Item, s string) { holds = s }
				w := act.New(pretend.New(app), &person{}, nil, app.App, "write it")
				if c.unread {
					holds = "Draft"
				}
				sight, err := w.Look(t.Context(), false)
				if holds = c.was; err != nil {
					t.Fatal(err)
				}
				got := w.Run(t.Context(), sight.List, steps(`type "`+c.box+`" "New words"`), nil)
				if strings.Join(strings.Fields(holds), " ") != c.want || got.Next != act.More {
					t.Errorf("it holds %q, want %q (%+v)", holds, c.want, got)
				}
				if anew := c.want == "New words"; anew != strings.Contains(strings.Join(got.Done, "|"), "in place of “Old words”") {
					t.Errorf("it tells %q", got.Done)
				}
			})
		})
	}
}

// What a search finds comes a moment after its words, and is waited for, though not for long.
func TestWhatASearchFindsIsWaitedFor(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		finds bool
		most  time.Duration
	}{"it finds": {true, 700 * time.Millisecond}, "it finds nothing": {false, 1100 * time.Millisecond}} {
		synctest.Test(t, func(t *testing.T) {
			holds, found := "", "Nothing yet"
			app := window(act.App{Name: "Chats"}, "Chats", func() []screen.Item { return []screen.Item{field(screen.Search, "Search", holds), text(0, found)} })
			on := pretend.New(app)
			app.Write = func(_ screen.Item, s string) {
				holds = s
				if c.finds {
					time.AfterFunc(500*time.Millisecond, func() { on.Change(func() { found = "Lake House Trip" }) })
				}
			}
			w, began := act.New(on, &person{}, nil, app.App, "search for the lake trip"), time.Now()
			w.Run(t.Context(), screen.List{}, steps(`type "Search" "lake"`), nil)
			took := time.Since(began)
			sight, err := w.Look(t.Context(), false)
			if err != nil || strings.Contains(sight.String(), "Lake House Trip") != c.finds || took > c.most {
				t.Errorf("%s: after %s it shows\n%s (%v)", name, took, sight, err)
			}
		})
	}
}

// A list uses its places again, for another entry: a text there is the same only with its words.
func TestATextIsTheSameOnlyWithItsWords(t *testing.T) {
	t.Parallel()
	if a, b := text(0, "Lake House"), text(0, "Lake Cleaners"); act.SameThing(a, b) || !act.SameThing(a, a) {
		t.Error("another entry of a list is taken for the one that was read")
	}
}

// Where a name finds nothing and the agent has a picture, it is told to go by that.
func TestWhatHasNoNameIsClickedInThePicture(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := drawing(t, nil, nil) // the agent was shown a picture there
		if got := d.does(t, `press "The ball"`); got.Next != act.Failed || !strings.Contains(got.Text, "click it where you see it in the picture") {
			t.Errorf("it is told %+v", got)
		}
		none := act.New(d.on, &person{}, nil, d.App, "press the ball")
		if got := none.Run(t.Context(), screen.List{}, steps(`press "The ball"`), nil); strings.Contains(got.Text, "picture") {
			t.Errorf("with no picture it is told %q", got.Text)
		}
	})
}

// A name may be set apart in pieces. Each of them has to be there still as it is pressed.
func TestANameInPiecesIsPressedWithAllOfThem(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		second string // by the time that it is pressed
		asked  string
		moves  bool
	}{
		"as it was":      {"House Trip", "", true},
		"another by now": {"House, deleted", "", false},
	} {
		synctest.Test(t, func(t *testing.T) {
			second, reads, pressed, at := "House Trip", 0, "", 0.0
			app := window(act.App{Name: "Chats", Kind: act.Browser}, "Chats", func() []screen.Item {
				if reads++; reads > 1 {
					second = c.second
				}
				moves := text(0, "Now open")
				moves.Y = at
				return []screen.Item{text(0, "Lake"), text(0, second), moves}
			})
			app.Press = func(it screen.Item) { pressed, at = it.Label(), at+50 }
			who := &person{}
			got := run(t, pretend.New(app), who, calm{}, app.App, "open it", `press "Lake House Trip"`)
			if (pressed != "") != c.moves || len(who.asked) != 0 {
				t.Errorf("%s: pressed %q, asked %q (%+v)", name, pressed, who.asked, got)
			}
		})
	}
}

// Whoever listens is told no number that may open something, and nothing that would be an answer.
func TestTheNamesForAnEar(t *testing.T) {
	t.Parallel()
	app := window(act.App{Name: "Chats"}, "Chats", func() []screen.Item {
		var all []screen.Item
		for _, s := range []string{"Priya Nair", "Code 482 913", "Visa 4417", "Yes", "Send it", "Go ahead", "Cancel", "Room 12", "Sender"} {
			all = append(all, item(0, screen.Button, s))
		}
		return all
	})
	got, err := act.New(pretend.New(app), &person{}, nil, app.App, "").Names(t.Context(), 20)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "it is told", got, []string{"Priya Nair", "Room 12", "Sender"})
}

// What sends may be a sign whose hint alone says so. The question then has the message and who gets it.
func TestASignThatSendsIsAskedAboutWithItsMessage(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app := window(act.App{Name: "Chats"}, "Chats", func() []screen.Item {
			return []screen.Item{field(screen.Field, "To", "Dana"), field(screen.Document, "Message", "Fine."), hinted("➤➤➤", "Send")}
		})
		who := &person{}
		run(t, pretend.New(app), who, calm{}, app.App, "tell Dana", `press "➤➤➤"`)
		equal(t, "asked", who.asked, []string{"“Fine.” Send it to Dana?"})
	})
}
