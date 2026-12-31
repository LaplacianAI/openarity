//go:build darwin

package hands

import (
	"context"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// Places has apps be looked for in some folders and, by macOS's search, at some paths,
// until undo.
func Places(dirs, others []string) (undo func()) {
	was, others0 := places, elsewhere
	places, elsewhere = func() []string { return dirs }, func(context.Context) []string { return others }
	return func() { places, elsewhere = was, others0 }
}

// Pick is which of some windows, from the front, is the one of an app. Each is x, y, wide and high.
func Pick(of func(act.Picture) bool, all ...[4]float64) int {
	frames := make([]frame, len(all))
	for i, r := range all {
		frames[i] = frame{r[0], r[1], r[2], r[3]}
	}
	return pick(frames, of)
}

// Every is all of an app's menus, as they are read to find what keys stand for.
func (h *Hands) Every(ctx context.Context, app act.App) (screen.Menus, error) {
	return menus(ctx, app, true)
}

// Inner is whether an app at a path is a part of another, or kept by one for itself.
func Inner(path string) bool { return inner.MatchString(path) }

// Traits is what an app is known by from where it lies: whether it opens web
// addresses, and whether it is asked to tell what is on its pages.
func Traits(path string) (browses, silent bool) {
	t := New().traits(path)
	return t.browses, t.silent
}

// Kind is what an app is by the name macOS has for it, and by where it lies.
func Kind(id, path string) act.AppKind { return New().kind(id, path) }

// Front is what an app in front with this number and name for macOS is taken for.
func Front(pid int, id string) act.AppKind { return New().kindOf(pid, id, "") }

// Passes is whether what is in front may be passed over for the app behind it.
func Passes(id string) bool { return passes(id) }

// CutShort is what is said of a reading that is not all of a window.
func CutShort() error {
	r := &reading{}
	r.of.cut = 1
	return r.whole()
}

// WindowIn has windows read for so long at most, until undo.
func WindowIn(d time.Duration) (undo func()) {
	was := windowIn
	windowIn = d
	return func() { windowIn = was }
}

// Slow has a window that is known to be slow be read for so long, and be taken for that so long, until undo.
func Slow(glance, again time.Duration) (undo func()) {
	was, was2 := glancesIn, againIn
	glancesIn, againIn = glance, again
	return func() { glancesIn, againIn = was, was2 }
}

// Titled is the front window of an app as macOS lists it.
func Titled(app act.App) (screen.View, error) { return named(app, errStuck) }
