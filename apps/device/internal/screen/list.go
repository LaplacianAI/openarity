package screen

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

const (
	listMost  = 13000 // bytes: what of a very long page an agent still reads at once
	labelMost = 160   // letters of one name
	textMost  = 700   // letters of one line of text, or of one paragraph
	holdsMost = 400   // letters of what a document holds: its end, where new words go
)

// List is a view written for an agent: a line for each thing worth knowing,
// with a number for each it can use.
type List struct {
	Text  string
	items []Item
}

// Len is how many items have a number.
func (l List) Len() int { return len(l.items) }

// Pick is the item with a number, from 1. called is what the agent took it
// for, when it said so: an item of another name is not the one it means.
func (l List) Pick(n int, called string) (Item, bool) {
	if n < 1 || n > len(l.items) {
		return Item{}, false
	}
	if t := l.items[n-1]; called == "" || goesBy(t.Label(), called) {
		return t, true
	}
	return Item{}, false
}

func goesBy(label, name string) bool {
	for _, fits := range byName(name) {
		if fits(label) {
			return true
		}
	}
	return false
}

// round makes brackets round ones. In what an agent is told the square ones
// are the list's own: "[3 Cancel]" on a page would pass for its link 3.
var round = strings.NewReplacer("[", "(", "]", ")")

// told is some text of the screen as an agent is told it, and the only way it
// is: in quotes and on one line, so that nothing someone else wrote can look
// like a line or a number of the list.
func told(s string, most int) string { return fmt.Sprintf("%q", bare(s, most)) }

// bare is told without the quotes, for what stands in a text that has them.
func bare(s string, most int) string { return round.Replace(words.Cut(oneLine(s), most)) }

// addressBar is a browser's own field. The web step goes to an address at
// once, so on the list it would only be a detour.
var addressBar = regexp.MustCompile(`(?i)^(?:address and search bar|smart search field|address(?: bar| field)?|search (?:or enter|with .* or enter) .*address.*)$`)

// List writes the view for an agent. A box in front comes first, then a web
// page, whose texts are joined up with their links inside, as they are read:
// "…the [12 lunar programme] of…". Of a page too long for the list, it is the
// part the person sees and what comes after.
func (v View) List() List {
	l := v.write(0)
	if above := v.above(); l.full && above > 0 {
		l = v.write(above)
	}
	return List{Text: l.text.String(), items: l.items}
}

// above is how many items of a page are above the part that shows, or 0 when
// none of those has anything to tell.
func (v View) above() int {
	_, rest := v.order()
	n, tells := 0, false
	for _, i := range rest {
		if v.in(i, Page) < 0 {
			break
		}
		if t := v[i]; t.Kind == Text || t.Kind == Heading || t.Kind.Usable() {
			if t.Y+t.H > v[0].Y {
				break
			}
			tells = true
		}
		n++
	}
	if !tells {
		return 0
	}
	return n
}

// write writes the view, without the first so many items of its page.
func (v View) write(above int) *lister {
	l := &lister{view: v, usable: map[int]bool{}, alike: map[string]int{}, shown: map[string]bool{}, block: -1}
	for _, i := range v.Usable() {
		if v[i].Kind.TakesText() && v.in(i, Page) < 0 && addressBar.MatchString(v[i].Label()) {
			continue
		}
		l.usable[i] = true
		l.alike[string(v[i].Kind)+" "+v[i].Label()]++
	}
	front, rest := v.order()
	for _, i := range front {
		l.add(i)
	}
	l.flush()
	if len(front) > 0 && len(rest) > 1 {
		l.line("behind it:")
	}
	if above > 0 {
		l.line("(more above: scroll up and look)")
	}
	for _, i := range rest[above:] {
		l.add(i)
	}
	l.flush()
	return l
}

type lister struct {
	view   View
	usable map[int]bool
	alike  map[string]int // how many usable items go by a kind and a name
	text   strings.Builder
	items  []Item
	shown  map[string]bool // the texts that are on the list already
	full   bool

	// A page's texts and links in one block, still growing, and their letters.
	block   int
	run     []int
	letters int
}

const more = "(more below: scroll down and look, or press it by its name)\n"

// line writes one line and gives the items on it their numbers, unless the
// list is full. An item has a number when its line is there, and only then.
func (l *lister) line(s string, items ...Item) {
	switch {
	case l.full:
	case l.text.Len()+len(s)+1+len(more) > listMost:
		l.full = true
		l.text.WriteString(more)
	default:
		l.text.WriteString(s + "\n")
		l.items = append(l.items, items...)
	}
}

func (l *lister) add(i int) {
	t := l.view[i]
	if inline := t.Kind == Text || t.Kind == Link && l.usable[i]; inline && l.view.in(i, Page) >= 0 {
		l.join(i)
		return
	}
	switch {
	case l.usable[i]:
		l.flush()
		l.line(fmt.Sprintf("%d %s", len(l.items)+1, l.item(i)), t)
	case t.Kind == Dialog:
		l.flush()
		l.line("dialog " + told(t.Label(), labelMost) + " in front:")
	case (t.Kind == Text || t.Kind == Heading) && len(t.Says()) > 1 && !l.partOfUsable(i):
		l.flush()
		l.say(told(t.Says(), labelMost))
	}
}

// item is what the list says of an item beside its number.
func (l *lister) item(i int) string {
	t := l.view[i]
	kind := t.Kind
	if kind.TakesText() {
		kind = Field // what can be done with it is the same
	}
	out := string(kind) + " " + told(t.Label(), labelMost) + l.which(t)
	switch {
	case t.Kind == Password:
		out += " (password)"
	case t.Kind.TakesText() && t.Lines != "":
		out += fmt.Sprintf(" holds %q", ending(t.Lines, holdsMost))
	case t.Kind.TakesText() && t.Value != "" && t.Value != t.Label():
		out += " holds " + told(t.Value, labelMost)
	case t.State == On:
		out += " (on)"
	case t.State == Off:
		out += " (off)"
	case !t.Kind.TakesText() && t.Value != "" && t.Value != t.Label():
		out += " (now " + told(t.Value, labelMost) + ")"
	}
	if t.Focused {
		out += " (cursor here)"
	}
	return out
}

// which tells an item from others of its name: by its row, or by its place
// among those that nothing else tells apart.
func (l *lister) which(t Item) string {
	out := ""
	if l.alike[string(t.Kind)+" "+t.Label()] < 2 {
		return out
	}
	if t.Of != "" {
		out = " of " + told(t.Of, labelMost/2)
	}
	if t.id.among > 1 {
		out += fmt.Sprintf(" (%d of %d)", t.id.nth, t.id.among)
	}
	return out
}

// join puts a page's text or link beside what stands in the same block.
func (l *lister) join(i int) {
	t := l.view[i]
	if t.Kind == Text && (t.Says() == "" || l.partOfUsable(i)) {
		return
	}
	n := min(utf8.RuneCountInString(t.Says()), textMost)
	if t.Kind == Link {
		n = min(utf8.RuneCountInString(t.Label()), labelMost)
	}
	if t.Parent != l.block || l.letters+n > textMost {
		l.flush()
		l.block = t.Parent
	}
	l.run, l.letters = append(l.run, i), l.letters+n
}

// flush writes the block that was growing: a link alone as an item of its own,
// anything else as one text.
func (l *lister) flush() {
	run := l.run
	l.run, l.block, l.letters = nil, -1, 0
	if len(run) == 1 && l.view[run[0]].Kind == Link {
		l.line(fmt.Sprintf("%d %s", len(l.items)+1, l.item(run[0])), l.view[run[0]])
		return
	}
	var parts []string
	var links []Item
	for _, i := range run {
		t := l.view[i]
		if t.Kind == Link {
			links = append(links, t)
			parts = append(parts, fmt.Sprintf("[%d %s]", len(l.items)+len(links), bare(t.Label(), labelMost)))
			continue
		}
		parts = append(parts, bare(t.Says(), textMost))
	}
	text := fmt.Sprintf("%q", strings.Join(parts, " "))
	if len(links) == 0 {
		l.say(text)
		return
	}
	l.line("text "+text, links...)
}

// say writes a text that is told, once.
func (l *lister) say(text string) {
	if text != `""` && !l.shown[text] {
		l.shown[text] = true
		l.line("text " + text)
	}
}

// partOfUsable is whether a text is in an item that can be used, whose name
// says it already.
func (l *lister) partOfUsable(i int) bool {
	for p := range l.view.around(i) {
		if p != i && l.usable[p] {
			return true
		}
	}
	return false
}

// ending is the last part of a long text, where new words go.
func ending(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return "…" + string(r[len(r)-most:])
	}
	return s
}
