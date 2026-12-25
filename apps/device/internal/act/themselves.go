package act

import "context"

// What a person has done to the app in front by a word of their own needs no yes,
// and nothing is read for it. An app that is never touched is not touched by that
// either.

// Scroll scrolls the app in front of them.
func Scroll(ctx context.Context, on Computer, up bool) error {
	return inFront(ctx, on, func(app App) error { return on.Scroll(ctx, app, up) })
}

// Back has the app in front of them go back.
func Back(ctx context.Context, on Computer) error {
	return inFront(ctx, on, func(app App) error { return on.Back(ctx, app) })
}

func inFront(ctx context.Context, on Computer, do func(App) error) error {
	app, err := on.Front(ctx)
	if err != nil {
		return err
	}
	if untouchable(app) {
		return errNever(app.Name)
	}
	return do(app)
}
