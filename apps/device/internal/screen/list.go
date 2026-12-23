package screen

import (
	"fmt"
	"regexp"
	"slices"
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
// with a number for each it can use. "press 12" is Items[11].
type List struct {
	Text  string
	Items []Item
}

// addressBar is a browser's own field. The web step goes to an address at
// once, so on the list it would only be a detour.
var addressBar = regexp.MustCompile(`(?i)^(?:address and search bar|smart search field|address(?: bar| field)?|search (?:or enter|with .* or enter) .*address.*)$`)

// List writes the view for an agent. A web page comes before what its browser
// has around it, and its texts are joined up with their links inside, as they
// are read: "…the [12 lunar programme] of…".
func (v View) List() List {
	l := &lister{view: v, usable: map[int]bool{}, rows: map[string]int{}, shown: map[string]bool{}, block: -1}
	for _, i := range v.Usable() {
		if v[i].Kind.TakesText() && v.in(i, Page) < 0 && addressBar.MatchString(v[i].Label()) {
			continue
		}
		l.usable[i] = true
		l.rows[named(v[i])]++
	}
	for _, i := range v.pageFirst() {
		if l.text.Len() > listMost {
			l.flush()
			l.text.WriteString("(more below)\n")
			break
		}
		l.add(i)
	}
	l.flush()
	return List{Text: l.text.String(), Items: l.items}
}

func (v View) pageFirst() []int {
	page, rest := make([]int, 0, len(v)), []int(nil)
	for i := range v {
		if v.in(i, Page) >= 0 {
			page = append(page, i)
		} else {
			rest = append(rest, i)
		}
	}
	return append(page, rest...)
}

type lister struct {
	view   View
	usable map[int]bool
	rows   map[string]int // how many usable items have a name
	text   strings.Builder
	items  []Item
	shown  map[string]bool // the texts that are on the list already

	// A page's text and links in one block, still growing, and their letters.
	block   int
	run     []piece
	letters int
}

// piece is some text, or a link with its number.
type piece struct {
	text string
	link int
}

func named(t Item) string { return string(t.Kind) + " " + t.Label() }

// round makes a page's own brackets round ones: "[3 Cancel]" in its text
// would pass for link 3 of the list.
var round = strings.NewReplacer("[", "(", "]", ")")

func (l *lister) add(i int) {
	t := l.view[i]
	if inline := t.Kind == Text || t.Kind == Link && l.usable[i]; inline && l.view.in(i, Page) >= 0 {
		l.join(i)
		return
	}
	switch {
	case l.usable[i]:
		l.flush()
		l.items = append(l.items, t)
		fmt.Fprintf(&l.text, "%d %s\n", len(l.items), l.line(i))
	case t.Kind == Dialog:
		l.flush()
		fmt.Fprintf(&l.text, "dialog %q in front:\n", words.Cut(t.Label(), labelMost))
	case t.Kind == Text || t.Kind == Heading:
		if len(t.Says()) > 1 && !l.partOfUsable(i) {
			l.flush()
			l.say(words.Cut(t.Says(), labelMost))
		}
	}
}

// line is what the list says of an item beside its number.
func (l *lister) line(i int) string {
	t := l.view[i]
	kind := t.Kind
	if kind.TakesText() {
		kind = Field // what can be done with it is the same
	}
	out := fmt.Sprintf("%s %q", kind, words.Cut(t.Label(), labelMost))
	if row := l.view.in(i, Row); row >= 0 && row != i && l.rows[named(t)] > 1 {
		out += fmt.Sprintf(" of %q", words.Cut(l.view[row].Label(), labelMost/2))
	}
	switch {
	case t.Kind == Password:
		out += " (password)"
	case t.Kind.TakesText() && t.Lines != "":
		out += fmt.Sprintf(" holds %q", ending(t.Lines, holdsMost))
	case t.Kind.TakesText() && t.Value != "" && t.Value != t.Label():
		out += fmt.Sprintf(" holds %q", words.Cut(t.Value, labelMost))
	case t.State == On:
		out += " (on)"
	case t.State == Off:
		out += " (off)"
	case !t.Kind.TakesText() && t.Value != "" && t.Value != t.Label():
		out += fmt.Sprintf(" (now %q)", words.Cut(t.Value, labelMost))
	}
	if t.Focused {
		out += " (cursor here)"
	}
	return out
}

// join puts a page's text or link beside what stands in the same block.
func (l *lister) join(i int) {
	t := l.view[i]
	if t.Kind == Text && (t.Says() == "" || l.partOfUsable(i)) {
		return
	}
	p := piece{text: round.Replace(words.Cut(t.Says(), textMost))}
	if t.Kind == Link {
		l.items = append(l.items, t)
		p = piece{text: round.Replace(words.Cut(t.Label(), labelMost)), link: len(l.items)}
	}
	n := utf8.RuneCountInString(p.text)
	if t.Parent != l.block || l.letters+n > textMost {
		l.flush()
		l.block = t.Parent
	}
	l.run, l.letters = append(l.run, p), l.letters+n
}

// flush writes the block that was growing: a link alone as an item of its own,
// anything else as one text.
func (l *lister) flush() {
	run := l.run
	l.run, l.block, l.letters = nil, -1, 0
	if len(run) == 1 && run[0].link > 0 {
		fmt.Fprintf(&l.text, "%d link %q\n", run[0].link, run[0].text)
		return
	}
	parts := make([]string, len(run))
	for i, p := range run {
		if parts[i] = p.text; p.link > 0 {
			parts[i] = fmt.Sprintf("[%d %s]", p.link, p.text)
		}
	}
	l.say(strings.Join(parts, " "))
}

// say writes a text, once.
func (l *lister) say(text string) {
	if text != "" && !l.shown[text] {
		l.shown[text] = true
		fmt.Fprintf(&l.text, "text %q\n", text)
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

// Menus are the commands an app offers in its menus, read as a View is.
type Menus []Item

const (
	menusMost = 2600 // bytes of all the menus
	menuMost  = 36   // commands of one menu
	underMost = 14   // commands of a menu within it
)

// String writes them for an agent, a line for each menu: what can be chosen
// now, and in brackets what is under it.
func (m Menus) String() string {
	inside := map[int][]int{}
	for i, t := range m {
		inside[t.Parent] = append(inside[t.Parent], i)
	}
	var list func(menu, most int) []string
	list = func(menu, most int) (out []string) {
		for _, i := range inside[menu] {
			t := m[i]
			switch {
			case i <= menu || len(out) >= most:
			case t.Kind == Menu:
				out = append(out, list(i, most-len(out))...)
			case t.Name == "" || !t.Enabled:
			default:
				if under := list(i, underMost); len(under) > 0 {
					out = append(out, t.Name+" ("+strings.Join(under, ", ")+")")
				} else {
					out = append(out, t.Name)
				}
			}
		}
		return out
	}
	var b strings.Builder
	for i, t := range m {
		if t.Kind != MenuName || t.Name == "" || b.Len() >= menusMost {
			continue
		}
		if all := list(i, menuMost); len(all) > 0 {
			fmt.Fprintf(&b, "%s: %s\n", t.Name, strings.Join(all, ", "))
		}
	}
	return b.String()
}

var betweenMenus = regexp.MustCompile(`\s*[>→›]\s*`)

// Find is the command an agent names by its path, as "View > as List", and the
// name of the menu in the bar that it is in.
func (m Menus) Find(path string) (command Item, menu string, ok bool) {
	clean := func(s string) string {
		return strings.ToLower(strings.TrimSpace(strings.NewReplacer("…", "", "...", "").Replace(s)))
	}
	parts := slices.DeleteFunc(betweenMenus.Split(path, -1), func(s string) bool { return clean(s) == "" })
	if len(parts) == 0 {
		return Item{}, "", false
	}
	want, bar := clean(parts[len(parts)-1]), ""
	if len(parts) > 1 {
		bar = clean(parts[0])
	}
	view := View(m)
	for _, fits := range []func(string) bool{
		func(s string) bool { return s == want },
		func(s string) bool { return strings.HasPrefix(s, want) },
	} {
		var got []int
		for i, t := range m {
			if t.Kind != Command || t.Name == "" || !fits(clean(t.Name)) {
				continue
			}
			if top := view.in(i, MenuName); bar == "" || top >= 0 && clean(m[top].Name) == bar {
				got = append(got, i)
			}
		}
		if len(got) == 1 || len(got) > 1 && clean(m[got[0]].Name) == want {
			if top := view.in(got[0], MenuName); top >= 0 {
				menu = m[top].Name
			}
			return m[got[0]], menu, true
		}
	}
	return Item{}, "", false
}
