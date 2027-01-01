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
	"unicode"
	"unicode/utf8"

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
	// Cut is said of a window: that not all of it was read, and nobody knows what is missing.
	Cut bool
	// Turns is that the wheel of the mouse changes what it holds, as of a slider.
	Turns bool

	// Where it is, in points of the screen from its top left.
	X, Y, W, H float64
	// Parent is the place in the view of what it is in; -1 for a window.
	Parent int
	// Ref is the system's own hold on it, for its hands alone.
	Ref any

	// Of is the name of the row it is in: which "Delete" it is. New gives it,
	// and what the item is known by (identity.go).
	Of    string
	known known
	// With are the texts after it that make up the name it was found by (Shown).
	With []Item
	// Near is what is shown in it, or beside it as if it were one with it (Shown): a click on it may
	// do what these say.
	Near []string
}

// Words are all that an item goes by, each once: what it is called and shows, its hint, and that of
// what is one with it.
func (t Item) Words() []string {
	all := append([]string{t.Label(), t.Says(), t.Name, t.Hint}, t.Near...)
	for _, p := range t.With {
		all = append(all, p.Says(), p.Name, p.Hint)
	}
	var out []string
	for _, s := range all {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// Label is what a person would call it.
func (t Item) Label() string {
	if len(t.With) > 0 {
		all := make([]string, 0, len(t.With)+1)
		first := t
		first.With = nil
		for _, p := range append([]Item{first}, t.With...) {
			all = append(all, p.Label())
		}
		return strings.Join(all, " ")
	}
	if t.unnamed() {
		return "text field" // what it holds is not its name
	}
	if t.Kind == Text || t.Kind == Heading { // their words are on show, and a hint is a page's to choose
		return cmp.Or(t.Says(), t.Hint)
	}
	return cmp.Or(t.Name, t.Hint, t.Value)
}

// Shows is whether an item only shows something, and can be pressed by its words.
func (k Kind) Shows() bool { return k == Text || k == Heading || k == Image || k == Group }

func (t Item) unnamed() bool { return t.Kind.TakesText() && t.Name == "" && t.Hint == "" }

// text is what a field holds.
func (t Item) text() string { return cmp.Or(t.Lines, t.Value) }

// Says is what an item that only shows something says.
func (t Item) Says() string { return cmp.Or(t.Value, t.Name) }

// View is one window as it was read: its items in reading order, each after
// the one it is in. The first is the window itself.
type View []Item

// Cursor is the place of the field the cursor is in, one that can be typed in, or -1. A field
// that is greyed out, or too small to be seen, is none.
func (v View) Cursor() int {
	return slices.IndexFunc(v, func(t Item) bool { return t.Focused && t.Kind.TakesText() && t.Enabled && t.W >= 2 && t.H >= 2 })
}

// New makes a view of what hands read. What a program calls a thing is made
// one line, each item is given what it is known by, and a row is named after
// the words in it.
func New(items []Item) View {
	v := View(items)
	for i := range v {
		t := &v[i]
		t.Name, t.Value, t.Hint = oneLine(Seen(t.Name)), oneLine(t.Value), oneLine(Seen(t.Hint))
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

// Seen is a text without the signs that show nothing, one of which can turn
// round how an address is read, or keep "Del\u200bete" from being Delete. Those
// that join letters, as many scripts need, stay. What a field holds is left as it
// is, since it is compared with what is there.
func Seen(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d' {
			return -1
		}
		return r
	}, s)
}

// Title is the window's name.
func (v View) Title() string {
	if len(v) == 0 {
		return ""
	}
	return v[0].Name
}

// Cut is whether there is more in the window than was read.
func (v View) Cut() bool { return len(v) > 0 && v[0].Cut }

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

// TurnsAt is whether the wheel of the mouse would change what stands at a place: a slider, or a field with a number.
func (v View) TurnsAt(x, y float64) bool {
	return slices.ContainsFunc(v, func(t Item) bool {
		return (t.Turns || t.Kind == Field) && x >= t.X && y >= t.Y && x < t.X+t.W && y < t.Y+t.H
	})
}

// At is the smallest thing that a person can use at a place of the screen, if there is one.
func (v View) At(x, y float64) (at Item, ok bool) {
	for _, t := range v {
		if t.Kind.Usable() && x >= t.X && y >= t.Y && x < t.X+t.W && y < t.Y+t.H && (!ok || t.W*t.H <= at.W*at.H) {
			at, ok = t, true
		}
	}
	return at, ok
}

// First is the place of the first item of a kind, or -1.
func (v View) First(k Kind) int {
	return slices.IndexFunc(v, func(t Item) bool { return t.Kind == k })
}

// Names are the first few names in a view, each once: what is in it, for whoever
// has to tell what kind of window it is. A web page comes before what its browser
// has around it.
func (v View) Names(most int) []string {
	var out []string
	page := v.First(Page)
	for _, inPage := range []bool{true, false} {
		for i, t := range v {
			name := bare(t.Label(), labelMost)
			if len(out) == most || name == "" || !t.Kind.Usable() && t.Kind != Heading || (page >= 0 && v.Inside(i, page)) != inPage || slices.Contains(out, name) {
				continue
			}
			out = append(out, name)
		}
	}
	return out
}

// Spoken are the names in a view that a person may say, so many at most, each once: of what can be
// used, and of who and what else is there, as the people in a list of chats. What a web page has
// comes first.
func (v View) Spoken(most int) []string {
	var out []string
	page := v.First(Page)
	for _, inPage := range []bool{true, false} {
		for i, t := range v {
			if len(out) == most {
				return out
			}
			name := ""
			switch {
			case (page >= 0 && v.Inside(i, page)) != inPage:
			case t.Kind.Usable() || t.Kind == Heading:
				name = bare(t.Label(), labelMost)
			case t.Kind == Text && isName(t.Says()) && !v.partOfUsable(i): // a row says it already
				name = bare(t.Says(), labelMost)
			}
			if name != "" && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// isName is whether a text looks like the name of somebody or something: a few words, the first
// of them with a capital, or in letters that have none.
func isName(s string) bool {
	if n := len(strings.Fields(s)); n == 0 || n > 4 || utf8.RuneCountInString(s) < 3 {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsLetter(r) && !unicode.IsLower(r)
}

// Texts are the first few things that a view only shows, each once: an error, a price. What is on a
// page comes before what is around it.
func (v View) Texts(most int) []string {
	var out []string
	page := v.First(Page)
	for _, onPage := range []bool{true, false} {
		for i, t := range v {
			if len(out) == most || t.Kind != Text || (page >= 0 && v.Inside(i, page)) != onPage {
				continue
			}
			if said := bare(t.Says(), labelMost); said != "" && !slices.Contains(out, said) {
				out = append(out, said)
			}
		}
	}
	return out
}

// Lines are what a view shows, a line for each thing, each once and in its order: its title first. Whether a
// box is ticked is told, and of a password that there is a field for one.
func (v View) Lines(most int) []string {
	var out []string
	said := map[string]bool{}
	for i, t := range v {
		if i > 0 && !t.Kind.Usable() && t.Kind != Text && t.Kind != Heading && t.Kind != Dialog {
			continue
		}
		line := bare(t.Label(), linesMost)
		if holds := bare(t.text(), linesMost); t.Kind.TakesText() && t.Kind != Password && holds != "" && holds != line {
			line += ": " + holds
		}
		switch t.State {
		case On:
			line += ", on"
		case Off:
			line += ", off"
		case Neither:
		}
		if len(out) < most && line != "" && !said[line] {
			said[line] = true
			out = append(out, line)
		}
	}
	return out
}

// linesMost is how long one of them is: the end of a longer text is not told.
const linesMost = 300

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

// Part is which part of the window an item stands in, by the place of its box or
// its web page. -1 is the window itself.
func (v View) Part(i int) int { return max(v.in(i, Dialog), v.in(i, Page)) }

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

// Headed is whether a window is headed by a name: a text says it, alone or
// first, that is in no list and no button. So a chat says whose it is, and not
// who else has written.
func (v View) Headed(name string) bool {
	for i, t := range v {
		rest, ok := strings.CutPrefix(t.Says(), name)
		next, _ := utf8.DecodeRuneInString(strings.TrimSpace(rest))
		if ok && name != "" && (t.Kind == Text || t.Kind == Heading) && !unicode.In(next, unicode.L, unicode.M, unicode.N) && !v.partOfUsable(i) {
			return true
		}
	}
	return false
}

// Around tells a person which one of several an item is that is in no row, by
// what stands on each side of it: of the texts from there to the next one that
// is called the same, the one said least often in the window, so a name and not
// the "Admin" they all have. What a box in front asks stands before its buttons.
func (v View) Around(i int) (before, after string) {
	said, part := map[string]int{}, v.Part(i)
	for at := range v {
		said[v.tells(at)]++
	}
	side := func(step int) (best string) {
		for at, texts := i+step, 0; at >= 0 && at < len(v) && texts < aloneMost; at += step {
			t := v[at]
			if t.Kind == v[i].Kind && t.Label() == v[i].Label() {
				break
			}
			if s := v.tells(at); s != "" && v.Part(at) == part && !v.Inside(at, i) {
				if texts++; best == "" || said[s] < said[best] {
					best = s
				}
			}
		}
		return best
	}
	return side(-1), side(1)
}

// tells is what an item says that something beside it may be known by. A time
// and a countdown are none: they change while they are read out. Nor is what
// the link says that it is in.
func (v View) tells(i int) string {
	s, t := "", v[i]
	switch t.Kind {
	case Text, Heading:
		s = t.Says()
	case Field, Search:
		s = t.Value
	case Link, Image, Row:
		s = t.Name
	case Window, Dialog, Page, Button, Checkbox, Choice, Password, Document, MenuName, Menu, Command, Group:
	}
	if _, ok := clock(s); ok || untimed(s) != s {
		return ""
	}
	for p := range v.around(i) {
		if p != i && v[p].Kind.Usable() && v[p].Label() == s {
			return ""
		}
	}
	return s
}

// usable is whether a person can use an item now.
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

// Shown is every item that only shows something and goes by a name as surely as any does: many a
// page makes a text or a picture of what can be pressed, and tells nobody that it can. So it is
// with a field, which gets the cursor. Words that stand side by side in one block may be the name
// together, as the letters that were searched for are often set apart. It is none where something
// to press goes by the name but is greyed out.
func (v View) Shown(called string) ([]Item, Fit) {
	n := newName(called)
	front, rest := v.order()
	var got []int
	parts := map[int][]int{}   // of those that are a name only together
	best, greyed := None, None // the last is how well something fits that cannot be used now
	takes := func(i int, fit Fit) {
		if fit == None || fit < best {
			return
		}
		if fit > best {
			best, got = fit, nil
		}
		got = slices.DeleteFunc(got, func(j int) bool { return v.Inside(i, j) }) // the smallest that says it
		got = append(got, i)
	}
	for _, i := range append(front, rest...) {
		t := v[i]
		if t.Kind.Usable() && !t.Enabled {
			greyed = max(greyed, n.fits(t.Label()))
		}
		if t.W < 2 || t.H < 2 || v.partOfUsable(i) {
			continue
		}
		switch t.Kind {
		case Field, Search, Document:
			if v.usable(i) && !t.unnamed() {
				takes(i, n.fits(t.Label()))
			}
		case Text, Heading:
			fit := n.fits(t.Says())
			if whole, with := v.together(i, n); whole > fit {
				fit, parts[i] = whole, with
			}
			if fit != None && !v.holdsUsable(i) { // or a click in its middle may land on what it holds
				takes(i, fit)
			}
		case Image, Group:
			if fit := n.fits(t.Name); fit != None && !v.holdsUsable(i) {
				takes(i, fit)
			}
		case Window, Dialog, Page, Button, Link, Checkbox, Choice, Row, Password, MenuName, Menu, Command:
		}
	}
	if greyed >= best { // that is meant, and nothing else is pressed for it
		return nil, None
	}
	out := make([]Item, len(got))
	for at, i := range got {
		out[at] = v[i]
		for _, j := range parts[i] {
			out[at].With = append(out[at].With, v[j])
		}
		out[at].Near = v.near(i)
	}
	return out, best
}

// apart is how many texts side by side may be one name.
const apart = 8

// near is what a click on an item that only shows something may be about beside its own words: what
// is shown in it, and what goes on in the same line, as "Pay" and "now" set apart.
func (v View) near(i int) (out []string) {
	for j := range v {
		if j != i && v.Inside(j, i) && v[j].Says() != "" {
			out = append(out, v[j].Says())
		}
	}
	if v[i].Kind != Text {
		return out
	}
	const gap = 12 // points between two words
	joins := func(a, b Item) bool {
		return a.Kind == Text && b.Kind == Text && a.Parent == b.Parent && math.Abs(a.Y-b.Y) < 4 && b.X >= a.X+a.W-2 && b.X <= a.X+a.W+gap
	}
	from, to := i, i
	for from > 0 && joins(v[from-1], v[from]) {
		from--
	}
	for to+1 < len(v) && joins(v[to], v[to+1]) {
		to++
	}
	if from == to {
		return out
	}
	var line []string
	for _, t := range v[from : to+1] {
		line = append(line, t.Says())
	}
	return append(out, strings.Join(line, " "))
}

// together is whether a text and those that come after it in its block are a name.
func (v View) together(i int, n name) (Fit, []int) {
	var with []int
	all, parts := v[i].Says(), 1
	for j := i + 1; j < len(v) && parts < apart; j++ {
		if v[j].Parent != v[i].Parent {
			if v.Inside(j, i) || v[j].Parent > i {
				continue
			}
			break
		}
		if v[j].Kind != Text {
			break
		}
		parts++
		all += " " + v[j].Says()
		with = append(with, j)
		if n.fits(all) == Whole {
			return Whole, with
		}
	}
	return None, nil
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

// NamesRow is what of an item the row goes by that it is in, or "".
func (t Item) NamesRow() string {
	switch t.Kind {
	case Text, Heading:
		return t.Says()
	case Field:
		return t.Value // a file's name, which can be changed there
	case Image, Link:
		return t.Name
	case Window, Dialog, Page, Button, Checkbox, Choice, Row, Search, Password, Document, MenuName, Menu, Command, Group:
	}
	return ""
}

// nameRows names each row that has no name after the first words in it. Rows
// that would go by one name are given a word more, the first that tells them
// apart, however far on in the row it stands.
func (v View) nameRows() {
	said := map[int][]string{}
	for i, t := range v {
		s := t.NamesRow()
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

// holdsUsable is whether something that can be used is in an item.
func (v View) holdsUsable(i int) bool {
	for j := i + 1; j < len(v); j++ {
		if v[j].Kind.Usable() && v.Inside(j, i) {
			return true
		}
	}
	return false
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
