package act

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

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

// question is what is asked before a deed: with all the words that go out, as
// the window has them now, and who it says gets them.
func (w *Worker) question(v screen.View, d deed) Question {
	var q Question
	if d.inWindow() {
		if now, ok := w.now(v, d.it); ok {
			d.it = now
		}
		q.Item = d.it
	}
	out := w.goesOut(v, d)
	var all, quoted []string
	for _, box := range out {
		all, quoted = append(all, text(box)), append(quoted, screen.Quote(text(box), wordsMost))
	}
	q.Holds = strings.Join(all, "\n")

	name, does := d.it.Label(), sending(d.it.Label()) // what it does with the words
	if d.byKeys() {
		if does = ""; len(out) > 0 {
			does = "Send it"
		}
	}
	sends := len(out) > 0 && strings.HasPrefix(does, "Send") || does == "Send it"
	q.To = w.getsIt(v, d, out, sends)
	to, comma := "", ""
	if q.To != "" {
		to, comma = " to "+q.To, ", to "+q.To
	}
	switch {
	case len(out) > 0 && d.byKeys():
		q.Text, q.Yes = strings.Join(quoted, ", ")+" "+does+to+"?", "Send"
	case len(out) > 0:
		q.Text, q.Yes = strings.Join(quoted, ", ")+" "+does+to+"?", name
	case d.byKeys() && !d.inWindow():
		q.Text, q.Yes = "Press "+d.keys.String()+" in "+w.app.Name+"?", "Press"
	case d.byKeys():
		q.Holds = text(d.it)
		holds := screen.Quote(q.Holds, wordsMost)
		switch q.Text, q.Yes = "Press "+d.keys.String()+" in "+called(d.it), "Press "+d.keys.String(); {
		case q.Holds != "" && looksUp(d.it):
			q.Text, q.Yes = "Search for "+holds, "Search"
		case q.Holds != "" && q.To == "":
			q.Text += ", which holds " + holds
		}
		q.Text += comma + "?"
	case d.it.Kind == screen.Command:
		q.Text, q.Yes = quote(name)+" in "+w.app.Name+comma+"?", name
	default:
		if q.Text, q.Yes = "Press "+called(d.it), name; q.To == "" {
			q.Text += where(v, d.it)
		}
		q.Text += comma + "?"
	}
	if sends && q.To == "" {
		q.Text += " I cannot see who gets it."
	}
	return q
}

// is whether two questions show the same. A yes to one is to what it showed.
func (q Question) is(o Question) bool { return q.Text == o.Text && q.Holds == o.Holds && q.To == o.To }

var (
	// addressee is the name of a field that says who gets it.
	addressee = regexp.MustCompile(`(?i)^(?:(?:to|cc|bcc)(?: recipients?| field)?|recipients?|send to) ?:?$`)
	// boxFor is the name of a box that says whom its words are for.
	boxFor = regexp.MustCompile(`(?i)^(?:(?:write|type|send)(?: an?)?(?: message| reply)? to|reply to|message(?: to)?) (.+?)[ .…]*$`)
	// noOne is what may stand there and is nobody.
	noOne = regexp.MustCompile(`(?i)^(?:an?|this|body|text|input|field|box|here|content|editor|area|thread)\b`)
)

// getsIt is who gets what goes out, as the window has it: what its own To, Cc
// and Bcc hold; else whom the box of the words is for; else, for what is sent
// to someone, whose mail or chat was opened last, while the window is still
// headed by their name. That one comes last because a mail from Dana can be
// forwarded to anyone. It is nobody when the window does not tell, or when
// nothing goes out.
func (w *Worker) getsIt(v screen.View, d deed, out []screen.Item, sends bool) string {
	if !sends && len(out) == 0 && (!d.byKeys() || !d.inWindow()) {
		return ""
	}
	if to := addressees(v); len(to) > 0 {
		var all []string
		for _, t := range to {
			if t.Value != "" {
				all = append(all, t.Value)
			}
		}
		return words.Cut(strings.Join(all, ", "), nameMost)
	}
	for _, box := range out {
		if g := boxFor.FindStringSubmatch(box.Label()); g != nil && !noOne.MatchString(g[1]) {
			return g[1]
		}
	}
	if sends && w.whose.app == w.app && v.Headed(w.whose.name) {
		return w.whose.name
	}
	return ""
}

// addressees are the fields of a window that say who gets it.
func addressees(v screen.View) []screen.Item {
	return slices.DeleteFunc(slices.Clone(v), func(t screen.Item) bool { return !t.Kind.TakesText() || !addressee.MatchString(t.Label()) })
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
		a, err := w.ask(ctx, w.question(v, now), now)
		if err != nil {
			return err
		}
		// They took their time: as it is now.
		if v, now, err = w.fresh(ctx, d); err != nil {
			return err
		}
		q := w.question(v, now)
		if !q.is(a.Of) {
			continue
		}
		out := w.goesOut(v, now)
		got, err := w.carry(ctx, v, now, sentIn, append(slices.Clone(out), addressees(v)...))
		if errors.Is(err, ErrChanged) {
			continue
		}
		if err != nil {
			return err
		}
		w.did(d.what + q.wentOut(out, got) + got.unseen())
		if !got.changed && got.then == nil && (len(out) > 0 || d.inWindow()) {
			return fmt.Errorf("%w. It may have worked, so it must not be done again", errUnknown)
		}
		return got.then
	}
	return errors.New("what was asked about kept changing, so nothing was done")
}

// wentOut is what is said of the words that a deed sent.
func (q Question) wentOut(out []screen.Item, got brought) string {
	if len(out) == 0 {
		return ""
	}
	s := ": " + screen.Quote(q.Holds, wordsMost)
	if got.changed {
		s += " has gone out"
	} else {
		s += " may have gone out"
	}
	if q.To != "" {
		s += " to " + q.To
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
	if q.Holds == "" && q.To == "" {
		return w.yes(ctx, q, nil)
	}
	watching, stop := context.WithCancel(ctx)
	changed, over := make(chan Question, 1), make(chan struct{})
	go func() {
		defer close(over)
		for shown := q; pause(watching, watchEvery) == nil; {
			v, err := w.on.Read(watching, w.app)
			if err != nil {
				continue
			}
			if now := w.question(v, d); !now.is(shown) {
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
