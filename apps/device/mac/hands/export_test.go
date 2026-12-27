//go:build darwin

package hands

import "github.com/LaplacianAI/openarity/apps/device/internal/act"

// Places has apps be looked for in some folders, until undo.
func Places(dirs ...string) (undo func()) {
	was := places
	places = func() []string { return dirs }
	return func() { places = was }
}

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
