package act

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

const (
	nameMost   = 160 // letters of a name in a sentence about it
	besideMost = 60  // letters of what stands beside it
	wordsMost  = 240 // letters of a text in one. A question has all of it beside that
)

// quote is a name in a sentence, for the person and for the agent.
func quote(s string) string { return screen.Quote(s, nameMost) }

// called is an item in a sentence, with the row it is in: which Delete it is.
func called(it screen.Item) string {
	if it.Of != "" {
		return quote(it.Label()) + " of " + screen.Quote(it.Of, nameMost/2)
	}
	return quote(it.Label())
}

// where is what stands around an item that is in no row, so that a person knows
// which it is: one of several with its name, or one that deletes, pays or the
// like, whose name does not say what.
func where(v screen.View, it screen.Item) string {
	at, called := v.Place(it), 0
	for _, t := range v {
		if t.Kind == it.Kind && t.Label() == it.Label() {
			called++
		}
	}
	if at < 0 || it.Of != "" || called < 2 && !danger.MatchString(it.Label()) {
		return ""
	}
	before, after := v.Around(at)
	switch {
	case before != "" && after != "":
		return ", between " + screen.Quote(before, besideMost) + " and " + screen.Quote(after, besideMost)
	case before != "":
		return ", after " + screen.Quote(before, besideMost)
	case after != "":
		return ", before " + screen.Quote(after, besideMost)
	}
	return ""
}

// text is what a field holds, with its lines where it has them.
func text(field screen.Item) string {
	if field.Lines != "" {
		return field.Lines
	}
	return field.Value
}

// going is what goes along with a deed, as the window has it: all that a yes is
// given to. The question is written from it, and a yes compared with it, so
// that nothing is lost to the length of a sentence.
type going struct {
	boxes []box // with the words in them, from the top
	to    []recipient
	files []string // names of files that stand there, and may go along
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
	name := d.it.Label()
	g := going{does: sending(name)}
	switch {
	case d.byKeys() && (d.keys.Key != "return" || d.inWindow() && looksUp(d.it)),
		!d.byKeys() && g.does == none && (d.it.Kind == screen.Command || !handsOver(name)):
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
	if g.does != none {
		g.to, g.files = w.getsIt(v, parts, g.boxes), files(v, parts)
	}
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
// is one, else each with the name of its box. Of too many it has those that were
// written now, and how many more there are.
func (g going) said() string {
	if len(g.boxes) == 1 && g.does != none {
		return screen.Quote(text(g.boxes[0].Item), wordsMost)
	}
	var out []string
	more := len(g.boxes) - boxesMost
	for _, b := range g.boxes {
		if more > 0 && !b.written {
			more--
			continue
		}
		out = append(out, b.called()+" "+screen.Quote(text(b.Item), wordsMost))
	}
	if left := len(g.boxes) - len(out); left > 0 {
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

// items are the boxes as they stand in the window.
func (g going) items() []screen.Item {
	var out []screen.Item
	for _, b := range g.boxes {
		out = append(out, b.Item)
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
	if g.does.someone && (g.does.always || len(g.boxes) > 0) && len(g.to) == 0 {
		out += " I cannot see who gets it."
	}
	return out
}

// filesMost is how many files a question names. It holds them all.
const filesMost = 3

// question is what is asked before a deed, as the window has it now.
func (w *Worker) question(ctx context.Context, v screen.View, d deed) Question {
	q := Question{}
	if d.inWindow() {
		if now, ok := w.now(v, d.it); ok {
			d.it = now
		}
		q.Item = d.it
	}
	g := w.goes(v, d)
	to, all := g.whom()
	q.Holds, q.To, q.Files = g.all(), all, g.files
	name, said := d.it.Label(), g.said()
	q.Yes = name
	if d.byKeys() {
		if q.Yes = "Press " + d.keys.String(); g.does != none {
			q.Yes, _, _ = strings.Cut(g.does.says, " ") // Send, or Post
		}
	}
	switch {
	case g.does != none && said != "" && to != "":
		q.Text = said + g.notes() + " " + g.does.says + " to " + to + "?"
	case g.does != none && said != "":
		q.Text = said + g.notes() + " " + g.does.says + "?"
	case g.does.always && to != "":
		q.Text = g.notes() + " Send to " + to + ", with no message?"
	case said != "" && d.byKeys():
		q.Text = said + ". Press " + d.keys.String() + "?"
	case said != "":
		near := where(v, d.it)
		if slices.ContainsFunc(g.boxes, func(b box) bool { return strings.Contains(near, screen.Quote(text(b.Item), besideMost)) }) {
			near = "" // it is in the question already
		}
		q.Text = said + ". Press " + called(d.it) + near + "?"
	case d.byKeys() && !d.inWindow():
		q.Text, q.Yes = g.notes()+" Press "+d.keys.String()+" in "+w.app.Name+"?", "Press"
	case d.byKeys() && looksUp(d.it) && text(d.it) != "":
		q = w.lookingUp(ctx, v, d.it, text(d.it))
	case d.byKeys():
		q.Text = g.notes() + " Press " + d.keys.String() + " in " + called(d.it) + "?"
	case d.it.Kind == screen.Command:
		q.Text = g.notes() + " " + quote(name) + " in " + w.app.Name + "?"
	default:
		q.Text = g.notes() + " Press " + called(d.it) + where(v, d.it) + "?"
	}
	q.Text = strings.TrimSpace(q.Text)
	q.about = strings.Join(append([]string{q.Text, q.Holds, q.To}, g.files...), "\x00")
	return q
}

// lookingUp is the question before words that the person did not say are looked
// up: it says where they go.
func (w *Worker) lookingUp(ctx context.Context, v screen.View, field screen.Item, what string) Question {
	where := "the web"
	if at := v.Place(field, w.wrote()...); at >= 0 && v.Part(at) >= 0 {
		where = "this page"
		if p, err := w.on.Page(ctx, w.app, v[v.Part(at)]); err == nil {
			if u, err := url.Parse(p.Address); err == nil && u.Hostname() != "" {
				where = site(u.Hostname())
			}
		}
	}
	return Question{Text: "Search " + where + " for " + screen.Quote(what, wordsMost) + "?", Yes: "Search", Item: field, Holds: what}
}

// is whether two questions are about the same. A yes to one is to all that goes
// along with it, whatever of that fitted in its text.
func (q Question) is(o Question) bool { return q.about == o.about }

// getsIt is who gets what goes along, as the window has it: what its own To, Cc
// and Bcc hold, and the addresses beside them; else whom the box of the words is
// for; else, for what is sent to someone, whose mail or chat was opened last,
// while the window is still headed by their name. That one comes last because a
// mail from Dana can be forwarded to anyone. It is nobody when the window does
// not tell.
func (w *Worker) getsIt(v screen.View, parts map[int]bool, boxes []box) []recipient {
	var out []recipient
	fields := false
	for i, t := range v {
		if !addressed(v, i) || !parts[v.Part(i)] {
			continue
		}
		fields = true
		who := chips(v, i)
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
	if fields {
		return out
	}
	for _, b := range boxes {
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
	if anAddress.MatchString(v[i].Value) {
		return true
	}
	for j, t := range v {
		if v.Part(j) == v.Part(i) && (t.Kind == screen.Document || t.Kind.TakesText() && ofMail.MatchString(t.Label())) {
			return true
		}
	}
	return false
}

// addressees are the fields of a window that say who gets it.
func addressees(v screen.View) []screen.Item {
	var out []screen.Item
	for i, t := range v {
		if addressed(v, i) {
			out = append(out, t)
		}
	}
	return out
}

// chips are the addresses that stand right beside a field for them as things of
// their own, as most mail programs show who was entered already.
func chips(v screen.View, field int) []string {
	var out []string
	for _, step := range []int{-1, 1} {
		for i := field + step; i > 0 && i < len(v) && !v[i].Kind.TakesText() && v.Part(i) == v.Part(field); i += step {
			found := anAddress.FindAllString(v[i].Label()+" "+v[i].Value, -1)
			if len(found) == 0 {
				break
			}
			for _, who := range found {
				if !slices.Contains(out, who) {
					out = append(out, who)
				}
			}
		}
	}
	return out
}

// holds are the kinds whose name speaks for all that is in them.
var holds = map[screen.Kind]bool{screen.Window: true, screen.Page: true, screen.Dialog: true, screen.Row: true}

// files are the names of files that stand in the parts of a window that a deed is
// about, outside their lists and boxes. Which of them go along it cannot tell.
func files(v screen.View, parts map[int]bool) []string {
	var out []string
	for i, t := range v {
		name := t.Says()
		if !parts[v.Part(i)] || t.Of != "" || t.Kind.TakesText() || holds[t.Kind] ||
			!aFile.MatchString(name) || slices.Contains(out, name) {
			continue
		}
		out = append(out, name)
	}
	return out
}

// askAgain is how often one question is put anew because what it is about
// changed.
const askAgain = 6

// agree asks for a yes to a deed, and does it. The yes counts for what was on
// show and nothing else: when that changed since, it is asked about anew. Once
// done it is never done again, even where nothing shows that it was.
func (w *Worker) agree(ctx context.Context, d deed) error {
	for range askAgain {
		v, now, err := w.fresh(ctx, d)
		if err != nil {
			return err
		}
		a, err := w.ask(ctx, w.question(ctx, v, now), now)
		if err != nil {
			return err
		}
		// They took their time: as it is now.
		if v, now, err = w.fresh(ctx, d); err != nil {
			return err
		}
		if !w.question(ctx, v, now).is(a.Of) {
			continue
		}
		g := w.goes(v, now)
		got, err := w.carry(ctx, v, now, sentIn, append(g.items(), addressees(v)...))
		if errors.Is(err, ErrChanged) {
			continue
		}
		w.did(d.what + g.went(got) + got.unseen())
		switch {
		case err != nil: // hands that fail do not say how far they came
			return fmt.Errorf("%w (%w). %s", errUnknown, err, onlyOnce)
		case !got.changed && got.then == nil && (len(g.boxes) > 0 || d.inWindow()):
			return fmt.Errorf("%w. %s", errUnknown, onlyOnce)
		}
		return got.then
	}
	return errors.New("what was asked about kept changing, so nothing was done")
}

const onlyOnce = "It may have worked, so it must not be done again"

// went is what is said of the words that went along with a deed.
func (g going) went(got brought) string {
	switch {
	case len(g.boxes) == 0:
		return ""
	case g.does == none:
		return ", with " + g.said()
	}
	s := ": " + g.said()
	if got.changed {
		s += " has gone out"
	} else {
		s += " may have gone out"
	}
	if to, _ := g.whom(); to != "" {
		s += " to " + to
	}
	return s
}

// fresh is a deed and its window as they are now.
func (w *Worker) fresh(ctx context.Context, d deed) (screen.View, deed, error) {
	var v screen.View
	var err error
	if d.inWindow() {
		v, d.it, err = w.again(ctx, d.it)
	} else {
		v, err = w.reach(ctx)
	}
	return v, d, err
}

// watchEvery is how often what a question is about is looked at while the
// person thinks.
const watchEvery = 250 * time.Millisecond

// ask puts a question about a deed and gives the yes to it, or an error for
// anything else. While the person thinks, the question follows the words it is
// about and who gets them, which they may change by hand.
func (w *Worker) ask(ctx context.Context, q Question, d deed) (Answer, error) {
	if q.Holds == "" && q.To == "" && len(q.Files) == 0 {
		return w.yes(ctx, q, nil)
	}
	watching, stop := context.WithCancel(ctx)
	changed, over := make(chan Question, 1), make(chan struct{})
	go func() {
		defer close(over)
		for shown := q; pause(watching, watchEvery) == nil; {
			v, err := w.read(watching)
			if errors.Is(err, errPrivate) {
				return
			}
			if err != nil {
				continue
			}
			if now := w.question(watching, v, d); !now.is(shown) {
				shown = now
				select { // only the newest matters
				case <-changed:
				default:
				}
				changed <- now
			}
		}
	}()
	a, err := w.yes(ctx, q, changed)
	stop()
	<-over
	return a, err
}

// yes puts a question and gives the yes to it, or an error for anything else.
func (w *Worker) yes(ctx context.Context, q Question, changed <-chan Question) (Answer, error) {
	a, err := w.who.Ask(ctx, q, changed)
	switch {
	case err != nil:
		return a, err
	case a.Said != "":
		return a, otherWords(a.Said)
	case !a.Yes:
		return a, errRefused
	}
	return a, nil
}
