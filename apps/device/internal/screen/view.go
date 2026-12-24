// Package screen is what a person sees on a computer, in the same words on
// every system: items, each with a kind, a name and a place. A system's hands
// read it, on a Mac from Accessibility; everything that thinks sees only this.
package screen

import (
	"cmp"
	"hash/maphash"
	"iter"
	"regexp"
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
	To    string // where a link leads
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

// id is what an item is known by from one view of a window to the next. What
// is not sure to be the same item is another one: to look for it again costs a
// moment, and pressing another row's Delete cannot be undone.
type id struct {
	kind  Kind
	label string
	// within marks what it is in: all that its row says beside it, what a box
	// in front says, the names of the groups around it; and what it says of
	// itself, or where it leads. near marks what stands before and after it,
	// where it is in no row.
	within, near uint64
	nth, among   int // the second of three that all this does not tell apart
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
// one line, each item is given what it is known by, and a row is named after
// the words in it.
func New(items []Item) View {
	v := View(items)
	for i := range v {
		t := &v[i]
		t.Name, t.Value, t.Hint = oneLine(t.Name), oneLine(t.Value), oneLine(t.Hint)
	}
	v.identify() // from what the program says alone, so before any name is made up
	v.nameRows()
	for i := range v {
		if r := v.in(i, Row); r >= 0 && r != i {
			v[i].Of = v[r].Name
		}
	}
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
		for _, s := range []string{string(t.Kind), t.Name, t.Value, t.Hint, t.Lines, strconv.Itoa(int(t.X)), strconv.Itoa(int(t.Y))} {
			_, _ = h.WriteString(s)
			_ = h.WriteByte(0)
		}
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

func (v View) usable(i int) bool { return v[i].Enabled && v.offered(i) }

// offered is usable for something that may be greyed out.
func (v View) offered(i int) bool {
	t := v[i]
	if !t.Kind.Usable() || t.Label() == "" || t.W < 2 || t.H < 2 {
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

// Named is every item that goes by a name as surely as any does, and how
// surely that is. More than one is for whoever asks to tell apart, or to leave
// alone. Where what fits best is greyed out it is none: what fits less, such as
// "Send and archive" while Send cannot be pressed yet, is not what was meant.
// takesText is whether something is to be typed in it.
func (v View) Named(called string, takesText bool) ([]Item, Fit) {
	n := newName(called)
	front, rest := v.order()
	var got, all []Item
	best := None
	for _, i := range append(front, rest...) {
		if v[i].Kind.TakesText() != takesText || !v.offered(i) {
			continue
		}
		if v[i].Enabled {
			all = append(all, v[i])
		}
		fit := n.fits(v[i].Label())
		if fit > best {
			best, got = fit, nil
		}
		if fit == best && fit != None && v[i].Enabled {
			got = append(got, v[i])
		}
	}
	if len(got) > 0 {
		return got, best
	}
	// A field that has no name can be called by none, so whatever the only one
	// there is called, it is meant.
	if best == None && len(all) == 1 && all[0].unnamed() && all[0].Kind != Password && len(n.words) > 0 {
		return all, Within
	}
	return nil, None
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

const (
	cellsMost = 6  // of a row's texts, how many it is named after
	tellsMost = 60 // letters of the one that tells it from a row of the same name
)

// nameRows names each row that has no name after the first words in it. Rows
// that would go by one name are given a word more, the first that tells them
// apart, however far on in the row it stands.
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
		if r := v.in(i, Row); r >= 0 && v[r].Name == "" && !slices.Contains(said[r], s) {
			said[r] = append(said[r], s)
		}
	}
	alike := map[string][]int{}
	for r, all := range said {
		name := words.Cut(strings.Join(all[:min(len(all), cellsMost)], ", "), labelMost)
		alike[name] = append(alike[name], r)
	}
	for name, rows := range alike {
		has := map[string]int{} // in how many of them a text is
		for _, r := range rows {
			for _, s := range said[r] {
				has[s]++
			}
		}
		for _, r := range rows {
			v[r].Name = name
			if len(rows) == 1 {
				continue
			}
			tells := slices.MinFunc(said[r], func(a, b string) int { return has[a] - has[b] })
			if has[tells] < len(rows) {
				tells = words.Cut(tells, tellsMost)
				v[r].Name = words.Cut(name, labelMost-tellsMost-len(", …")) + ", " + tells
			}
		}
	}
}

// identify gives each item what it is known by.
func (v View) identify() {
	rows, boxes := map[int][]int{}, map[int]uint64{} // what is in each row, and what each box says
	in := make([]int, len(v))                        // the row each is in
	for i, t := range v {
		if in[i] = v.in(i, Row); in[i] >= 0 {
			rows[in[i]] = append(rows[in[i]], i)
		}
		says := (t.Kind == Text || t.Kind == Heading) && !v.partOfUsable(i) // not what a list or a field in it holds
		if box := v.in(i, Dialog); box >= 0 && (i == box || says) {
			boxes[box] = mark(boxes[box], untimed(t.Label()), untimed(t.Value))
		}
	}
	whole := map[int]uint64{} // all that a row says
	for r, all := range rows {
		whole[r] = v.beside(-1, all)
	}
	near, among := v.near(in), make(map[id]int, len(v))
	for i, t := range v {
		var within uint64
		for p := range v.around(i) {
			if p != i && v[p].Kind == Group {
				within = mark(within, v[p].Name)
			}
		}
		if !t.Kind.TakesText() { // what a field says of itself may go once it is filled
			within = mark(within, t.Hint, t.To)
		}
		if box := v.in(i, Dialog); box >= 0 {
			within = mix(within, boxes[box])
		}
		switch r := in[i]; {
		case r < 0:
		case r == i, len(rows[r]) > rowMost:
			within = mix(within, whole[r])
		default:
			within = mix(within, v.beside(i, rows[r]))
		}
		v[i].id = id{kind: t.Kind, label: t.Label(), within: within, near: near[i]}
		among[v[i].id]++
		v[i].id.nth = among[v[i].id]
	}
	for i := range v {
		all := v[i].id
		all.nth = 0
		v[i].id.among = among[all]
	}
}

// ticks is what counts down in a box: "Restarting in 59 seconds".
var ticks = regexp.MustCompile(`(?i)\b\d+ ?(?:s|secs?|seconds?)\b`)

func untimed(s string) string {
	if !strings.ContainsAny(s, "0123456789") || !strings.ContainsAny(s, "sS") {
		return s // as most are, and a pattern takes its time
	}
	return ticks.ReplaceAllString(s, "")
}

// nearMost is how many names on each side of an item count.
const nearMost = 8

// near marks what stands around each item that is in no row: the names before
// and after it, as far as the next item called as it is, or a heading. In a
// list with no rows it is all that tells one Delete from another. The only box
// to type in of its name needs none of it: what people write above it changes
// all the time.
func (v View) near(row []int) []uint64 {
	type box struct {
		part int
		name string
	}
	named := map[int][]int{} // the items with a name in each box or page, and around those
	boxes := map[box]int{}
	part, at, says := make([]int, len(v)), make([]int, len(v)), make([]uint64, len(v))
	for i, t := range v {
		part[i] = max(v.in(i, Dialog), v.in(i, Page))
		at[i] = len(named[part[i]])
		if t.Kind.TakesText() {
			boxes[box{part[i], t.Label()}]++
			t.Value = "" // what is typed in it is not its name
		}
		if t.Kind == Window || t.Kind == Group || i == part[i] || row[i] >= 0 || t.Label() == "" || v.partOfUsable(i) {
			continue
		}
		says[i] = mark(0, t.Name, t.Hint, untimed(t.Value), t.To)
		named[part[i]] = append(named[part[i]], i)
	}
	out := make([]uint64, len(v))
	for i, t := range v {
		if row[i] >= 0 || t.Kind.TakesText() && boxes[box{part[i], t.Label()}] == 1 {
			continue
		}
		around := func(others iter.Seq2[int, int]) {
			n := 0
			for _, k := range others {
				if n == nearMost || v[k].Kind == t.Kind && v[k].Label() == t.Label() {
					break
				}
				out[i] = mix(out[i], says[k])
				if n++; v[k].Kind == Heading {
					break
				}
			}
			out[i] = mix(out[i], 1) // where one side ends
		}
		before, after := named[part[i]][:at[i]], named[part[i]][at[i]:]
		if len(after) > 0 && after[0] == i {
			after = after[1:]
		}
		around(slices.Backward(before))
		around(slices.All(after))
	}
	return out
}

// partOfUsable is whether an item is in one that can be used, which speaks for
// it.
func (v View) partOfUsable(i int) bool {
	for p := range v.around(i) {
		if p != i && v[p].Kind.Usable() {
			return true
		}
	}
	return false
}

// rowMost is how many items a row may have for each to be told from what is
// beside it. A web page may make one row of all it has, and there everything
// is known by all of it.
const rowMost = 60

// beside marks all that a row says beside item i: every name, number, value
// and star. What is in the item itself is left out, since a field in a row is
// the same field once something is typed in it. So is what can be used just
// now: the button beside a field often can once it is filled.
func (v View) beside(i int, row []int) (all uint64) {
	for _, k := range row {
		if t := v[k]; i < 0 || !v.Inside(k, i) {
			all = mark(all, string(t.Kind), t.Label(), t.Value, t.Hint, string('0'+rune(t.State)))
		}
	}
	return all
}

// mark adds texts to a mark of those before them.
func mark(so uint64, texts ...string) uint64 {
	for _, s := range texts {
		so = mix(so, maphash.String(seed, s))
	}
	return so
}

// mix puts two marks into one, that differs with their order.
func mix(so, next uint64) uint64 {
	so = (so ^ next) * 0x9e3779b97f4a7c15
	return so ^ so>>32
}
