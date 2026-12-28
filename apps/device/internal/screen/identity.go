package screen

import (
	"hash/maphash"
	"iter"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// known is what an item is known by from one view of a window to the next. What
// is not sure to be the same item is another one: to look for it again costs a
// moment, and pressing another entry's Delete cannot be undone.
type known struct {
	id     id
	beside []soft // what may change beside it, and how
	// nth and among are which it is of those in its view that could be taken
	// for it: the second of three.
	nth, among int
	// field is which it is of the fields of its view that are called the same:
	// the second Email. 0 for what takes no text.
	field uint64
	// alone is whether nothing else there was called the same.
	alone bool
}

// id is what stays the same as long as the item does.
type id struct {
	kind  Kind
	label string
	// within marks where it is: what a box in front says, the names of the
	// groups around it, the heading above it; and what it says of itself, or
	// where it leads.
	within uint64
	// entry marks what is beside it in its entry of a list. That is all its
	// row says or, where a program calls nothing a row, the names around it.
	entry uint64
}

// Alone is whether an item was the only one of its name in its view, and in no
// row. What is called so in a later one is likely the same, though not surely.
func (t Item) Alone() bool { return t.known.alone }

// Typed is what a field of an earlier view was given to hold since, in place of
// what it held there.
type Typed struct {
	Field Item
	Text  string
}

// Again finds an item of an earlier view in this one, wherever it has moved
// to. typed is what was typed in the window since.
func (v View) Again(t Item, typed ...Typed) (Item, bool) {
	i := v.Place(t, typed...)
	if i < 0 || !v[i].Enabled {
		return Item{}, false
	}
	return v[i], true
}

// Place is where an item of this view, or of an earlier one, is in this one;
// or -1.
func (v View) Place(t Item, typed ...Typed) int {
	wrote, places := make([]soft, len(typed)), make([]int, len(v))
	for i, w := range typed {
		wrote[i] = held(w.Field, w.Text)
	}
	for i := range places {
		places[i] = i
	}
	all := v.like(t.known, places, wrote)
	if len(all) == 0 || len(all) != t.known.among {
		return -1 // one of them came or went, and nobody knows which
	}
	return all[t.known.nth-1]
}

// like is which of some items could be taken for one that is known by k: those
// known by the same, where what may change beside it has only gone on, from
// what it was or from what was typed there.
func (v View) like(k known, some []int, typed []soft) (all []int) {
	goesOn := func(was, now soft) bool {
		return was.goesOn(now) || slices.ContainsFunc(typed, func(w soft) bool { return w.field == was.field && w.goesOn(now) })
	}
	for _, i := range some {
		if o := v[i].known; o.id == k.id && slices.EqualFunc(k.beside, o.beside, goesOn) {
			all = append(all, i)
		}
	}
	return all
}

// soft is what may change in an entry that stays the same one: the time a
// clock shows, or what a field holds.
type soft struct {
	field uint64 // which field it is, as known has it; 0 for a clock
	clock int    // the minute of the day
	holds string
	more  bool // more may be written at its end
}

// held is a field holding a text. Of a document only what has a letter or a
// digit counts, and no quotes: a program puts its own dashes, bullets and quotes
// in what is typed, and makes a **word** bold.
func held(field Item, text string) soft {
	s := soft{field: field.known.field, more: field.Kind == Document, holds: words.Fold(text)}
	if s.more {
		s.holds = strings.Join(slices.DeleteFunc(strings.Fields(undressed.Replace(s.holds)), func(w string) bool {
			return !strings.ContainsFunc(w, func(r rune) bool { return unicode.In(r, unicode.L, unicode.N) })
		}), " ")
	}
	return s
}

// undressed is a text without its quotes, folded or of another language, and
// without the signs that make a word bold, italic or code.
var undressed = strings.NewReplacer(`"`, "", "„", "", "«", "", "»", "", "‹", "", "›", "", "*", "", "_", "", "`", "")

// ended is where a text may go on, from the last sign of its last word: "Room 1"
// does not become "Room 12", nor "10" become "10.50", "10%" or "10 000", nor "C"
// become "C#".
var ended = regexp.MustCompile(`^(?:\d[^\PP%#]*(?: \D|$)|\D[^\PP%#]*(?: |$))`)

// goesOn is whether one became the other by itself or was filled in: a clock
// goes on, an empty field may hold something by now, and a document have more
// written at its end. Another hour, or another text, is that of another entry.
func (s soft) goesOn(now soft) bool {
	const day, most = 24 * 60, 2
	switch {
	case s.field == 0:
		return (now.clock-s.clock+day)%day <= most
	case s.holds == "" || s.holds == now.holds:
		return true
	}
	_, last := utf8.DecodeLastRuneInString(s.holds)
	return s.more && strings.HasPrefix(now.holds, s.holds) && ended.MatchString(now.holds[len(s.holds)-last:])
}

const (
	// rowMost is how many items a row may have for each to be told from what
	// is beside it. A web page may make one row of all it has, and there
	// everything is known by all of it.
	rowMost = 60
	// entryMost is how many names an entry with no row may have. What is
	// called the same further apart is in no list.
	entryMost = 200
	// aloneMost is how many texts on each side count for an item that nothing
	// else is called like, and namesMost how many names of any kind.
	aloneMost, namesMost = 8, 64
	// alikeMost is how many items may be told apart by their fields alone.
	alikeMost = 200
)

// identify gives each item what it is known by, from what the program says
// alone, so before any name is made up.
func (v View) identify() {
	rows := map[int][]int{} // what is in each row
	in, part := make([]int, len(v)), make([]int, len(v))
	for i := range v {
		in[i], part[i] = v.in(i, Row), max(v.in(i, Dialog), v.in(i, Page))
		if in[i] >= 0 {
			rows[in[i]] = append(rows[in[i]], i)
		}
	}
	whole := map[int]uint64{} // all that a row says
	for r, all := range rows {
		whole[r] = v.whole(all)
	}
	boxes, above, fields := v.boxes(), v.headings(part), v.fields()
	names := v.names(in, part, whole)
	alike := make(map[id][]int, len(v))
	for i, t := range v {
		within := mark(0, above[i])
		if box := v.in(i, Dialog); box >= 0 {
			within = mix(within, boxes[box])
		}
		for p := range v.around(i) {
			if p != i && v[p].Kind == Group {
				within = mark(within, v[p].Name)
			}
		}
		if !t.Kind.TakesText() { // what a field says of itself may go once it is filled
			within = mark(within, t.Hint, t.To)
		}
		d, k := id{kind: t.Kind, label: t.Label(), within: within}, &v[i].known
		switch r := in[i]; {
		case r < 0:
			d.entry, k.beside = names.around(i, fields)
			k.alone = len(names.same[i].at) < 2
		case len(rows[r]) > rowMost:
			d.entry = whole[r]
		case r == i:
			d.entry, k.beside = v.inRow(-1, rows[r], fields)
		default:
			d.entry, k.beside = v.inRow(i, rows[r], fields)
		}
		k.id = d
		alike[d] = append(alike[d], i)
	}
	for _, all := range alike {
		v.count(all)
	}
}

// count says which it is of those that could be taken for it, for each of some
// items that only what may change tells apart.
func (v View) count(alike []int) {
	switch {
	case len(v[alike[0]].known.beside) == 0: // nothing does; so for all of them
		for n, i := range alike {
			v[i].known.nth, v[i].known.among = n+1, len(alike)
		}
	case len(alike) <= alikeMost: // of more, none is found again
		for _, i := range alike {
			all := v.like(v[i].known, alike, nil)
			v[i].known.nth, v[i].known.among = slices.Index(all, i)+1, len(all)
		}
	}
}

// fields is what each field holds, read once: it may be a book, and count for
// everything around it.
func (v View) fields() []soft {
	out, called := make([]soft, len(v)), map[string]uint64{}
	for i, t := range v {
		if t.Kind.TakesText() {
			name := t.Label()
			called[name]++
			v[i].known.field = mark(called[name], name)
			out[i] = held(v[i], t.text())
		}
	}
	return out
}

// whole marks all that a row says.
func (v View) whole(row []int) (all uint64) {
	for _, k := range row {
		all = v.says(all, k)
		all = mark(all, v[k].Value)
	}
	return all
}

// inRow marks all that a row says beside item i, and gives what its fields
// hold. What the item itself holds is left out: a field in a row is the same
// field once something is typed in it.
func (v View) inRow(i int, row []int, fields []soft) (all uint64, beside []soft) {
	for _, k := range row {
		switch {
		case k == i:
			all = mark(all, "itself")
		case i >= 0 && v.Inside(k, i):
		case v[k].Kind.TakesText():
			all, beside = v.says(all, k), append(beside, fields[k])
		default:
			all = mark(v.says(all, k), v[k].Value)
		}
	}
	return all, beside
}

// says adds what item k is called to a mark, and whether it is on: a star may
// be all that tells two rows apart. Whether it can be used does not count: the
// button beside a field often can once that is filled.
func (v View) says(so uint64, k int) uint64 {
	t := v[k]
	return mark(so, string(t.Kind), t.Name, t.Hint, t.To, string('0'+rune(t.State)))
}

// boxes marks all that each box in front says. A box asks about one thing, and
// the next one like it about another. What is typed in a field of it, which a
// program may tell as a text in the field, does not count.
func (v View) boxes() map[int]uint64 {
	out := map[int]uint64{}
	for i, t := range v {
		box := v.in(i, Dialog)
		if box < 0 || i != box && t.Kind != Text && t.Kind != Heading {
			continue
		}
		typed := false
		for p := range v.around(i) {
			typed = typed || v[p].Kind.TakesText()
		}
		if !typed {
			out[box] = mark(out[box], untimed(t.Label()), untimed(t.Value))
		}
	}
	return out
}

// headings is the heading each item stands under, in its own part of the window.
func (v View) headings(part []int) []string {
	out, last := make([]string, len(v)), map[int]string{}
	for i, t := range v {
		out[i] = last[part[i]]
		if t.Kind == Heading && v.in(i, Row) < 0 {
			last[part[i]] = t.Says()
		}
	}
	return out
}

// ticks is the time of what counts down: "Resend code in 30s", "Closing (5s)",
// "0:29 left". It is told by the words around it, as "Hits in 80s" is no wait.
// One in words that are not here loses what is beside it, which is safe.
var ticks = regexp.MustCompile(`(?i)(\b(?:again|re(?:send|try|trying|freshing|directing)|send(?:ing)?|skip|continue|undo|clos(?:es?|ing)|delet(?:es|ing)|expir(?:es?|ing)|ends|starts|(?:log|sign)(?:ged|ging|ed|ing)? out)` +
	`(?: [\pL']+){0,2} (?:in |\())` + wait + `|\b` + wait + `( (?:left|remaining))\b`)

const (
	wait = `(?:\d{1,2}:\d\d|\d+ ?(?:s|secs?|seconds?))\b`
	// tickMost is how long the line of one may be.
	tickMost = 200
)

// SameName is whether a thing goes by the same name a moment later, spaces aside and the
// time that counts down in it: "Send in 5 s" does, and "Pay 500" is not "Pay 10".
func SameName(was, now string) bool {
	return untimed(oneLine(Seen(was))) == untimed(oneLine(Seen(now)))
}

// untimed is a text without the time that counts down in it. What it says beside
// that stays: "Deleting Alice in 10s" is not about Bob.
func untimed(s string) string {
	if len(s) > tickMost || !strings.ContainsAny(s, "0123456789") || !strings.ContainsAny(s, "sS:") {
		return s // as most are, and a pattern takes its time
	}
	return ticks.ReplaceAllString(s, "$1$2")
}

// clock reads a time of day as a clock shows it, in minutes.
func clock(s string) (int, bool) {
	if len(s) > len("12:34:56 PM") || !strings.Contains(s, ":") {
		return 0, false
	}
	for _, as := range []string{"15:04", "15:04:05", "3:04 PM", "3:04:05 PM"} {
		if at, err := time.Parse(as, strings.ToUpper(s)); err == nil {
			return at.Hour()*60 + at.Minute(), true
		}
	}
	return 0, false
}

// names is what stands in each part of a window beside the rows of its lists:
// everything with a name of its own, in reading order. A part is a box in
// front, a page, or what is around those.
type names struct {
	view  View
	part  []int
	parts map[int][]int // the items with a name, in each part
	at    []int         // how many of those come before each item
	marks []uint64      // what each says
	same  []*same       // for each item, those of its part that are called the same
}

// same is where those stand that are called the same, and how many names the
// longest entry has that is between two of them.
type same struct {
	at      []int
	longest int
}

func (v View) names(in, part []int, whole map[int]uint64) names {
	n := names{view: v, part: part, parts: map[int][]int{}, at: make([]int, len(v)), marks: make([]uint64, len(v)), same: make([]*same, len(v))}
	type called struct {
		part  int
		kind  Kind
		label string
	}
	all := make(map[called]*same, len(v))
	for i, t := range v {
		p := part[i]
		n.at[i] = len(n.parts[p])
		row := in[i] == i
		if in[i] >= 0 && !row {
			continue // its row speaks for it
		}
		is := called{p, t.Kind, t.Label()}
		if all[is] == nil {
			all[is] = &same{}
		}
		n.same[i] = all[is]
		if t.Kind == Window || t.Kind == Group || i == p || !row && is.label == "" || v.partOfUsable(i) {
			continue // it names nothing beside it, or what it is in does
		}
		switch {
		case row:
			n.marks[i] = whole[i]
		case t.Kind.TakesText():
			n.marks[i] = v.says(0, i)
		default:
			n.marks[i] = mark(v.says(0, i), untimed(t.Value))
		}
		if here := n.same[i]; len(here.at) > 0 {
			if long := n.at[i] - here.at[len(here.at)-1] - 1; long <= entryMost {
				here.longest = max(here.longest, long)
			}
		}
		n.same[i].at = append(n.same[i].at, n.at[i])
		n.parts[p] = append(n.parts[p], i)
	}
	return n
}

// around marks the entry of an item in a list that has no rows: the names from
// the one before it that is called the same to the next, and what may change
// among them. A field that is the only one of its name needs none of it: what
// people write above it changes all the time.
func (n names) around(i int, fields []soft) (entry uint64, beside []soft) {
	named, at, same := n.parts[n.part[i]], n.at[i], n.same[i]
	if n.view[i].Kind.TakesText() && len(same.at) < 2 {
		return 0, nil
	}
	before, after := named[:at], named[at:]
	prev, next := -1, -1 // how many names are between it and those called the same
	if listed := len(after) > 0 && after[0] == i; listed {
		after = after[1:]
		k, _ := slices.BinarySearch(same.at, at)
		if k > 0 {
			prev = at - same.at[k-1] - 1
		}
		if k+1 < len(same.at) {
			next = same.at[k+1] - at - 1
		}
	}
	add := func(side iter.Seq2[int, int], between int) {
		most, texts, inside := same.reach(between)
		for _, o := range side {
			if most == 0 || texts == 0 {
				break
			}
			t := n.view[o]
			if most--; t.Kind != Button && t.Kind != Checkbox && t.Kind != Choice {
				texts--
			}
			if t.Kind == Text && !inside { // in an entry, a time is what it is of
				if minute, ok := clock(t.Says()); ok {
					entry, beside = mark(entry, "a clock"), append(beside, soft{clock: minute})
					continue
				}
			}
			entry = mix(entry, n.marks[o])
			if t.Kind.TakesText() {
				beside = append(beside, fields[o])
			}
		}
		entry = mix(entry, 1) // where one side ends
	}
	add(slices.Backward(before), prev)
	add(slices.All(after), next)
	return entry, beside
}

// reach is how many names count on one side of an item, and how many texts of
// them, and whether they are all in its entry: those up to the next one that is
// called the same. Where the list ends nothing says where the entry does. It is
// as much as the longest has, and no less than for an item that is in no list,
// as the first may well have more to say than any other.
func (s *same) reach(between int) (names, texts int, inside bool) {
	if between >= 0 && between <= entryMost {
		return between, between, true
	}
	return max(namesMost, s.longest), max(aloneMost, s.longest), false
}

var seed = maphash.MakeSeed()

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
