package act_test

import (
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
		"and not in two parts":      {`press "Got it, pay now"`, "", "", "only a part of"},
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
					return []screen.Item{text(0, "Lake House Trip"), text(0, "Lake Cleaners"), text(0, "Delete chat"), text(0, "Got it,"), text(0, "pay now"), item(0, screen.Button, "Mute"), field(screen.Field, "Name", ""), moves}
				})
				app.Press = func(it screen.Item) { pressed, at = it.Label(), at+50 }
				who := &person{}
				got := run(t, pretend.New(app), who, nil, app.App, "open it", c.step)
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
	}{
		"about oneself":         {"About you", "Old words", "New words", []screen.Item{field(screen.Field, "City", "Madurai")}},
		"a message":             {"Message", "Old words", "Old words New words", []screen.Item{field(screen.Field, "Subject", "Friday")}},
		"a note":                {"Note", "Old words", "Old words New words", []screen.Item{field(screen.Search, "Search", "")}},
		"a letter":              {"Text", "Old words", "Old words New words", []screen.Item{field(screen.Field, "Subject", "Friday"), field(screen.Field, "To", "lee@example.com")}},
		"beside a box in front": {"About you", "Old words", "Old words New words", []screen.Item{item(0, screen.Page, "A page"), func() screen.Item { it := field(screen.Field, "City", ""); it.Parent = 1; return it }()}},
		"more than it was told": {"About you", long, strings.TrimSpace(long) + " New words", []screen.Item{field(screen.Field, "City", "Madurai")}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				holds := c.was
				app := window(act.App{Name: "Pages"}, "Profile", func() []screen.Item { return append(slices.Clone(c.beside), field(screen.Document, c.box, holds)) })
				app.Write = func(_ screen.Item, s string) { holds = s }
				got := run(t, pretend.New(app), &person{}, nil, app.App, "write it", `type "`+c.box+`" "New words"`)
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
