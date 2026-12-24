package act

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// typedMost is how many of the fields typed in for a request are kept.
const typedMost = 12

// typed is a field that was typed in for this request.
type typed struct {
	app   App
	field screen.Item
	// all is what it held then, and theirs what of that, from its start, was
	// the person's own.
	all, theirs string
	// out is whether its words go out when they are sent. What looks something
	// up, or says who gets it, does not.
	out bool
}

// wrote is what was typed in the app the work is in, by which its window knows
// an item again though what stands beside it was changed.
func (w *Worker) wrote() []screen.Typed {
	var out []screen.Typed
	for _, t := range w.typed {
		if t.app == w.app {
			out = append(out, screen.Typed{Field: t.field, Text: t.all})
		}
	}
	return out
}

// place is where a field that was typed in is in a window of the app the work
// is in, or -1.
func (w *Worker) place(v screen.View, t typed) int {
	if t.app != w.app {
		return -1
	}
	return v.Place(t.field, w.wrote()...)
}

// put does a step about a field.
func (w *Worker) put(ctx context.Context, v screen.View, field screen.Item, s steps.Step) error {
	switch {
	case !field.Kind.TakesText():
		return fmt.Errorf("%s is no field to type in", quote(field.Label()))
	case s.Verb == steps.Enter:
		return w.enter(ctx, field, steps.Keys{Key: "return"})
	case field.Kind == screen.Password:
		return errors.New("that is a password field, and those are never filled in")
	case s.Verb == steps.Add:
		return w.add(ctx, v, field, s.Text)
	}
	return w.write(ctx, v, field, s.Text)
}

// write puts text in a field in place of what is there. In a document the
// person's own words stay, and it goes after them.
func (w *Worker) write(ctx context.Context, v screen.View, field screen.Item, s string) error {
	if words.Same(text(field), s) {
		return nil
	}
	keep := ""
	if field.Kind == screen.Document {
		keep = w.theirs(field)
		s = onlyNew(keep, s)
	}
	return w.fill(ctx, v, field, keep, s, keep)
}

// add puts text at the end of what a field holds.
func (w *Worker) add(ctx context.Context, v screen.View, field screen.Item, s string) error {
	if s = onlyNew(text(field), s); strings.TrimSpace(s) == "" {
		return errors.New("that is in there already")
	}
	return w.fill(ctx, v, field, text(field), s, w.theirs(field))
}

// fill puts text in a field after what of it is kept. theirs is what of that
// is the person's own.
func (w *Worker) fill(ctx context.Context, v screen.View, field screen.Item, keep, s, theirs string) error {
	if w.givesAway(field, s) {
		q := Question{Text: "Search for " + screen.Quote(s, wordsMost) + "?", Yes: "Search", Item: field, Holds: s}
		if _, err := w.yes(ctx, q, nil); err != nil {
			return err
		}
		w.asked = append(w.asked, s)
		var err error
		if v, field, err = w.again(ctx, field); err != nil {
			return err
		}
	}
	got, err := w.act(ctx, v, wait{most: showsIn}, func() error {
		return w.on.Write(ctx, w.app, field, utf8.RuneCountInString(keep), s)
	})
	if err != nil {
		return err
	}
	if !got.changed && got.then == nil {
		return fmt.Errorf("the words did not arrive in %s", quote(field.Label()))
	}
	w.typed = slices.DeleteFunc(w.typed, func(t typed) bool { return w.place(v, t) == v.Place(field) })
	w.typed = append(w.typed, typed{
		app: w.app, field: field, all: keep + s, theirs: theirs,
		out: !looksUp(field) && !addressee.MatchString(field.Label()),
	})
	w.typed = w.typed[max(0, len(w.typed)-typedMost):]
	did := "Typed "
	if keep != "" {
		did = "Added "
	}
	w.did(did + screen.Quote(s, wordsMost) + got.unseen())
	return got.then
}

// givesAway is whether words looked up here go to a site that is not to have
// them unasked: any that the person did not say. A search on the web sends them
// as they are typed, to suggest more. One within an app only looks there.
func (w *Worker) givesAway(field screen.Item, s string) bool {
	return w.app.Kind == Browser && looksUp(field) && !theirs(s, w.allSaid()+" "+strings.Join(w.asked, " "))
}

// theirs is what a field holds, from its start, that is the person's own. It
// is all of it, unless it holds just what was typed there for this request.
func (w *Worker) theirs(field screen.Item) string {
	has := text(field)
	for _, t := range w.typed {
		if t.app == w.app && words.Same(t.all, has) {
			has = t.theirs
			break
		}
	}
	if strings.TrimSpace(has) == "" {
		return ""
	}
	return has
}

// goesOut is the boxes whose words go out with a deed, as the window has them,
// from its top: all that were typed in for this request, and any other text
// that is being written there, since the person may have begun it. It is with
// something that sends, and with Return, which in the Subject of a mail sends
// the letter too.
func (w *Worker) goesOut(v screen.View, d deed) []screen.Item {
	at := -1
	switch {
	case !d.byKeys() && sending(d.it.Label()) == "":
		return nil
	case d.byKeys():
		if at = v.Place(d.it, w.wrote()...); at < 0 || looksUp(v[at]) {
			return nil
		}
	}
	typed := map[int]bool{}
	for _, t := range w.typed {
		typed[w.place(v, t)] = t.out
	}
	var out []screen.Item
	others := false // than a field of theirs that Return is pressed in, which may do anything
	for i, t := range v {
		written := typed[i] || t.Kind == screen.Document && t.Of == ""
		if (written || i == at) && text(t) != "" {
			out, others = append(out, t), others || written
		}
	}
	if !others {
		return nil
	}
	return out
}

// onlyNew leaves out what a text holds already, for an agent that wrote all of
// it again, and starts a line of its own where the text has lines.
func onlyNew(has, s string) string {
	old, now := strings.Fields(has), strings.Fields(s)
	if n := len(old); n > 0 && len(now) >= n && strings.EqualFold(strings.Join(now[:n], " "), strings.Join(old, " ")) {
		s = strings.Join(now[n:], " ")
	}
	switch {
	case len(old) == 0 || s == "" || strings.ContainsAny(s[:1], " \n"):
		return s
	case strings.Contains(has, "\n"):
		return "\n" + s
	}
	return " " + s
}

// enter presses Return in a field, alone or with others held down. In a chat
// that sends what it holds, so it is asked about unless it only looks
// something up. A page may call any box "search", so a box for long text never
// counts as one.
func (w *Worker) enter(ctx context.Context, field screen.Item, k steps.Keys) error {
	v, now, err := w.again(ctx, field)
	if err != nil {
		return err
	}
	d := deed{it: now, keys: k, what: "Pressed " + k.String() + " in " + called(now)}
	if !looksUp(now) || w.givesAway(now, text(now)) {
		return w.agree(ctx, d)
	}
	got, err := w.carry(ctx, v, d, sentIn, nil)
	if err != nil {
		return err
	}
	if !got.changed && got.then == nil {
		return fmt.Errorf("pressing %s in %s changed nothing that can be seen", k, called(now))
	}
	w.did(d.what + got.unseen())
	return got.then
}
