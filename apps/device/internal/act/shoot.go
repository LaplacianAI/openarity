package act

import "context"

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
