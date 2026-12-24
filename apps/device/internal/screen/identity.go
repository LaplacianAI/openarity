package screen

import (
	"hash/maphash"
	"iter"
	"regexp"
	"slices"
	"strings"
	"time"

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

// Again finds an item of an earlier view in this one, wherever it has moved
// to. typed is what was typed in the window since: a field that holds it now is
// the one that held something else.
func (v View) Again(t Item, typed ...string) (Item, bool) {
	i := v.Place(t, typed...)
	if i < 0 || !v[i].Enabled {
		return Item{}, false
	}
	return v[i], true
}

// Place is where an item of this view, or of an earlier one, is in this one;
// or -1.
func (v View) Place(t Item, typed ...string) int {
	goesOn := func(was, now soft) bool {
		return was.goesOn(now) || now.holds != 0 && slices.ContainsFunc(typed, func(s string) bool { return now.holds == held(s).holds })
	}
	at, n := -1, 0
	for i, o := range v {
		if o.known.id != t.known.id || !slices.EqualFunc(t.known.beside, o.known.beside, goesOn) {
			continue
		}
		if n++; n == t.known.nth {
			at = i
		}
	}
	if n != t.known.among {
		return -1 // one of them came or went, and nobody knows which
	}
	return at
}

// soft is what may change in an entry that stays the same one.
type soft struct {
	holds uint64 // what a field holds, 0 while it is empty
	clock int    // the minute of the day a clock shows; -1 for a field
}

// held is a field that holds a text.
func held(text string) soft {
	s := soft{clock: -1}
	if text = words.Fold(text); text != "" {
		s.holds = mark(1, text)
	}
	return s
}

// goesOn is whether one became the other by itself or was filled in: a clock
// goes on, and an empty field may hold something by now. Another hour, or
// another text in a field, is that of another entry.
func (s soft) goesOn(now soft) bool {
	const day, most = 24 * 60, 2
	if s.clock < 0 || now.clock < 0 {
		return s.clock == now.clock && (s.holds == 0 || s.holds == now.holds)
	}
	return (now.clock-s.clock+day)%day <= most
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
	boxes, above := v.boxes(), v.headings(part)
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
			d.entry, k.beside = names.around(i)
		case len(rows[r]) > rowMost:
			d.entry = whole[r]
		case r == i:
			d.entry, k.beside = v.inRow(-1, rows[r])
		default:
			d.entry, k.beside = v.inRow(i, rows[r])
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
	fields := len(v[alike[0]].known.beside) > 0 // all of them have as many
	for n, i := range alike {
		switch k := &v[i].known; {
		case !fields:
			k.nth, k.among = n+1, len(alike)
		case len(alike) > alikeMost: // too many to compare, so none is found again
		default:
			for _, o := range alike {
				if slices.EqualFunc(k.beside, v[o].known.beside, soft.goesOn) {
					if k.among++; o == i {
						k.nth = k.among
					}
				}
			}
		}
	}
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
func (v View) inRow(i int, row []int) (all uint64, beside []soft) {
	for _, k := range row {
		switch {
		case k == i:
			all = mark(all, "itself")
		case i >= 0 && v.Inside(k, i):
		case v[k].Kind.TakesText():
			all, beside = v.says(all, k), append(beside, held(v[k].text()))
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
			last[part[i]] = counts.ReplaceAllString(t.Says(), "")
		}
	}
	return out
}

var (
	// ticks is what counts down: "Resend in 30s". The s of "Mix 70s" does not.
	ticks = regexp.MustCompile(`(?i)\bin \d+ ?(?:s|secs?|seconds?)\b|\b\d+ ?(?:s|secs?|seconds?) (?:left|remaining)\b|\(\d+ ?(?:s|secs?|seconds?)\)`)
	// counts is how many there are in a list, as its heading may say.
	counts = regexp.MustCompile(`^\d{1,3} | ?\(\d{1,3}\+?\)`)
)

func untimed(s string) string {
	if !strings.ContainsAny(s, "0123456789") || !strings.ContainsAny(s, "sS") {
		return s // as most are, and a pattern takes its time
	}
	return ticks.ReplaceAllString(s, "")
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
		case t.Kind == Heading:
			n.marks[i] = mark(0, string(Heading), counts.ReplaceAllString(t.Says(), ""))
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
// the one before it that is called the same to the next. Where the list ends,
// that is as many as its longest entry has. An item that nothing else is
// called like has the nearest names. A field that is the only one of its name
// needs none of it: what people write above it changes all the time.
func (n names) around(i int) (entry uint64, beside []soft) {
	named, at, alike := n.parts[n.part[i]], n.at[i], n.same[i].at
	if n.view[i].Kind.TakesText() && len(alike) < 2 {
		return 0, nil
	}
	before, after := named[:at], named[at:]
	prev, next := -1, -1 // how many names are between it and those called the same
	if listed := len(after) > 0 && after[0] == i; listed {
		after = after[1:]
		k, _ := slices.BinarySearch(alike, at)
		if k > 0 {
			prev = at - alike[k-1] - 1
		}
		if k+1 < len(alike) {
			next = alike[k+1] - at - 1
		}
	}
	side := func(all iter.Seq2[int, int], between int) {
		inside := between >= 0 && between <= entryMost
		most, texts := namesMost, aloneMost
		if inside {
			most, texts = between, between
		} else if long := n.same[i].longest; long > 0 {
			most, texts = long, long
		}
		for _, o := range all {
			if most == 0 || texts == 0 {
				break
			}
			t, minute, isClock := n.view[o], 0, false
			if most--; t.Kind != Button && t.Kind != Checkbox && t.Kind != Choice {
				texts--
			}
			if t.Kind == Text && !inside { // in an entry, a time is what it is of
				minute, isClock = clock(t.Says())
			}
			if isClock {
				entry, beside = mark(entry, "a clock"), append(beside, soft{clock: minute})
				continue
			}
			entry = mix(entry, n.marks[o])
			if t.Kind.TakesText() {
				beside = append(beside, held(t.text()))
			}
		}
		entry = mix(entry, 1) // where one side ends
	}
	side(slices.Backward(before), prev)
	side(slices.All(after), next)
	return entry, beside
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
