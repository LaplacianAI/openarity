package act

import (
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
// like, or may, whose name does not say what.
func where(v screen.View, it screen.Item) string {
	at, called := v.Place(it), 0
	for _, t := range v {
		if t.Kind == it.Kind && t.Label() == it.Label() {
			called++
		}
	}
	if at < 0 || it.Of != "" || called < 2 && !danger.MatchString(it.Label()) && !vague.MatchString(it.Label()) {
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
	_, all := g.whom()
	name, said := d.it.Label(), g.said()
	q.Yes = name
	if d.byKeys() {
		if q.Yes = "Press " + d.keys.String(); g.does != none {
			q.Yes, _, _ = strings.Cut(g.does.says, " ") // Send, or Post
		}
	}
	switch {
	case g.does != none && said != "":
		q.Text = ended(said) + g.notes() + " " + g.does.says + g.toward() + "?"
	case g.does.always && all != "":
		q.Text = g.notes() + " " + strings.Replace(g.does.says, " it", "", 1) + g.toward() + ", with no message?"
	case said != "" && d.byKeys():
		q.Text = ended(said) + g.notes() + " Press " + d.keys.String() + "?"
	case said != "":
		near := where(v, d.it)
		if slices.ContainsFunc(g.boxes, func(b box) bool { return strings.Contains(near, screen.Quote(text(b.Item), besideMost)) }) ||
			slices.ContainsFunc(g.files, func(f string) bool { return strings.Contains(near, screen.Quote(f, besideMost)) }) {
			near = "" // it is in the question already
		}
		q.Text = ended(said) + g.notes() + " Press " + called(d.it) + near + "?"
	case d.byKeys() && !d.inWindow():
		does := ""
		if d.why != "" {
			does = " to " + quote(d.why)
		}
		q.Text, q.Yes = g.notes()+" Press "+d.keys.String()+does+" in "+w.app.Name+"?", "Press"
	case d.byKeys() && looksUp(d.it) && text(d.it) != "":
		return w.lookingUp(ctx, v, d.it, text(d.it))
	case d.byKeys():
		q.Text = g.notes() + " Press " + d.keys.String() + " in " + called(d.it) + "?"
	case d.it.Kind == screen.Command:
		q.Text = g.notes() + " " + quote(name) + " in " + w.app.Name + "?"
	default:
		q.Text = g.notes() + " Press " + called(d.it) + where(v, d.it) + "?"
	}
	q.Text = strings.TrimSpace(q.Text)
	// A yes is compared with all of it as the window has it. The person is shown
	// it without the signs that turn round how a text is read.
	holds := g.all()
	about := append([]string{q.Text, holds, all}, g.files...)
	for _, s := range g.set {
		about = append(about, s.says)
		q.Set = append(q.Set, screen.Seen(s.says))
	}
	for _, f := range g.files {
		q.Files = append(q.Files, screen.Seen(f))
	}
	q.Holds, q.To, q.about = screen.Seen(holds), screen.Seen(all), strings.Join(about, "\x00")
	for _, r := range g.to {
		for one := range strings.SplitSeq(r.who, ",") {
			if one = strings.TrimSpace(screen.Seen(one)); one != "" {
				q.Whom = append(q.Whom, one)
			}
		}
	}
	q.Sends, q.Grave, q.out = g.does.someone, forGood(w.app, v, d), g.does != none
	return q
}

// ended is a part of a question with a full stop, where what it quotes last has no
// end of its own.
func ended(s string) string {
	if last, _ := utf8.DecodeLastRuneInString(strings.TrimRight(s, "”")); strings.ContainsRune(".!?…।。！？؟", last) {
		return s
	}
	return s + "."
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
	q := Question{Text: "Search " + where + " for " + screen.Quote(what, wordsMost) + "?", Yes: "Search", Item: field, Holds: screen.Seen(what)}
	q.about = q.Text + "\x00" + what
	return q
}

// is whether two questions are about the same. A yes to one is to all that goes
// along with it, whatever of that fitted in its text.
func (q Question) is(o Question) bool { return q.about == o.about }

// Same is whether a yes to one of them is one to the other.
func (q Question) Same(o Question) bool { return q.about != "" && q.is(o) }

// spends is under which names a deed is noted once it is done, and under which one is looked for
// before it. What sends words or hands them out is one with all that got to any of the same people,
// and with what went out to nobody who could be seen, whatever its button. Where it shows nobody
// itself it is one with all that went out. Anything else is one with the same button.
func (q Question) spends() (notes, looks []string) {
	const any, unseen = "any", "unseen"
	switch {
	case len(q.Whom) > 0:
		notes, looks = []string{any}, []string{unseen}
		for _, who := range q.Whom {
			to := "to\x00" + words.Fold(who)
			notes, looks = append(notes, to), append(looks, to)
		}
	case q.out:
		notes, looks = []string{any, unseen}, []string{any}
	default:
		notes = []string{q.Yes + "\x00" + q.Item.Label() + "\x00" + q.Item.Of}
		looks = notes
	}
	return notes, looks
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
		if isHeld(err) {
			return err
		}
		w.had(a.Of)
		w.did(d.what + g.went(got, d) + got.unseen())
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
// anything else. While the person thinks, the question follows all that goes
// along, which they may change by hand, and where the button is.
func (w *Worker) ask(ctx context.Context, q Question, d deed) (Answer, error) {
	along := q.Holds != "" || q.To != "" || len(q.Files) > 0 || len(q.Set) > 0
	if !along && q.Item.Kind == "" {
		return w.yes(ctx, q, nil)
	}
	q = w.placed(ctx, q)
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
			now := w.placed(watching, w.question(watching, v, d))
			if !along { // it is about the button alone, whatever comes and goes around that
				at := now.Item
				now = shown
				now.Item.X, now.Item.Y, now.Item.W, now.Item.H = at.X, at.Y, at.W, at.H
			}
			if !now.is(shown) || !now.isWhere(shown) {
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

// placed is a question whose item has no size where nobody sees it, as its app is behind
// another.
func (w *Worker) placed(ctx context.Context, q Question) Question {
	if front, err := w.on.Front(ctx); err != nil || front != w.app {
		q.Item.W, q.Item.H = 0, 0
	}
	return q
}

// isWhere is whether the items of two questions are at the same place.
func (q Question) isWhere(o Question) bool {
	a, b := q.Item, o.Item
	return a.X == b.X && a.Y == b.Y && a.W == b.W && a.H == b.H
}

// once is yes for a deed that is then done as it is, and not asked about anew: what they said is
// spent with it.
func (w *Worker) once(ctx context.Context, q Question) error {
	_, err := w.yes(ctx, q, nil)
	if err == nil {
		w.had(q)
	}
	return err
}

// yes puts a question and gives the yes to it, or an error for anything else.
func (w *Worker) yes(ctx context.Context, q Question, changed <-chan Question) (Answer, error) {
	q.Said, q.Grave = w.saidFor(q), q.Grave || grave.MatchString(q.Yes+" "+q.Item.Label())
	a, err := w.who.Ask(ctx, q, changed)
	switch {
	case err != nil:
		return a, err
	case a.Said != "":
		w.aloud = a.Aloud
		w.refused()
		return a, otherWords(a.Said)
	case !a.Yes:
		w.refused()
		return a, errRefused
	}
	return a, w.still(ctx) // they may have said something else since
}
