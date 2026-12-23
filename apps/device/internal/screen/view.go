// Package screen is what a person sees on a computer, in the same words on
// every system: items, each with a kind, a name and a place. A system's hands
// read it, on a Mac from Accessibility; everything that thinks sees only this.
package screen

import (
	"cmp"
	"hash/maphash"
	"iter"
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

	// Of is the name of the row it is in: which "Delete" it is. New gives it.
	Of string
	id id
}

// id is what an item is known by from one view of a window to the next: its
// name, all that its row says beside it, and which of those alike it is. What
// is not sure to be the same item is another one: to look for it again costs
// a moment, and pressing another row's Delete cannot be undone.
type id struct {
	kind       Kind
	label      string
	row        uint64 // of all that its row says
	nth, among int    // the second of three
}

// Label is what a person would call it.
func (t Item) Label() string {
	if t.unnamed() {
		return "text field" // what it holds is not its name
	}
	return cmp.Or(t.Name, t.Hint, t.Value)
}

func (t Item) unnamed() bool { return t.Kind.TakesText() && t.Name == "" && t.Hint == "" }

// Says is what an item that only shows something says.
func (t Item) Says() string { return cmp.Or(t.Value, t.Name) }

// View is one window as it was read: its items in reading order, each after
// the one it is in. The first is the window itself.
type View []Item

// New makes a view of what hands read. What a program calls a thing is made
// one line, a row is named after the words in it, and each item is given what
// it is known by.
func New(items []Item) View {
	v := View(items)
	for i := range v {
		t := &v[i]
		t.Name, t.Value, t.Hint = oneLine(t.Name), oneLine(t.Value), oneLine(t.Hint)
	}
	v.nameRows()
	v.identify()
	return v
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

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
		write(&h, string(t.Kind), t.Name, t.Value, t.Hint, t.Lines, strconv.Itoa(int(t.X)), strconv.Itoa(int(t.Y)))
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

// order is the places of all items as they are told: a box in front, then a
// web page, then what the window has around them. A person reads them so, and
// what comes first is what a list that is cut still has.
func (v View) order() (front, rest []int) {
	var page, around []int
	for i := range v {
		switch {
		case v.in(i, Dialog) >= 0:
			front = append(front, i)
		case v.in(i, Page) >= 0:
			page = append(page, i)
		default:
			around = append(around, i)
		}
	}
	return front, append(page, around...)
}

// Usable is the places of the items a person can use now, in the order they
// are told.
func (v View) Usable() []int {
	front, rest := v.order()
	return slices.DeleteFunc(append(front, rest...), func(i int) bool { return !v.usable(i) })
}

func (v View) usable(i int) bool {
	t := v[i]
	if !t.Kind.Usable() || !t.Enabled || t.Label() == "" || t.W < 2 || t.H < 2 {
		return false
	}
	if t.Kind.TakesText() && !t.Focused && v.in(i, Row) >= 0 && v.in(i, Page) < 0 {
		return false // a file's name in a list, not something to fill in
	}
	for p := range v.around(i) {
		if p != i && v[p].Kind.Usable() && v[p].Enabled && v[p].Label() == t.Label() {
			return false // a link with a button in it is one thing to press
		}
	}
	return true
}

// Named is every item that goes by a name: those with the whole of it, else
// those that start with it, else those that hold it, always in whole words.
// More than one is for whoever asks to tell apart, or to leave alone.
// takesText is whether something is to be typed in it.
func (v View) Named(name string, takesText bool) []Item {
	var all []Item
	for _, i := range v.Usable() {
		if v[i].Kind.TakesText() == takesText {
			all = append(all, v[i])
		}
	}
	for _, fits := range byName(name) {
		if got := slices.DeleteFunc(slices.Clone(all), func(t Item) bool { return !fits(t.Label()) }); len(got) > 0 {
			return got
		}
	}
	// A field that has no name can be called by none, so whatever the only one
	// there is called, it is meant.
	if len(all) == 1 && all[0].unnamed() && all[0].Kind != Password && len(words.Of(name)) > 0 {
		return all
	}
	return nil
}

// Again finds an item of an earlier view in this one, wherever it has moved to.
func (v View) Again(t Item) (Item, bool) {
	i := v.Place(t)
	if i < 0 || !v[i].Enabled {
		return Item{}, false
	}
	return v[i], true
}

// Place is where an item of this view, or of an earlier one, is in this one;
// or -1.
func (v View) Place(t Item) int {
	if t.id == (id{}) {
		return -1
	}
	return slices.IndexFunc(v, func(o Item) bool { return o.id == t.id })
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
		case Text, Heading:
			s = t.Says()
		case Field:
			s = t.Value // a file's name, which can be changed there
		case Image, Link:
			s = t.Name
		case Window, Dialog, Page, Button, Checkbox, Choice, Row, Search, Password, Document, MenuName, Menu, Command, Group:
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
			v[r].Name = words.Cut(strings.Join(all, ", "), labelMost)
		}
	}
}

// identify gives each item what it is known by.
func (v View) identify() {
	rows := map[int][]int{} // what is in each row
	for i := range v {
		if r := v.in(i, Row); r >= 0 {
			rows[r] = append(rows[r], i)
		}
	}
	whole := map[int]uint64{} // of all that a row says
	for r, in := range rows {
		whole[r] = v.beside(-1, in)
	}
	for i := range v {
		v[i].id = id{kind: v[i].Kind, label: v[i].Label()}
		r := v.in(i, Row)
		switch {
		case r < 0:
		case r == i:
			v[i].id.row = whole[r]
		case len(rows[r]) > rowMost:
			v[i].id.row, v[i].Of = whole[r], v[r].Name
		default:
			v[i].id.row, v[i].Of = v.beside(i, rows[r]), v[r].Name
		}
	}
	among := map[id]int{}
	for i := range v {
		among[v[i].id]++
		v[i].id.nth = among[v[i].id]
	}
	for i := range v {
		all := v[i].id
		all.nth = 0
		v[i].id.among = among[all]
	}
}

// rowMost is how many items a row may have for each to be told from what is
// beside it. A web page may make one row of all it has, and there everything
// is known by all of it.
const rowMost = 60

// beside marks all that a row says beside item i: every name, number and
// value. What is in the item itself is left out, since a field in a row is the
// same field once something is typed in it.
func (v View) beside(i int, row []int) uint64 {
	var h maphash.Hash
	h.SetSeed(seed)
	for _, k := range row {
		if i < 0 || !v.Inside(k, i) {
			write(&h, string(v[k].Kind), v[k].Label(), v[k].Value)
		}
	}
	return h.Sum64()
}

// write adds texts to a mark, each with an end of its own.
func write(h *maphash.Hash, all ...string) {
	for _, s := range all {
		_, _ = h.WriteString(s)
		_ = h.WriteByte(0)
	}
}
