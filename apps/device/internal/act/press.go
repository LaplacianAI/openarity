package act

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

const (
	scrollsIn = 1500 * time.Millisecond // a window, until it shows that it scrolled
	opensIn   = 3 * time.Second         // a file, until its app is in front
)

// deed is one thing done to an app: pressing an item of its window, choosing a
// command of its menus, or pressing keys, in a field or wherever they go.
type deed struct {
	it   screen.Item // none for keys that go wherever they go
	keys steps.Keys  // none where the item is pressed
	what string      // it, once it is done: "Pressed “Send”"
	why  string      // what keys do, as an agent says, where no menu tells it
}

// byKeys is whether keys are pressed, and not the item.
func (d deed) byKeys() bool { return d.keys.Key != "" }

// inWindow is whether it is about an item of the window, which may move or go.
func (d deed) inWindow() bool { return d.it.Kind != "" && d.it.Kind != screen.Command }

// press presses an item, asking first where the rules say so, or where that
// sends what was typed. A Reply opens a box for one, and later sends it.
func (w *Worker) press(ctx context.Context, v screen.View, it screen.Item) error {
	d := deed{it: it, what: "Pressed " + called(it)}
	if w.goes(v, d).sends() {
		return w.agree(ctx, d)
	}
	if w.asksAbout(ctx, it) {
		d.what += where(v, it)
		return w.agree(ctx, d)
	}
	got, err := w.carry(ctx, v, d, showsIn, nil)
	if err != nil {
		return err
	}
	w.opened(it, got.view)
	w.did(d.what + got.unseen())
	return got.then
}

// asksAbout is asks for an item. Of one that only shows something the judge is
// told everything it goes by, and any of that may be what it does.
func (w *Worker) asksAbout(ctx context.Context, it screen.Item) bool {
	r := pressing(it, w.allSaid())
	if !it.Kind.Shows() {
		return w.asks(ctx, r, it.Label())
	}
	return slices.ContainsFunc(it.Words(), func(name string) bool { return w.asks(ctx, r, name) })
}

// asks is whether to ask about pressing something. The rules decide first.
// Where they know nothing the judge does, and without one, or when it cannot
// be reached, the person is asked.
func (w *Worker) asks(ctx context.Context, r rule, button string) bool {
	if r != unsure || w.judge == nil {
		return r != free
	}
	risky, err := w.judge.Risky(ctx, w.app, button)
	return risky || err != nil
}

// carry does a deed and waits for what it brings. What of the window has to be
// as v has it to the last moment is in stays: after a yes, all it was given to.
func (w *Worker) carry(ctx context.Context, v screen.View, d deed, most time.Duration, stays []screen.Item) (brought, error) {
	inField := d.byKeys() && d.inWindow()
	if !d.byKeys() {
		stays = append(stays, d.it.With...) // all of the words it was called by
	}
	return w.act(ctx, v, wait{most: most, leads: !inField}, func() error {
		switch {
		case inField:
			return w.on.KeysIn(ctx, w.app, d.keys, d.it, append(stays, d.it))
		case d.byKeys():
			return w.on.Keys(ctx, w.app, d.keys)
		case len(stays) > 0:
			return w.on.PressHolding(ctx, w.app, d.it, stays)
		}
		return w.on.Press(ctx, w.app, d.it)
	})
}

// open opens a row of a list, as a double click does. Anything else that can
// be opened is pressed, by the rules for that.
func (w *Worker) open(ctx context.Context, v screen.View, it screen.Item) error {
	if it.Kind != screen.Row {
		return w.press(ctx, v, it)
	}
	name := quote(head(it.Label()))
	asked := opening(it.Label(), w.allSaid(), w.app.Kind == Files) != free
	if asked {
		q := Question{Text: "Open " + name + "?", Yes: "Open", Item: it}
		if running(it.Label(), w.app.Kind == Files) {
			q.Text = name + " runs or installs something. Open it?"
		}
		about := []string{q.Text, w.app.Name, it.Label()}
		if w.app.Kind == Files { // another folder may have one of that name
			about = append(about, v.Title())
		}
		q.about = strings.Join(about, "\x00")
		if err := w.once(ctx, q); err != nil {
			return err
		}
		var err error
		if v, it, err = w.again(ctx, it); err != nil {
			return err
		}
	}
	until := wait{most: showsIn, leads: true}
	if w.app.Kind == Files {
		// A list of files marks the one that is opened at once, and shows it
		// later: in its own window, which then has another title, or in
		// another app.
		until.most, until.enough = opensIn, func(now screen.View) bool { return now.Title() != v.Title() }
	}
	got, err := w.act(ctx, v, until, func() error { return w.on.Open(ctx, w.app, it) })
	switch {
	case err != nil && asked && !isHeld(err):
		w.did("Opened " + name + got.unseen())
		return fmt.Errorf("%w (%w). %s", errUnknown, err, onlyOnce)
	case err != nil:
		return err
	}
	if !got.changed && got.then == nil {
		return fmt.Errorf("opening %s changed nothing that can be seen", name)
	}
	w.opened(it, got.view)
	w.did("Opened " + name + got.unseen())
	return got.then
}

// opened keeps whose mail or chat an item of a list brought up, so that a
// question about sending can name them.
func (w *Worker) opened(it screen.Item, after screen.View) {
	who := head(it.Label())
	if it.Kind != screen.Row && who == it.Label() {
		return // a button, as Reply is
	}
	*w.whose = whose{app: w.app}
	if after.Headed(who) {
		w.whose.name = who
	}
}

// menu runs a command of the app's menus, named by its path.
func (w *Worker) menu(ctx context.Context, path string) error {
	v, err := w.reach(ctx)
	if err != nil {
		return err
	}
	m, err := w.on.Menus(ctx, w.app)
	if err != nil {
		return err
	}
	command, menu, ok := m.Find(path)
	if !ok {
		return fmt.Errorf("%s has no menu command %s", w.app.Name, quote(path))
	}
	if !command.Enabled {
		return fmt.Errorf("%s is greyed out", quote(command.Name))
	}
	r := pressing(command, w.allSaid())
	if (menu == "Go" || menu == "View") && !danger.MatchString(command.Name) {
		r = free // these move about, or change how things look
	}
	return w.either(ctx, v, r, deed{it: command, what: "Chose " + quote(command.Name)})
}

// sameEverywhere are shortcuts that do the same wherever they are taken: undo, redo, copy, cut, paste, select all
// and going to a folder. A page or a drawing takes them before the menu does, and has an undo of its own. So
// they are pressed as keys. Of any other a page may make what it likes, such as to send, and nobody would be
// asked: these go by the command of the menu, which has a name.
var sameEverywhere = []steps.Keys{
	{Key: "z", Mods: steps.Main},
	{Key: "z", Mods: steps.Main | steps.Shift},
	{Key: "c", Mods: steps.Main},
	{Key: "x", Mods: steps.Main},
	{Key: "v", Mods: steps.Main},
	{Key: "a", Mods: steps.Main},
	{Key: "g", Mods: steps.Main | steps.Shift},
}

// keys presses a shortcut or a single key. Return goes to the field that was
// typed in last, or the one with the cursor, and is asked about as it is there.
//
// Where a window tells nothing, and no menu says what keys do, the agent does. Its words are shown in
// the question. They free a letter alone from it, as a drawing has one for each tool: what a letter
// does there can be undone. A key such as delete, or a shortcut, they never free, nor any key where the window
// has names that were not read in time: a page may send with a letter.
func (w *Worker) keys(ctx context.Context, s, why string) error {
	k, ok := steps.ParseKeys(s)
	if !ok {
		return fmt.Errorf("%s is no key and no shortcut", quote(s))
	}
	v, err := w.reach(ctx)
	if err != nil {
		return err
	}
	command, ok, err := w.on.Shortcut(ctx, w.app, k)
	switch {
	case err != nil && !k.Moves():
		return fmt.Errorf("nobody can tell what %s does there, so it was not pressed: %w", k, err)
	case ok:
		r, d := pressingKeys(k, command.Name, w.allSaid()), deed{it: command, what: "Pressed " + k.String() + ", " + quote(command.Name)}
		if r == free && slices.Contains(sameEverywhere, k) {
			d.it, d.keys = screen.Item{}, k
		}
		return w.either(ctx, v, r, d)
	}
	if at := w.cursor(v); k.Key == "return" && at >= 0 {
		return w.enter(ctx, v[at], k)
	}
	d, r := deed{keys: k, what: "Pressed " + k.String()}, pressingKeys(k, "", w.allSaid())
	if why != "" && r != free && Bare(v) && w.cursor(v) < 0 && w.who.Sees(w.app) { // in a field a letter is one
		d.why, d.what = why, d.what+", "+quote(why)
		if !v.Cut() && k.Mods == 0 && utf8.RuneCountInString(k.Key) == 1 && !w.asks(ctx, pressing(screen.Item{Kind: screen.Button, Name: why}, w.allSaid()), why) {
			r = free
		}
	}
	return w.either(ctx, v, r, d)
}

// cursor is the place of the field that keys go to, or -1.
func (w *Worker) cursor(v screen.View) int {
	if n := len(w.typed); n > 0 {
		if at := w.place(v, w.typed[n-1]); at >= 0 {
			return at
		}
	}
	return slices.IndexFunc(v, func(t screen.Item) bool { return t.Focused && t.Kind.TakesText() })
}

// either does a deed to the app as a whole, asking first where the rule says
// so.
func (w *Worker) either(ctx context.Context, v screen.View, r rule, d deed) error {
	if r != free {
		return w.agree(ctx, d)
	}
	got, err := w.carry(ctx, v, d, showsIn, nil)
	if err != nil {
		return err
	}
	w.did(d.what + got.unseen())
	return got.then
}

// reach is the window that menus and keys work on. An app with none open can
// be worked by them all the same; one whose window is not looked at cannot.
func (w *Worker) reach(ctx context.Context) (screen.View, error) {
	v, err := w.look(ctx)
	if errors.Is(err, ErrNoWindow) {
		err = nil
	}
	return v, err
}

func (w *Worker) scroll(ctx context.Context, up bool) error {
	v, err := w.look(ctx)
	if err != nil {
		return err
	}
	began, most := time.Now(), scrollsIn
	var before *Picture
	var byItself alive
	if w.on.Pictures() && w.who.Sees(w.app) {
		first, err := w.picture(ctx)
		if errors.Is(err, ErrNoLeave) {
			w.who.NoPictures()
		}
		if err := pause(ctx, 10*lookEvery); err != nil { // a sign that turns is to be seen in another place
			return err
		}
		if p, err2 := w.picture(ctx); err == nil && err2 == nil {
			before, byItself, most = &p, lives(first, p), showsIn // it tells sooner than names, which a page may tell late or never
		}
	}
	got, err := w.act(ctx, v, wait{most: most}, func() error { return w.on.Scroll(ctx, w.app, up) })
	if err != nil {
		return err
	}
	if !got.changed && got.then == nil && before != nil {
		if w.otherThan(ctx, *before, byItself) {
			got.changed = true
		} else if got.changed, got.then, err = w.wheels(ctx, v, up, byItself, began); err != nil {
			return err
		}
	}
	if !got.changed && got.then == nil {
		if v.Cut() {
			w.did("Scrolled, and nothing moved that can be seen")
			return nil
		}
		w.did("Scrolled, and it goes no further")
		return nil
	}
	w.did("Scrolled")
	return got.then
}
