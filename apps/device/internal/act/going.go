package act

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// text is what a field holds, with its lines where it has them. That of one for
// a password is told nobody, if ever hands give it.
func text(field screen.Item) string {
	if field.Kind == screen.Password {
		return ""
	}
	return cmp.Or(field.Lines, field.Value)
}

// going is what goes along with a deed, as the window has it: all that a yes is
// given to. The question is written from it, and a yes compared with it, so
// that nothing is lost to the length of a sentence.
type going struct {
	boxes []box // with the words in them, from the top
	to    []recipient
	files []string // names of files that stand there, and may go along
	// set is how it is set: what is ticked or chosen, whom it is from, and when
	// it goes, where the window says so.
	set []setting
	// does is what the deed does with the words: none where they are what a form
	// holds.
	does way
}

// box is a field whose words go along. written is that they were typed for this
// request, or are a text that is being written, and were not there already.
type box struct {
	screen.Item
	written bool
}

// setting is a thing of the window that says so, and in which words. when is that
// they say when it goes.
type setting struct {
	screen.Item
	says string
	when bool
}

// sends is whether it sends words that were written. A Reply opens a box for
// them at first, and later sends it.
func (g going) sends() bool {
	return g.does != none && slices.ContainsFunc(g.boxes, func(b box) bool { return b.written })
}

// recipient is who gets it, by one field of the window: as is "Cc" or "Bcc", or
// nothing for the first of them.
type recipient struct{ as, who string }

// goes is what goes along with a deed, and nothing with one that throws
// something away or leaves it. With what sends it is all that was typed for
// this request and any text that is being written, since the person may have
// begun it; and with that, as with what pays or signs up, all that the same
// form holds: its Subject, its amount.
func (w *Worker) goes(v screen.View, d deed) going {
	name, all := d.it.Label(), calls(d.it)
	g := going{does: none}
	for _, one := range all {
		if g.does = sending(one); g.does != none {
			break
		}
	}
	switch {
	case d.byKeys() && (d.keys.Key != "return" || d.inWindow() && looksUp(d.it)),
		!d.byKeys() && g.does == none && (d.it.Kind == screen.Command || !slices.ContainsFunc(all, handsOver)),
		!d.byKeys() && d.it.Kind == screen.Row && listed(name): // a chat is opened, whatever was said in it last
		return going{}
	case d.byKeys():
		g.does = none
	}
	// What was written, and what the deed is about, which may not stand in one
	// part of the window: the Send of a letter on a page, in the bar above it.
	at, written, parts := w.at(v, d), map[int]bool{}, map[int]bool{}
	for _, t := range w.typed {
		written[w.place(v, t)] = true
	}
	if g.does != none || d.byKeys() {
		for i, t := range v {
			written[i] = written[i] || t.Kind == screen.Document && t.Of == "" && text(t) != ""
		}
	}
	for i := range v {
		if i == at || written[i] {
			parts[v.Part(i)] = true
		}
	}
	for i, t := range v {
		if !t.Kind.TakesText() || text(t) == "" || looksUp(t) || addressed(v, i) {
			continue
		}
		if written[i] || i == at || parts[v.Part(i)] && (at < 0 || t.Of == v[at].Of) {
			g.boxes = append(g.boxes, box{t, written[i]})
		}
	}
	if d.byKeys() { // Return hands a form in, and sends a message, as its box says
		if i := slices.IndexFunc(g.boxes, func(b box) bool { return message(b.Item) }); i >= 0 {
			g.does = cmp.Or(sending(g.boxes[i].Label()), ways["send"])
		} else if at >= 0 && message(v[at]) || len(addressees(v)) > 0 {
			g.does = ways["send"] // with no words yet
		}
	}
	g.to, g.files = w.getsIt(v, parts, g), files(v, parts)
	_, to := g.whom()
	g.set = settings(v, parts, at, to)
	return g
}

// message is whether a box is for words to someone, and none of a form's.
func message(t screen.Item) bool {
	return t.Kind == screen.Document || t.Kind.TakesText() && (boxFor.MatchString(t.Label()) || aMessage.MatchString(t.Label()))
}

// at is the place of what a deed is about in its window: its item, the field
// that keys go to, or where something is being written, though it may be empty
// yet. It is -1 where there is none of them.
func (w *Worker) at(v screen.View, d deed) int {
	if d.inWindow() {
		return v.Place(d.it, w.wrote()...)
	}
	if at := w.cursor(v); at >= 0 {
		return at
	}
	written := func(t screen.Item) bool { return t.Kind == screen.Document && t.Of == "" }
	if at := slices.IndexFunc(v, func(t screen.Item) bool { return written(t) && text(t) != "" }); at >= 0 {
		return at
	}
	return slices.IndexFunc(v, func(t screen.Item) bool { return written(t) || t.Kind.TakesText() && ofMail.MatchString(t.Label()) })
}

// boxesMost is how many of the boxes a sentence has. A form may have dozens.
const boxesMost = 5

// said is the words that go along, for a sentence: the text alone where there
// is one, and it is no subject, else each with the name of its box. Of too many it has those that were
// written now or that matter, and how many more there are. Who is paid or invited
// is a part of what a form holds.
func (g going) said() string {
	if len(g.boxes) == 1 && g.does != none && (message(g.boxes[0].Item) || !ofMail.MatchString(g.boxes[0].Label())) {
		return screen.Quote(text(g.boxes[0].Item), wordsMost)
	}
	var out []string
	if to, _ := g.whom(); to != "" && g.does == none {
		out = append(out, "To "+to)
	}
	named := len(out)
	more := len(g.boxes) - boxesMost
	for _, b := range g.boxes {
		if more > 0 && !b.written && !matters.MatchString(b.Label()) {
			more--
			continue
		}
		name := b.called()
		if !plain.MatchString(name) { // it may pass for a part of the question
			name = screen.Quote(name, besideMost)
		}
		out = append(out, name+" "+screen.Quote(text(b.Item), wordsMost))
	}
	if left := len(g.boxes) - len(out) + named; left > 0 {
		out = append(out, fmt.Sprintf("and %d more", left))
	}
	return strings.Join(out, ", ")
}

func (b box) called() string { return strings.TrimRight(words.Cut(b.Label(), besideMost), ": ") }

// all is all the words that go along, however many and however long.
func (g going) all() string {
	if len(g.boxes) == 1 {
		return text(g.boxes[0].Item)
	}
	var out []string
	for _, b := range g.boxes {
		out = append(out, b.called()+": "+text(b.Item))
	}
	return strings.Join(out, "\n")
}

// items are the boxes, and what says how it is set, as they stand in the window.
func (g going) items() []screen.Item {
	var out []screen.Item
	for _, b := range g.boxes {
		out = append(out, b.Item)
	}
	for _, s := range g.set {
		out = append(out, s.Item)
	}
	return out
}

// whom is who gets it, for a sentence, and everyone however many. In a sentence
// all is in quotes that might pass for a part of it.
func (g going) whom() (said, all string) {
	var short, long []string
	for _, r := range g.to {
		as, who := r.as, r.who
		if as != "" {
			as += " "
		}
		if long = append(long, as+who); utf8.RuneCountInString(who) > nameMost || slices.ContainsFunc(strings.Split(who, ", "), func(one string) bool { return !plain.MatchString(one) }) {
			who = quote(who)
		}
		short = append(short, as+who)
	}
	return strings.Join(short, ", "), strings.Join(long, ", ")
}

// notes is what else a person has to know before they say yes.
func (g going) notes() string {
	var out string
	if n := len(g.files); n > 0 {
		var names []string
		for _, f := range g.files[:min(n, filesMost)] {
			names = append(names, quote(f))
		}
		if n > filesMost {
			names = append(names, fmt.Sprintf("%d more", n-filesMost))
		}
		out += " The window shows " + strings.Join(names, ", ") + ", which may go along."
	}
	whens := 0
	for _, s := range g.set {
		switch {
		case s.State == screen.On && opensUp.MatchString(s.Label()):
			out += " " + quote(s.Label()) + " is on."
		case s.when:
			if whens++; whens <= whensMost {
				out += " The window says " + quote(s.says) + "."
			}
		}
	}
	switch more := whens - whensMost; {
	case more == 1:
		out += " It says one more thing about when it goes."
	case more > 1:
		out += fmt.Sprintf(" It says %d more things about when it goes.", more)
	}
	if g.does.someone && (g.does.always || len(g.boxes) > 0) && len(g.to) == 0 {
		out += " I cannot see who gets it."
	}
	return out
}

// filesMost is how many files a question names, and whensMost how often it says
// when something goes. It holds them all.
const (
	filesMost = 3
	whensMost = 3
)

// getsIt is who gets what goes along, as the window has it: what its own To, Cc
// and Bcc hold, and the addresses beside them. That is all a form has, which
// says so of who is paid or invited. What is sent goes, else, to whom the box of
// the words is for; else to whose mail or chat was opened last, while the window
// is still headed by their name. That one comes last because a mail from Dana
// can be forwarded to anyone. It is nobody when the window does not tell.
func (w *Worker) getsIt(v screen.View, parts map[int]bool, g going) []recipient {
	var out []recipient
	fields := false
	for i, t := range v {
		if !addressed(v, i) || !parts[v.Part(i)] {
			continue
		}
		fields = true
		who, _ := chips(v, i)
		if t.Value != "" {
			who = append(who, t.Value)
		}
		if len(who) == 0 {
			continue
		}
		as := ""
		if g := copies.FindString(t.Label()); g != "" {
			as = strings.ToUpper(g[:1]) + strings.ToLower(g[1:])
		}
		out = append(out, recipient{as, strings.Join(who, ", ")})
	}
	if fields || g.does == none {
		return out
	}
	for _, b := range g.boxes {
		if g := boxFor.FindStringSubmatch(b.Label()); g != nil && !noOne.MatchString(g[1]) {
			return []recipient{{who: g[1]}}
		}
	}
	if w.whose.app == w.app && v.Headed(w.whose.name) {
		return []recipient{{who: w.whose.name}}
	}
	return nil
}

// addressed is whether the field at a place says who gets what is written. The
// To of a journey does not: nothing is written beside it.
func addressed(v screen.View, i int) bool {
	if !v[i].Kind.TakesText() || !addressee.MatchString(v[i].Label()) {
		return false
	}
	if who, _ := chips(v, i); len(who) > 0 || anAddress.MatchString(v[i].Value) {
		return true
	}
	for j, t := range v {
		if v.Part(j) == v.Part(i) && (t.Kind == screen.Document || t.Kind.TakesText() && ofMail.MatchString(t.Label())) {
			return true
		}
	}
	return false
}

// addressees are what says in a window who gets it: the fields, and those who
// stand beside them.
func addressees(v screen.View) []screen.Item {
	var out []screen.Item
	for i, t := range v {
		if addressed(v, i) {
			_, beside := chips(v, i)
			out = append(append(out, t), beside...)
		}
	}
	return out
}

// chips are the addresses that stand right beside a field for them as things of
// their own, and those things: as most mail programs show who was entered
// already, with a picture perhaps, and a button that takes each out. Whom it is
// from stands there as well, and gets nothing.
func chips(v screen.View, field int) (who []string, on []screen.Item) {
	for _, step := range []int{-1, 1} {
		for i := field + step; i > 0 && i < len(v) && !v[i].Kind.TakesText() && v.Part(i) == v.Part(field) && !ofSender(v, i); i += step {
			found := anAddress.FindAllString(v[i].Label()+" "+v[i].Value, -1)
			if name := named(v[i].Label()); len(found) == 0 && v[i].Kind != screen.Image && (v[i].Kind != screen.Button || name != "" && !removes.MatchString(name)) {
				break
			}
			if len(found) > 0 {
				on = append(on, v[i])
			}
			for _, one := range found {
				if !slices.Contains(who, one) {
					who = append(who, one)
				}
			}
		}
	}
	return who, on
}

// ofSender is whether an item says whom something is from, by itself or beside
// the name for it.
func ofSender(v screen.View, i int) bool {
	return fromWhom.MatchString(v[i].Label()) || isSender.MatchString(v[i].Label()) || v[i-1].Kind == screen.Text && isSender.MatchString(v[i-1].Says())
}

// holds are the kinds whose name speaks for all that is in them.
var holds = map[screen.Kind]bool{screen.Window: true, screen.Page: true, screen.Dialog: true, screen.Row: true}

// files are the names of files that stand in the parts of a window that a deed is
// about. Which of them go along it cannot tell. A row is one only after a field
// that is written in, where most programs show what is attached: before that
// stand the lists of the page.
func files(v screen.View, parts map[int]bool) []string {
	var out []string
	begun := map[int]bool{} // the parts that had such a field already
	for i, t := range v {
		part, name := v.Part(i), t.Says()
		switch {
		case !parts[part], t.Of != "":
			continue
		case t.Kind.TakesText():
			begun[part] = begun[part] || !mayLookUp(t)
			continue
		case t.Kind == screen.Row && begun[part]:
			name = t.Label()
		case holds[t.Kind]:
			continue
		}
		if aFile.MatchString(name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// settings are what says how it is set, in the parts of a window that a deed is
// about: what is ticked, what a button shows as chosen, whom it is from, and when
// it goes. to is who gets it, who is no setting. Other texts are not in it, as
// most change by themselves: who is typing, what costs how much elsewhere. One
// that says whom or when is, but only where it stands under a field that is
// written in, or beside a name for it: above that stands what was written before,
// each with its sender and its time.
func settings(v screen.View, parts map[int]bool, at int, to string) []setting {
	var out []setting
	begun := map[int]bool{} // the parts that had such a field already
	for i, t := range v {
		if t.Kind.TakesText() {
			begun[v.Part(i)] = begun[v.Part(i)] || !mayLookUp(t)
			continue
		}
		if i == at || !parts[v.Part(i)] || holds[t.Kind] || t.Of != "" && (at < 0 || t.Of != v[at].Of) {
			continue
		}
		s, named := setting{Item: t, says: t.Label()}, false
		if t.Value != "" && t.Value != s.says {
			s.says += ": " + t.Value
		}
		if i > 0 && v[i-1].Kind == screen.Text { // "From" or "Send at:", beside it
			before := strings.TrimRight(v[i-1].Says(), ": ")
			if named = setsHow.MatchString(before); named || before != v[i-1].Says() {
				s.says = before + ": " + s.says
			}
		}
		s.when = s.tellsWhen()
		switch {
		case t.State == screen.On:
			s.says += ": on"
		case t.State == screen.Off:
			s.says += ": off"
		case named, s.chosen():
		case (s.when || s.tellsFrom(to)) && (t.Kind == screen.Button || begun[v.Part(i)]):
		default:
			continue
		}
		out = append(out, s)
	}
	return out
}

// chosen is whether a button shows what was chosen in it, as a pop-up does. What
// counts by itself was not: how many there are, or how long ago it was.
func (s setting) chosen() bool {
	if s.Kind != screen.Button || s.Value == "" || s.Value == s.Name || aWhile.MatchString(s.Value) {
		return false
	}
	return !aCount.MatchString(s.Value) || strings.ContainsFunc(s.Label(), unicode.IsLetter) && !badge.MatchString(s.Label())
}

// tellsFrom is whether it says whom something is from: in words for it, or by the
// address of someone who does not get it.
func (s setting) tellsFrom(to string) bool {
	whose := anAddress.FindString(s.says)
	return fromWhom.MatchString(s.says) || whose != "" && !strings.Contains(to, whose)
}

// tellsWhen is whether it says when something goes: in words for it, or, on a
// button, as a day and nothing else, "Thu, Dec 31, 9:00 AM". That needs a date or
// a time: "Today" stands above every chat.
func (s setting) tellsWhen() bool {
	day, date, time := aDay.MatchString(s.says), aDate.MatchString(s.says), aTime.MatchString(s.says)
	if later.MatchString(s.says) {
		return day || date || time
	}
	alone := !strings.ContainsFunc(besideTime.ReplaceAllString(aDay.ReplaceAllString(s.says, ""), ""), unicode.IsLetter)
	return s.Kind == screen.Button && alone && (date || day && time)
}

// went is what is said of the words that went along with a deed. An item of a
// list may only have opened, whatever it says: another chat has an empty box
// too.
func (g going) went(got brought, d deed) string {
	switch {
	case len(g.boxes) == 0:
		return ""
	case g.does == none:
		return ", with " + g.said()
	}
	s := ": " + g.said()
	if got.changed && (d.byKeys() || d.it.Label() == head(d.it.Label())) {
		s += " " + cmp.Or(g.does.went, "has gone out")
	} else {
		s += " may have gone out"
	}
	return s + g.toward()
}

// toward is who gets it, after what is done: " to Dana Kim, Cc lee@example.com",
// or ", Cc lee@example.com".
func (g going) toward() string {
	to, _ := g.whom()
	switch {
	case to == "":
		return ""
	case g.to[0].as != "":
		return ", " + to
	}
	return " to " + to
}
