// Package screen is what a person sees on a computer, in the same words on
// every system: items, each with a kind, a name and a place. A system's hands
// read it, on a Mac from Accessibility; everything that thinks sees only this.
package screen

import (
	"cmp"
	"hash/maphash"
	"iter"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Kind is what an item is.
type Kind string

const (
	Window   Kind = "window"
	Dialog   Kind = "dialog" // a box in front of its window: a sheet, an alert
	Page     Kind = "page"   // a web page
	Button   Kind = "button"
	Link     Kind = "link"
	Checkbox Kind = "checkbox"
	Choice   Kind = "choice" // one of several, as a radio button
	Row      Kind = "row"    // a line of a list that can be picked
	Field    Kind = "text field"
	Search   Kind = "search field"
	Password Kind = "password field"
	Document Kind = "document" // text of many lines: a note, a message being written
	Text     Kind = "text"
	Heading  Kind = "heading"
	Image    Kind = "image"
	MenuName Kind = "menu name" // a menu's name in the menu bar
	Menu     Kind = "menu"
	Command  Kind = "menu item"
	Group    Kind = "group" // holds other items, and does nothing itself
)

// TakesText is whether something can be typed in it.
func (k Kind) TakesText() bool {
	return k == Field || k == Search || k == Password || k == Document
}

// Usable is whether a person can do something with it.
func (k Kind) Usable() bool {
	switch k {
	case Button, Link, Checkbox, Choice, Row, Command:
		return true
	case Field, Search, Password, Document:
		return true
	case Window, Dialog, Page, Text, Heading, Image, MenuName, Menu, Group:
	}
	return false
}

// State is whether a checkbox or a choice is on.
type State uint8

const (
	Neither State = iota
	Off
	On
)

// Item is one thing on the screen.
type Item struct {
	Kind  Kind
	Name  string // what it is called
	Value string // what it holds or shows. Never that of a password field
	Hint  string // what it says of itself where it has no name
	Lines string // a document's text with its line breaks, which Value lacks
	State State

	Enabled, Focused bool

	// Where it is, in points of the screen from its top left.
	X, Y, W, H float64
	// Parent is the place in the view of what it is in; -1 for a window.
	Parent int
	// Ref is the system's own hold on it, for its hands alone.
	Ref any
}

// Label is what a person would call it.
func (t Item) Label() string {
	if t.Kind.TakesText() && t.Name == "" && t.Hint == "" {
		return "text field" // what it holds is not its name
	}
	return cmp.Or(t.Name, t.Hint, t.Value)
}

// Says is what an item that only shows something says.
func (t Item) Says() string { return cmp.Or(t.Value, t.Name) }

// SameAs is whether two items are one, which has not moved.
func (t Item) SameAs(o Item) bool {
	return t.Kind == o.Kind && t.Label() == o.Label() && math.Abs(t.X-o.X) < 3 && math.Abs(t.Y-o.Y) < 3
}

// View is one window as it was read: its items in reading order, each after
// the one it is in. The first is the window itself.
type View []Item

// New makes a view of what hands read. A row is named after the words in it.
func New(items []Item) View {
	v := View(items)
	v.nameRows()
	return v
}

// Title is the window's name.
func (v View) Title() string {
	if len(v) == 0 {
		return ""
	}
	return v[0].Name
}

var seed = maphash.MakeSeed()

// Mark differs between two views when what they show does. Where the cursor is
// makes no difference: it moves before what is typed there arrives.
func (v View) Mark() uint64 {
	var h maphash.Hash
	h.SetSeed(seed)
	for _, t := range v {
		for _, s := range []string{string(t.Kind), t.Name, t.Value} {
			_, _ = h.WriteString(s)
			_ = h.WriteByte(0)
		}
		_, _ = h.WriteString(strconv.Itoa(int(t.X)))
		_ = h.WriteByte(',')
		_, _ = h.WriteString(strconv.Itoa(int(t.Y)))
		_ = h.WriteByte(byte(t.State)<<1 | flag(t.Enabled))
	}
	return h.Sum64()
}

func flag(on bool) byte {
	if on {
		return 1
	}
	return 0
}

// First is the place of the first item of a kind, or -1.
func (v View) First(k Kind) int {
	return slices.IndexFunc(v, func(t Item) bool { return t.Kind == k })
}

// around goes from an item outwards, through all it is in. An item comes
// after what it is in; one that says otherwise is in nothing.
func (v View) around(i int) iter.Seq[int] {
	return func(yield func(int) bool) {
		for yield(i) {
			p := v[i].Parent
			if p < 0 || p >= i {
				return
			}
			i = p
		}
	}
}

// in is the place of the nearest item of a kind that i is, or is in; or -1.
func (v View) in(i int, k Kind) int {
	for p := range v.around(i) {
		if v[p].Kind == k {
			return p
		}
	}
	return -1
}

// Inside is whether item i is box, or in it.
func (v View) Inside(i, box int) bool {
	for p := range v.around(i) {
		if p == box {
			return true
		}
	}
	return false
}

// Usable is the places of the items a person can use now, each once: of two
// with one name, in one row or in none, only the first can be told from the
// other.
func (v View) Usable() []int {
	type one struct {
		kind  Kind
		label string
		row   int
	}
	var out []int
	seen := map[one]bool{}
	for i, t := range v {
		if !t.Kind.Usable() || !t.Enabled || t.Label() == "" || t.W < 2 || t.H < 2 {
			continue
		}
		row := -1
		if t.Kind != Row {
			row = v.in(i, Row)
		}
		if t.Kind.TakesText() && !t.Focused && row >= 0 && v.in(i, Page) < 0 {
			continue // a file's name in a list, not something to fill in
		}
		if key := (one{t.Kind, t.Label(), row}); !seen[key] {
			seen[key] = true
			out = append(out, i)
		}
	}
	return out
}

// Named finds the item with a name: the whole of it, or else the only one
// that starts with it, or that holds it. takesText is whether something is to
// be typed in it.
func (v View) Named(name string, takesText bool) (Item, bool) {
	var all []Item
	for _, i := range v.Usable() {
		if v[i].Kind.TakesText() == takesText {
			all = append(all, v[i])
		}
	}
	want := strings.ToLower(words.Plain(name))
	for _, fits := range []func(label string) bool{
		func(l string) bool { return l == want },
		func(l string) bool { return strings.HasPrefix(l, want) },
		func(l string) bool { return strings.Contains(l, want) },
	} {
		got := slices.DeleteFunc(slices.Clone(all), func(t Item) bool { return !fits(strings.ToLower(words.Plain(t.Label()))) })
		if len(got) == 1 || len(got) > 1 && want == strings.ToLower(words.Plain(got[0].Label())) {
			return got[0], true
		}
	}
	if takesText && len(all) == 1 {
		return all[0], true // the only place to type
	}
	return Item{}, false
}

// Again finds an item of an earlier view in this one, wherever it has moved
// to: of several with its name, the nearest.
func (v View) Again(t Item) (Item, bool) {
	best, far := -1, math.MaxFloat64
	for i, o := range v {
		if o.Kind == t.Kind && o.Enabled && o.Label() == t.Label() {
			if d := math.Hypot(o.X-t.X, o.Y-t.Y); d < far {
				best, far = i, d
			}
		}
	}
	if best < 0 {
		return Item{}, false
	}
	return v[best], true
}

// Nameless is whether a window shows next to nothing by name, as a drawing, a
// map or a game does. What a browser has around its page does not count.
func (v View) Nameless() bool {
	paged, n := v.First(Page) >= 0, 0
	for i, t := range v {
		counts := t.Kind == Text || t.Kind.Usable() && t.Kind != Command && t.Label() != ""
		if counts && (!paged || v.in(i, Page) >= 0) {
			n++
		}
	}
	return n < 6
}

// nameRows names each row that has no name after the first words in it.
func (v View) nameRows() {
	said := map[int][]string{}
	for i, t := range v {
		s := ""
		switch t.Kind {
		case Text, Heading, Field:
			s = t.Says()
		case Image:
			s = t.Name
		case Window, Dialog, Page, Button, Link, Checkbox, Choice, Row, Search, Password, Document, MenuName, Menu, Command, Group:
		}
		if s == "" {
			continue
		}
		if r := v.in(i, Row); r >= 0 && len(said[r]) < 6 && !slices.Contains(said[r], s) {
			said[r] = append(said[r], s)
		}
	}
	for r, all := range said {
		if v[r].Name == "" {
			v[r].Name = words.Cut(strings.Join(all, ", "), 160)
		}
	}
}
