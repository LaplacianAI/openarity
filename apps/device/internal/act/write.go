package act

import (
	"context"
	"errors"
	"fmt"
	"regexp"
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
// person's own words stay, and it goes after them, unless that is a short box
// of a form, as the few lines about oneself in a profile are.
func (w *Worker) write(ctx context.Context, v screen.View, field screen.Item, s string) error {
	hint, err := w.hintAlone(ctx, field)
	if err != nil {
		return err
	}
	return w.writeOver(ctx, v, field, s, hint)
}

// writeOver is write where it is known whether the field shows its hint alone.
func (w *Worker) writeOver(ctx context.Context, v screen.View, field screen.Item, s string, hint bool) error {
	if !hint && words.Same(text(field), s) {
		return nil
	}
	if hint && strings.TrimSpace(s) == "" {
		w.did(quote(field.Label()) + " is empty already: what it shows is its hint")
		return nil
	}
	keep := ""
	if field.Kind == screen.Document && !hint && (!inForm(v, field) || !w.told(field)) {
		keep = w.theirs(field)
		s = onlyNew(keep, s)
	}
	if s == "" && keep != "" && keep == text(field) {
		return fmt.Errorf("what %s holds was not typed for this, and stays", quote(field.Label()))
	}
	return w.fill(ctx, v, field, filling{keep: keep, words: s, theirs: keep, hint: hint})
}

// formMost is how many letters a box of a form holds that is written anew: as many as an agent is
// shown of it, so that it knows all that goes.
const formMost = 400

// aboutOneself is the name of a box for the few lines a profile has, which are written anew. Of any
// other box nobody can tell that what it holds is not their draft.
var aboutOneself = regexp.MustCompile(`(?i)^(?:(?:your |short )?(?:bio|biography)|about(?: (?:me|you|yourself))?|(?:profile )?(?:headline|tagline|summary)|profile description) ?:?$`)

// told is whether what a field holds is what its agent was last shown there, so that it knows what
// goes. What was typed for the request it knows too.
func (w *Worker) told(field screen.Item) bool {
	if w.theirs(field) == "" {
		return true
	}
	return w.list.Told(field)
}

// inForm is whether a box about oneself is one of several to fill in, and holds little.
func inForm(v screen.View, field screen.Item) bool {
	at := v.Place(field)
	if at < 0 || !aboutOneself.MatchString(named(field.Label())) || utf8.RuneCountInString(text(field)) > formMost {
		return false
	}
	form := false
	for i, t := range v {
		if i == at || !t.Kind.TakesText() || mayLookUp(t) || v.Part(i) != v.Part(at) {
			continue
		}
		if addressed(v, i) { // it is a letter
			return false
		}
		form = true
	}
	return form
}

// hintAlone is whether what a field shows is its hint, and no text that is there.
func (w *Worker) hintAlone(ctx context.Context, field screen.Item) (bool, error) {
	if strings.TrimSpace(text(field)) == "" {
		return false, nil
	}
	if err := w.still(ctx); err != nil {
		return false, err
	}
	if err := w.mayUse(ctx, w.app); err != nil {
		return false, Held(err.Error())
	}
	return w.on.Blank(ctx, w.app, field)
}

// add puts text at the end of what a field holds.
func (w *Worker) add(ctx context.Context, v screen.View, field screen.Item, s string) error {
	if hint, err := w.hintAlone(ctx, field); err != nil {
		return err
	} else if hint {
		return w.writeOver(ctx, v, field, s, true)
	}
	if s = onlyNew(text(field), s); strings.TrimSpace(s) == "" {
		return errors.New("that is in there already")
	}
	return w.fill(ctx, v, field, filling{keep: text(field), words: s, theirs: w.theirs(field)})
}

// filling is what goes in a field.
type filling struct {
	keep, words string // the words go after what is kept
	theirs      string // what of that is the person's own
	hint        bool   // the field is empty, and shows its hint
}

// fill puts text in a field.
func (w *Worker) fill(ctx context.Context, v screen.View, field screen.Item, f filling) error {
	s, keep, stands := f.words, f.keep, f.keep
	if f.hint {
		stands = text(field) // so that nothing is deleted, should it be text after all
	}
	if w.givesAway(field, s) {
		if err := w.once(ctx, w.lookingUp(ctx, v, field, s)); err != nil {
			return err
		}
		w.asked = append(w.asked, s)
		var err error
		if v, field, err = w.again(ctx, field); err != nil {
			return err
		}
	}
	until := wait{most: showsIn}
	if mayLookUp(field) { // what is found comes a moment after the words
		was := besides(v, field)
		until.enough = func(now screen.View) bool { return !slices.Equal(besides(now, field), was) }
	}
	got, err := w.act(ctx, v, until, func() error {
		return w.on.Write(ctx, w.app, field, utf8.RuneCountInString(stands), s)
	})
	if err != nil {
		return err
	}
	arrived := got.changed || got.then != nil
	if !arrived && f.hint && words.Same(text(field), s) { // it shows these words either way, so the box itself is asked
		hint, err := w.hintAlone(ctx, field)
		if err != nil {
			return fmt.Errorf("whether the words are in %s is not known: %w", quote(field.Label()), err)
		}
		arrived = !hint
	}
	if !arrived {
		if s == "" {
			return fmt.Errorf("nothing was deleted in %s", quote(field.Label()))
		}
		return fmt.Errorf("the words did not arrive in %s", quote(field.Label()))
	}
	w.typed = slices.DeleteFunc(w.typed, func(t typed) bool { return w.place(v, t) == v.Place(field) })
	w.typed = append(w.typed, typed{app: w.app, field: field, all: keep + s, theirs: f.theirs})
	w.typed = w.typed[max(0, len(w.typed)-typedMost):]
	did := "Typed " + screen.Quote(s, wordsMost)
	if w.names {
		did += " in " + quote(field.Label())
	}
	switch old := text(field); {
	case s == "" && keep != "":
		did = "Took out of " + quote(field.Label()) + " what was typed there"
	case s == "":
		did = "Emptied " + quote(field.Label())
		if field.Kind == screen.Document && strings.TrimSpace(old) != "" {
			did += ", which held " + screen.Quote(old, formMost)
		}
	case keep != "" && w.names:
		did = "Added " + screen.Quote(s, wordsMost) + " in " + quote(field.Label())
	case keep != "":
		did = "Added " + screen.Quote(s, wordsMost)
	case field.Kind == screen.Document && !f.hint && strings.TrimSpace(old) != "": // or nobody could put it back
		did += " in place of " + screen.Quote(old, formMost)
	}
	w.did(did + got.unseen())
	return got.then
}

// besides is what a window shows beside a field.
func besides(v screen.View, field screen.Item) []string {
	var out []string
	at := v.Place(field)
	for i, t := range v {
		if i != at && t.Label() != "" && !t.Kind.TakesText() {
			out = append(out, t.Label())
		}
	}
	return out
}

// givesAway is whether words looked up here go to a site that is not to have
// them unasked: any that the person did not say. A search on the web sends them
// as they are typed, to suggest more. One within an app only looks there.
func (w *Worker) givesAway(field screen.Item, s string) bool {
	return w.app.Kind == Browser && mayLookUp(field) && !theirs(s, w.allSaid()+" "+strings.Join(w.asked, " "))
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
