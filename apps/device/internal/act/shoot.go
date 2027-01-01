package act

import (
	"context"
	"errors"
	"fmt"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Shoot is a window as it looks and what it says, with nobody at work in it: for the last while of
// the screen. It is an error for an app that agents may not see, for one that nobody works in, and
// for a private window. A password in it is painted over.
func Shoot(ctx context.Context, on Computer, app App, sees func(App) bool) (title string, says []string, p Picture, err error) {
	w := New(on, viewer{sees}, nil, app, "")
	v, err := w.look(ctx)
	if err != nil {
		return "", nil, p, err
	}
	p, err = w.picture(ctx)
	// What it shows comes first: the model is told the start of it alone.
	return v.Title(), append(v.Texts(saysMost), v.Names(saysMost)...), p, err
}

// saysMost is how many names of a window are kept to find it by.
const saysMost = 300

// viewer is the person where their window is only looked at. They are never asked anything.
type viewer struct{ sees func(App) bool }

func (v viewer) MayUse(_ context.Context, app App, _ bool) (bool, error) { return v.sees(app), nil }
func (v viewer) MaySee(_ context.Context, app App, _ bool) (bool, error) { return v.sees(app), nil }
func (v viewer) Uses(app App) bool                                       { return v.sees(app) }
func (v viewer) Sees(app App) bool                                       { return v.sees(app) }
func (viewer) Ask(context.Context, Question, <-chan Question) (Answer, error) {
	return Answer{}, nil
}
func (viewer) Still(context.Context) error { return Held("it is only looked at") }
func (viewer) Did(string)                  {}
func (viewer) NoPictures()                 {}
func (viewer) Waits(App, bool)             {}
func (viewer) Aims(Mouse)                  {}

var (
	// ErrClosed is an app that is not open, and ErrMute one that names nothing in its window: what changes
	// there nobody can tell without a picture. ErrSlow is one that did not tell all of it in time. By half of it
	// things would come and go that are there all along.
	ErrClosed = errors.New("it is not open")
	ErrMute   = errors.New("its window does not say what is in it")
	ErrSlow   = errors.New("its window is too slow to say what is in it")
)

// Lines is what the window of an app says, a line for each thing and its title first, wherever it lies: also
// behind others. app is the one that goes by that name, as far as it is known.
// Nothing is touched and nobody is asked. It is an error for one that agents may not use (Unusable), for a
// private window, and for an app that is closed.
func Lines(ctx context.Context, on Computer, name string, uses func(App) bool) (app App, lines []string, err error) {
	if untouchable(App{Name: name}) {
		return app, nil, errNever(name)
	}
	all, err := on.Running(ctx)
	if err != nil {
		return app, nil, err
	}
	app, is := amongOpen(all, name)
	switch {
	case !is:
		return app, nil, fmt.Errorf("%s: %w", name, ErrClosed)
	case untouchable(app):
		return app, nil, errNever(app.Name)
	case !uses(app):
		return app, nil, NotAllowedError(app.Name)
	}
	v, err := on.Read(ctx, app)
	switch {
	case err != nil:
		return app, nil, fmt.Errorf("%s: %w", app.Name, err)
	case private(v):
		return app, nil, errPrivate
	case !uses(app): // they said no while it was read
		return app, nil, NotAllowedError(app.Name)
	case v.Cut():
		return app, nil, fmt.Errorf("%s: %w", app.Name, ErrSlow)
	}
	if lines = v.Lines(); len(lines) < 2 { // its title alone
		return app, nil, fmt.Errorf("%s: %w", app.Name, ErrMute)
	}
	return app, lines, nil
}

// amongOpen is the one of some apps that goes by a name: by all of it first.
func amongOpen(all []App, name string) (app App, is bool) {
	best := words.Ending - 1
	for _, a := range all {
		if a.Name == name {
			return a, true
		}
		if how := words.Calls(a.Name, name); how > best {
			app, is, best = a, true, how
		}
	}
	return app, is
}

// NotAllowedError is that they do not let agents use an app, by its name. They may still.
type NotAllowedError string

func (e NotAllowedError) Error() string { return "agents may not use " + string(e) }

// Unusable is whether an error is that agents may not work in an app, now or ever.
func Unusable(err error) bool {
	var never unusableError
	var no NotAllowedError
	return errors.As(err, &never) || errors.As(err, &no)
}
