// Package act does an agent's steps on a computer, and asks the person first
// wherever the rules say so. What a step does is for a system's hands
// (Computer); what may be done, and whether it worked, is decided here, the
// same on every system.
package act

import (
	"context"
	"errors"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// AppKind is what the rules need to know of an app, as its system does.
type AppKind uint8

const (
	Plain   AppKind = iota
	Browser         // shows web pages, and opens addresses
	Files           // lists files and folders: the Finder on a Mac
	Locked          // never read or touched: passwords, the system's settings
)

// App is a program with a window.
type App struct {
	PID  int
	Name string // as the person knows it
	Kind AppKind
}

// Computer is one system's hands. They read the window in front of an app, or
// do one thing to it; they decide nothing and ask nobody. An item they are
// handed is one they read. Several goroutines may use them: they do one thing at a
// time.
type Computer interface {
	// Front is the app in front of the person.
	Front(ctx context.Context) (App, error)
	// Read is the app's front window, or ErrNoWindow. A field that says who gets
	// a mail holds all who were entered there, also where the program shows them
	// as things of their own.
	Read(ctx context.Context, app App) (screen.View, error)
	Menus(ctx context.Context, app App) (screen.Menus, error)
	// Page is what a web page in a window is: its address, whether all of it is
	// there, and its words, a line each.
	Page(ctx context.Context, app App, page screen.Item) (Page, error)

	// Press does what a click on the item does. On a field it puts the cursor
	// there. A row it only picks, and never clicks: what some lists do at a
	// click is asked about when it is opened.
	Press(ctx context.Context, app App, it screen.Item) error
	// PressHolding presses it only while each of these is there as it was read:
	// a box with what it held, spaces aside, a checkbox on or off. It looks at the
	// last moment, and gives ErrChanged where one is not.
	PressHolding(ctx context.Context, app App, it screen.Item, boxes []screen.Item) error
	// Open does what a double click on the item does.
	Open(ctx context.Context, app App, it screen.Item) error
	// Write puts text in a field in place of all but its first keep letters,
	// which are not touched. A line break in it is no press of Return, which in
	// a chat would send.
	Write(ctx context.Context, app App, field screen.Item, keep int, text string) error
	// KeysIn presses keys in a field, by the same rule.
	KeysIn(ctx context.Context, app App, k steps.Keys, field screen.Item, boxes []screen.Item) error
	Keys(ctx context.Context, app App, k steps.Keys) error
	// Shortcut is the command of the app's menus that keys stand for.
	Shortcut(ctx context.Context, app App, k steps.Keys) (screen.Item, bool)
	Scroll(ctx context.Context, app App, up bool) error
	// Back goes back to what the app showed before, as its own way to do that does.
	Back(ctx context.Context, app App) error

	// Installed is an app by the name a person gives it, as the system names it.
	Installed(name string) (string, bool)
	// Launch opens an app, or brings it to the front, by the name Installed gave.
	Launch(ctx context.Context, name string) error
	// Browse opens an address, in app when that is a browser, else in the
	// browser the person uses.
	Browse(ctx context.Context, address string, app App) error
}

// AsRead is whether a box is as it was read: its text, spaces aside, and whether it
// is ticked. All hands go by it (Computer.PressHolding).
func AsRead(was, now screen.Item) bool {
	return words.Same(was.Lines, now.Lines) && words.Same(was.Value, now.Value) && was.State == now.State
}

// Page is a web page, as its browser tells of it.
type Page struct {
	Address string
	Loaded  bool
	Words   string
}

var (
	// ErrNoWindow is an app that is open and shows no window.
	ErrNoWindow = errors.New("it has no window open")
	// ErrChanged is text that is no longer what it was when it was agreed to, and
	// so nothing was done. Any other error of a press or of keys leaves that open.
	ErrChanged = errors.New("the words changed at the last moment")
)

// Held is why nothing was done: something came before it at the last moment
// (Person.Still), or nobody has to answer the question about it any more.
type Held string

func (h Held) Error() string { return string(h) }

func isHeld(err error) bool {
	var h Held
	return errors.As(err, &h)
}
