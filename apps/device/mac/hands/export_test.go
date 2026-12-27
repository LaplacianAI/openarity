//go:build darwin

package hands

import (
	"context"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// Places has apps be looked for in some folders and, by macOS's search, at some paths,
// until undo.
func Places(dirs, others []string) (undo func()) {
	was, others0 := places, elsewhere
	places, elsewhere = func() []string { return dirs }, func(context.Context) []string { return others }
	return func() { places, elsewhere = was, others0 }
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

// CutShort is what is said of a reading that is not all of a window.
func CutShort() error {
	r := &reading{}
	r.of.cut = 1
	return r.whole()
}
