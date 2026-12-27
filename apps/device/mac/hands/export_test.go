//go:build darwin

package hands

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

// Never is whether an app is not touched, by the name macOS has for it.
func Never(id string) bool { return never.MatchString(id) }
