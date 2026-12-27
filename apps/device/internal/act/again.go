package act

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// Went is one thing that was done with nobody asked and nothing written: what, and to
// what, by its kind and its name. An app and an address have no kind. Asked the same
// again it can be done at once (Again), and may go by one of several names then, the
// surest first.
type Went struct {
	Do    steps.Verb  `json:"do"`
	Kind  screen.Kind `json:"kind,omitempty"`
	Names []string    `json:"names"`
}

// Went is what was done so for this request, in order, up to the first thing that was
// not: that they were asked about, that wrote something, or that went wrong.
func (w *Worker) Went() []Went { return slices.Clone(w.went) }

// freely notes something that was done so. What one press turns on and the next one
// off is not the same the next time.
func (w *Worker) freely(do steps.Verb, it screen.Item) {
	turns := it.State != screen.Neither && it.Kind != screen.Choice
	if w.apart = w.apart || turns || it.Kind.TakesText(); !w.apart {
		w.went = append(w.went, Went{do, it.Kind, []string{it.Label()}})
	}
}

// front is whether an address is the front page of a site, and says nothing more.
func front(u *url.URL) bool {
	return u.Scheme == "https" && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == ""
}

// For has the work go on for who: the same person, reached in another way. What they
// let be used is asked anew.
func (w *Worker) For(who Person) { w.who, w.may = who, map[string]bool{} }

// againIn is how long something is waited for that another press brought the last time.
const againIn = 300 * time.Millisecond

// Again does what went so before, by the same rules as ever, and gives what was done.
// Each thing is there at once or it ends, and the error is why. Whoever that would ask
// something has to say no to it.
func (w *Worker) Again(ctx context.Context, way []Went) (done []string, err error) {
	w.done = nil
	for i, next := range way {
		if err = w.repeat(ctx, next, i > 0); err != nil {
			break
		}
	}
	return w.done, err
}

func (w *Worker) repeat(ctx context.Context, next Went, waits bool) error {
	switch {
	case len(next.Names) == 0:
		return errors.New("that has no name")
	case next.Do == steps.Web:
		return w.browse(ctx, next.Names[0])
	case next.Do == steps.Menu:
		return w.menu(ctx, next.Names[0])
	case next.Kind == "":
		name, ok := w.on.Installed(next.Names[0])
		if !ok {
			return fmt.Errorf("there is no app %s", quote(next.Names[0]))
		}
		return w.launch(ctx, name)
	}
	v, it, err := w.there(ctx, next, waits)
	if err != nil {
		return err
	}
	if next.Do == steps.Open {
		return w.open(ctx, v, it)
	}
	return w.press(ctx, v, it)
}

// there is the one item that goes by one of the names of next, and the window it is
// in. It is called that or begins with it. What only has the name in it is another
// thing: a mail about Friday, for who asks how their Friday looks.
func (w *Worker) there(ctx context.Context, next Went, waits bool) (screen.View, screen.Item, error) {
	for began := time.Now(); ; {
		v, err := w.look(ctx)
		if err != nil {
			return nil, screen.Item{}, err
		}
		for _, name := range next.Names {
			it, ok, err := w.goesBy(v, name, false)
			if ok && err == nil && it.Kind == next.Kind && screen.Fits(it.Label(), name) > screen.Within {
				return v, it, behind(v, it)
			}
		}
		if !waits || time.Since(began) > againIn {
			return nil, screen.Item{}, fmt.Errorf("%s is not there", quote(next.Names[0]))
		}
		if err := pause(ctx, lookEvery); err != nil {
			return nil, screen.Item{}, err
		}
	}
}
