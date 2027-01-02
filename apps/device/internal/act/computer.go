// Package act does an agent's steps on a computer, and asks the person first
// wherever the rules say so. What a step does is for a system's hands
// (Computer); what may be done, and whether it worked, is decided here, the
// same on every system.
package act

import (
	"context"
	"errors"
	"time"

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
	// Pictures is whether these hands take pictures of windows. Where they take none,
	// nobody is asked about them.
	Pictures() bool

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
	// PressHolding presses it only while it is still the same thing (SameThing), in the
	// same entry where it stands in a list, and each of these is there as it was read
	// (AsRead). It looks at the last moment, and gives ErrChanged where one is not.
	PressHolding(ctx context.Context, app App, it screen.Item, boxes []screen.Item) error
	// Open does what a double click on the item does.
	Open(ctx context.Context, app App, it screen.Item) error
	// Write puts text in a field in place of all but its first keep letters,
	// which are not touched. A line break in it is no press of Return, which in
	// a chat would send.
	Write(ctx context.Context, app App, field screen.Item, keep int, text string) error
	// Blank is whether a field that shows some text holds none: a page may draw its hint
	// in one as if that stood there. To find out the cursor is put in it, and what it holds
	// may be marked for a moment. Nothing is deleted, and nothing is left marked.
	Blank(ctx context.Context, app App, field screen.Item) (bool, error)
	// KeysIn presses keys in a field, by the same rule.
	KeysIn(ctx context.Context, app App, k steps.Keys, field screen.Item, boxes []screen.Item) error
	Keys(ctx context.Context, app App, k steps.Keys) error
	// Shortcut is the command of the app's menus that keys stand for, if there is one.
	// With an error nobody knows, as not all of the menus could be read.
	Shortcut(ctx context.Context, app App, k steps.Keys) (command screen.Item, is bool, err error)
	Scroll(ctx context.Context, app App, up bool) error
	// Scrolls is whether the window says of something in it that it does, as a list or a web page. A
	// turn of the wheel on anything else may change that, as a map or a number.
	Scrolls(ctx context.Context, app App) (bool, error)
	// Back goes back to what the app showed before, as its own way to do that does.
	Back(ctx context.Context, app App) error

	// Apps are all apps that are installed, wherever they lie, by the names the system
	// shows for them. The one in front goes by the same (App.Name).
	Apps(ctx context.Context) ([]string, error)
	// Running are the apps that are open now, those in front of others or not. Nothing comes to the front.
	Running(ctx context.Context) ([]App, error)
	// Launch opens one of these, or brings it to the front, and gives it as it runs.
	// One that is never touched (Locked) it leaves alone.
	Launch(ctx context.Context, name string) (App, error)
	// Browse opens an address, in app when that is a browser, else in the
	// browser the person uses.
	Browse(ctx context.Context, address string, app App) error

	// Bare is whether the app's window tells nothing of what is in it (Bare). That is all that
	// is known of an app before its person lets it be used.
	Bare(ctx context.Context, app App) (bool, error)
	// See is the app's front window as it looks, and nothing else, also where something lies on
	// it. It is ErrNoLeave where the system has to allow that first, and ErrNoPicture where it
	// has none.
	// Where of is given, it is the first from the front that this is true of: what a window has open over
	// it, such as what a field suggests, may be one of its own.
	See(ctx context.Context, app App, of func(Picture) bool) (Picture, error)
	// Mouse does something with the mouse, in the app in front, and puts the pointer back.
	Mouse(ctx context.Context, app App, m Mouse) error
	// Rests is how long the person has left the mouse and the keys alone. What these hands
	// do with them does not count.
	Rests(ctx context.Context) (time.Duration, error)
}

// SameThing is whether something still goes by what it was called. A row and a box in
// front are called after what is in them, and a command's Hint is its keys. All hands go
// by it before they press (Computer.PressHolding).
func SameThing(was, now screen.Item) bool {
	switch {
	case was.Kind != now.Kind:
		return false
	case was.Kind == screen.Row || was.Kind == screen.Dialog:
		return true
	case was.Kind == screen.Command:
		return screen.SameName(was.Name, now.Name)
	}
	if (was.Kind == screen.Text || was.Kind == screen.Heading) && !words.Same(was.Value, now.Value) { // a list shows another there by now
		return false
	}
	return screen.SameName(was.Name, now.Name) && screen.SameName(was.Hint, now.Hint)
}

// AsRead is whether a box is as it was read: the same one, with the same text, spaces
// aside, and ticked or not as it was. All hands go by it (Computer.PressHolding).
func AsRead(was, now screen.Item) bool {
	return SameThing(was, now) && words.Same(was.Lines, now.Lines) && words.Same(was.Value, now.Value) && was.State == now.State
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

// Covering is whose window lies on top of a place where something was to be done with the mouse.
type Covering uint8

const (
	ByAnyone  Covering = iota // the system does not tell
	ByAnother                 // another app's
	ByItself                  // one more of the same app
	ByUs                      // the one in which they talk with their agents
)

// Covered is that nothing was done at a place, as another window gets what is done there, and what to do about it.
func Covered(by Covering) Held {
	const on = "another window lies on top of that place, "
	const again = "so nothing was done: look again, or do it by name"
	switch by {
	case ByItself:
		return on + "one of the same app, so nothing was done. If it is a list or a menu, choose in it by name or with the keys, or close it with esc. Else look again"
	case ByUs:
		return on + "the one in which they talk with you, so nothing was done. Do it by name or with the keys, or scroll so that it is elsewhere"
	case ByAnother:
		return on + "one of another app, " + again
	case ByAnyone:
	}
	return on + again
}

func isHeld(err error) bool {
	var h Held
	return errors.As(err, &h)
}
