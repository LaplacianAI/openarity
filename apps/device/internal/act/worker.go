package act

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

const (
	appearsIn = 2500 * time.Millisecond // an item a step names, until it is there
	showsIn   = 900 * time.Millisecond  // a window, until it shows what a step did
	sentIn    = 2500 * time.Millisecond // the same for what the person agreed to: it may go over the network
	frontIn   = 8 * time.Second         // an app, until it is in front: it may have to start
	loadsIn   = 9 * time.Second         // a web page

	lookEvery = 5 * time.Millisecond
	// restless is how long a page that never holds still is waited for after
	// its first change.
	restless = 300 * time.Millisecond
	// newIn is how long a second look waits for something new to see.
	newIn = 2 * time.Second
	// furtherMost is how far down something is looked for. Some pages have no end.
	furtherMost = 5
	// furtherFor is for how long, before the next page down. The way back takes as long again.
	furtherFor = 3 * time.Second
)

// Next is why the steps stopped, and so what comes next.
type Next uint8

const (
	More     Next = iota // the agent wrote no more: it should see how things stand
	Look                 // it wants a fresh list
	See                  // it wants a picture
	Answered             // it answered the person, which ends the request
	Heard                // the person said something, which the agent goes by from here
	Refused              // the person said no, which ends the request
	Failed               // a step went wrong: the agent may find another way
	Unknown              // something was done and its result cannot be seen. It is never done twice
	Stopped              // the request was stopped
)

// Report is what came of an agent's steps.
type Report struct {
	Next Next
	// Text is the answer, what the person said, or what went wrong. Aloud is that they did not
	// type what they said.
	Text  string
	Aloud bool
	// Done is what was done, a line for each step, in order.
	Done []string
	// Words is what the agent wrote that is no step.
	Words string
	// List is what its numbers are of from here on: of nothing, once the work went
	// to another window.
	List screen.List
}

// Worker does the steps of one request, in the app it began in and wherever it
// goes from there. It is used by one goroutine.
type Worker struct {
	on    Computer
	who   Person
	judge Judge

	app   App
	may   map[string]bool // by name, the apps the person was asked about for this request
	said  []*Said         // everything the person said for it
	aloud bool            // whether they said what they answered last, and did not type it
	typed []typed         // the fields typed in, a field once, the last one last
	asked []string        // the words they agreed to have looked up on the web
	whose *whose
	done  []string
	seen  uint64      // what the window showed that its agent has (Told), 0 before that
	shown *pictured   // the last picture its agent has, if any
	views []Picture   // what its agent was shown before that, the last one last
	after *Picture    // how the window looked right after the last step, or none where nobody may see it
	list  screen.List // what its agent was last shown of a window
	opens Home        // that the step now told of opened
	names bool        // the step now done names no field, so what is told of it does
	since since       // what was done since its agent last saw the window (Told)
	// worked is where on the screen the last step was done, and workedIn in which window.
	worked   Spot
	workedIn workplace
}

// whose is whose mail or chat was opened last, and in which app.
type whose struct {
	app  App
	name string
}

// New is a worker for what a person said, in the app in front of them. With no
// judge, the person is asked about every button no rule knows.
func New(on Computer, who Person, judge Judge, app App, said string) *Worker {
	return &Worker{on: on, who: who, judge: judge, app: app, may: map[string]bool{}, said: []*Said{NewSaid(said, false, nil)}, whose: &whose{}}
}

// Shares has it know what another worker knows of the screen, and the other way round:
// whose mail or chat was opened last. The second half of what they say may be another
// request. Only one of them does a step at a time.
func (w *Worker) Shares(with *Worker) { w.whose = with.whose }

// Saw has it point in the picture that another worker took, which its agent has, or in none: what it
// was shown before is no window of now.
func (w *Worker) Saw(with *Worker) {
	if with.shown != w.shown {
		w.puts(with.shown)
	}
}

// Hears adds to what the person said for this request. A name or a site they
// speak of later is as much theirs as one they began with.
func (w *Worker) Hears(said ...*Said) {
	for _, one := range said {
		if !slices.Contains(w.said, one) {
			w.said = append(w.said, one)
		}
	}
}

// Said is all that they said for this request.
func (w *Worker) Said() []*Said { return slices.Clone(w.said) }

// For has it work for these from here on, and not for what it was made for.
func (w *Worker) For(said []*Said) { w.said = slices.Clone(said) }

// allSaid is all they said that a step may go by. What may be no more than an echo of what stands on
// the screen, or of what was read out to them, is none of it (Said.echo).
func (w *Worker) allSaid() string {
	all := make([]string, 0, len(w.said))
	for _, one := range w.said {
		if !one.echo && !one.TakenBack() {
			all = append(all, one.text)
		}
	}
	return strings.Join(all, " ")
}

// saidFor is what they said for a deed, and have not had yet. A no takes back what they said
// before it.
func (w *Worker) saidFor(q Question) string {
	var out []string
	_, looks := q.spends()
	for i, one := range w.said {
		if i > 0 && denying.MatchString(strings.TrimSpace(one.text)) {
			out = nil
		}
		if left := strings.TrimSpace(one.left(looks)); left != "" {
			out = append(out, left)
		}
	}
	return strings.Join(out, " ")
}

// had is that a deed was done, so that what they said until now is not said for one like it.
func (w *Worker) had(q Question) {
	notes, _ := q.spends()
	for _, one := range w.said {
		one.spend(notes)
	}
}

// refused is that they said no, or something else in its place: nothing they said until now is
// said for any deed, whatever an agent asks next.
func (w *Worker) refused() {
	for _, one := range w.said {
		one.refuse()
	}
}

// At is that the person speaks of what is in front of them in another app by now,
// where the work goes on then.
func (w *Worker) At(app App) { w.app = app }

// Opened is the place that a step opened, while that is told (Person.Did). A site that led on to
// another one is none, nor is a search, nor a browser with nothing asked of it.
func (w *Worker) Opened() Home { return w.opens }

// App is where the work is now.
func (w *Worker) App() App { return w.app }

// Run does the steps an agent writes, each as soon as its line is there. list
// is what the agent's numbers are of. heard is what the person says meanwhile,
// which comes before the next step. When a step ends the run, the lines after
// it are left unread: whoever writes them stops then.
func (w *Worker) Run(ctx context.Context, list screen.List, lines, heard <-chan string) Report {
	w.done, w.list = nil, list
	var talk []string
	end := func(n Next, text string) Report {
		return Report{Next: n, Text: text, Aloud: w.aloud, Done: w.done, Words: strings.Join(talk, "\n"), List: list}
	}
	for {
		line, more, said := next(ctx, lines, heard)
		switch {
		case ctx.Err() != nil:
			return end(Stopped, "")
		case said != "":
			return end(Heard, said)
		case !more:
			return end(More, "")
		}
		s, err := steps.Parse(line)
		switch {
		case errors.Is(err, steps.ErrWords):
			if line = strings.TrimSpace(line); line != "" {
				talk = append(talk, line)
			}
			continue
		case err != nil:
			return end(Failed, err.Error())
		}
		if n, ok := ends[s.Verb]; ok {
			return end(n, s.Text)
		}
		after := w.after
		moved, err := w.do(ctx, list, s)
		if moved {
			list = screen.List{} // the numbers were of another window
		}
		if err != nil {
			return end(means(ctx, err))
		}
		if w.after == after { // else the step took one itself
			w.stepped(ctx)
		}
	}
}

// ends are the steps that do nothing on the computer: what each ends with.
var ends = map[steps.Verb]Next{steps.Look: Look, steps.See: See, steps.Say: Answered}

// next is the next line, or what the person said, which comes first.
func next(ctx context.Context, lines, heard <-chan string) (line string, more bool, said string) {
	var open bool
	select {
	case said, open = <-heard:
		if !open {
			return next(ctx, lines, nil) // nobody listens any more
		}
		return "", true, said
	case <-ctx.Done():
		return "", true, ""
	default:
	}
	select {
	case said, open = <-heard:
		if !open {
			return next(ctx, lines, nil)
		}
		return "", true, said
	case <-ctx.Done():
		return "", true, ""
	case line, more = <-lines:
		return line, more, ""
	}
}

var (
	errRefused = errors.New("the person said no")
	errUnknown = errors.New("nothing shows whether that worked")
)

// otherWords is what the person said where a yes or a no was asked for.
type otherWords string

func (o otherWords) Error() string { return "the person said: " + string(o) }

// means is what an error of a step means for the request.
func means(ctx context.Context, err error) (Next, string) {
	var other otherWords
	switch {
	case ctx.Err() != nil:
		return Stopped, ""
	case errors.As(err, &other):
		return Heard, string(other)
	case errors.Is(err, errRefused):
		return Refused, ""
	case errors.Is(err, errUnknown):
		return Unknown, err.Error()
	}
	return Failed, err.Error()
}

// do does one step. moved is whether the work went to another app or page.
func (w *Worker) do(ctx context.Context, list screen.List, s steps.Step) (moved bool, err error) {
	was := w.app
	defer func() { w.since.acted, w.since.hangs = true, w.since.hangsAfter(s) }()
	if s.Verb != steps.Type && s.Verb != steps.Add && s.Verb != steps.Hover && s.Verb != steps.Scroll {
		w.since.meant = screen.Item{} // the cursor may be anywhere from here on
	}
	switch s.Verb {
	case steps.Web:
		return true, w.browse(ctx, s.Text)
	case steps.Open:
		if s.On.Item == 0 {
			s.On.Name = s.Text
			name, err := w.meant(ctx, s.Text)
			if err != nil {
				return false, err
			}
			if name != "" {
				return true, w.launch(ctx, name)
			}
		}
		v, it, err := w.find(ctx, list, s.On, false)
		if err != nil && s.On.Item == 0 {
			return false, fmt.Errorf("no app is called %s, and %w. %s", quote(s.Text), err, w.installed(ctx))
		}
		if err != nil {
			return false, err
		}
		w.since.meant = it
		w.worksAt(v, it.X+it.W/2, it.Y+it.H/2)
		err = w.open(ctx, v, it)
		return w.app != was, err
	case steps.Menu:
		err = w.menu(ctx, s.Text)
	case steps.Key:
		err = w.keys(ctx, s.Text, s.Why)
	case steps.Scroll:
		if s.On.Point {
			err = w.point(ctx, s)
			break
		}
		err = w.scroll(ctx, s.Text == "up")
	case steps.Press:
		v, it, err := w.find(ctx, list, s.On, false)
		if err != nil {
			return false, err
		}
		w.since.meant = it
		w.worksAt(v, it.X+it.W/2, it.Y+it.H/2)
		err = w.press(ctx, v, it)
		return w.app != was, err
	case steps.Type, steps.Add, steps.Enter:
		v, it, err := w.find(ctx, list, s.On, true)
		if err != nil {
			return false, err
		}
		if s.Verb != steps.Enter { // which may go on from there
			w.since.meant = it
			w.worksAt(v, it.X+it.W/2, it.Y+it.H/2)
		}
		w.names = s.On.Here
		err = w.put(ctx, v, it, s)
		return w.app != was, err
	case steps.Click, steps.DoubleClick, steps.RightClick, steps.Hover, steps.Drag:
		if !s.On.Point || s.Verb == steps.Drag && !s.To.Point {
			return false, errors.New("the mouse goes by a place of the picture: press or open what has a number or a name")
		}
		err = w.point(ctx, s)
	case steps.Look, steps.See, steps.Say: // they end a run before they come here (ends)
	}
	return w.app != was, err
}

// did notes what was done, for the agent and for the person. It is noted
// whatever comes after it: what they are not told of may be done twice.
func (w *Worker) did(what string) {
	w.done = append(w.done, what)
	w.who.Did(what)
}

// look reads the window of the app the work is in. It is the only way to one:
// an app that is never touched, one the person has not allowed, and a private
// window are not read, or not looked at once read.
func (w *Worker) look(ctx context.Context) (screen.View, error) {
	if err := w.mayUse(ctx, w.app); err != nil {
		return nil, err
	}
	v, err := w.read(ctx)
	if err != nil && !errors.Is(err, errPrivate) {
		err = fmt.Errorf("%s: %w", w.app.Name, err)
	}
	if err == nil && w.since.was == nil {
		w.since.app, w.since.was = w.app, v
	}
	return v, err
}

var errPrivate = errors.New("that is a private window, and those are not looked at")

// read reads the window of the app the work is in, once that may be used, and for as
// long as it may. What a private one shows is given to nobody, and it may have become
// one since it was read last.
func (w *Worker) read(ctx context.Context) (screen.View, error) {
	if err := w.mayUse(ctx, w.app); err != nil {
		return nil, err
	}
	v, err := w.on.Read(ctx, w.app)
	if err == nil && private(v) {
		return nil, errPrivate
	}
	return v, err
}

// unusableError is why no work is done in an app.
type unusableError string

func (e unusableError) Error() string { return string(e) }

func errNever(app string) error { return unusableError(app + " is never touched") }

// mayUse is whether an app may be used. They are asked once for a request, and may take a
// yes back at any moment.
func (w *Worker) mayUse(ctx context.Context, app App) error {
	if app.Name == "" {
		return unusableError("no app is in front to work in: open one")
	}
	if untouchable(app) {
		return errNever(app.Name)
	}
	may, asked := w.may[app.Name]
	if !asked || may && !w.who.Uses(app) { // or that was so while they were asked for none
		var err error
		bare := false
		if app.PID != 0 && w.on.Pictures() {
			bare, _ = w.on.Bare(ctx, app) // of one that cannot be read nothing is said
		}
		if may, err = w.who.MayUse(ctx, app, bare); err != nil {
			return err
		}
		w.may[app.Name] = may
	}
	if !may {
		return unusableError("the person does not want " + app.Name + " used")
	}
	return nil
}

// find is the item a step is about, as it is now, and the window it is in. One
// that is not there yet is waited for.
func (w *Worker) find(ctx context.Context, list screen.List, on steps.Target, toType bool) (screen.View, screen.Item, error) {
	name, further := on.Name, true
	rest := ""   // that not all of the window was looked through, if so
	stayed := -1 // where the cursor is, though nobody knows that it is meant to be there (mayBeHere)
	var was screen.Item
	if on.Item > 0 {
		var err error
		if was, err = picked(list, on); err != nil {
			return nil, was, err
		}
		name = was.Label()
	}
	// match is how a view is searched, both here and on the way down. What a
	// step scrolled to by itself has to be surer than what was in sight: a number
	// is only the very item it was given to, and a field with no name is none.
	match := func(v screen.View) (screen.Item, bool, error) {
		if on.Here {
			stayed = -1
			switch at := v.Cursor(); {
			case at < 0:
			case !w.mayBeHere(v, v[at]):
				stayed = at
			default:
				return v[at], true, nil
			}
			return screen.Item{}, false, nil
		}
		if on.Item > 0 {
			if further {
				now, ok := w.now(v, was)
				return now, ok, nil
			}
			now, ok := v.Again(was, w.wrote()...)
			return now, ok, nil
		}
		now, ok, err := w.goesBy(v, name, toType)
		if !further && ok && now.Kind.TakesText() && now.Name == "" && now.Hint == "" {
			return screen.Item{}, false, nil
		}
		return now, ok, err
	}
	greyed := func(v screen.View) error {
		if slices.ContainsFunc(v, func(t screen.Item) bool { return !t.Enabled && t.Kind.Usable() && strings.EqualFold(t.Label(), name) }) {
			return fmt.Errorf("%s is greyed out", quote(name))
		}
		return nil
	}
	// below is greyed for what was scrolled to, where a number means its own item only.
	below := func(v screen.View) error {
		if on.Item == 0 {
			return greyed(v)
		}
		if i := v.Place(was, w.wrote()...); i >= 0 && !v[i].Enabled {
			return fmt.Errorf("%s is greyed out", quote(name))
		}
		return nil
	}
	var first, through screen.View // as it was at first, and what was gone through further down
	for began := time.Now(); ; {
		v, err := w.look(ctx)
		if err != nil {
			return nil, was, err
		}
		if first == nil {
			first = v
		}
		if through != nil {
			if err := elsewhere(through, v, name); err != nil {
				return nil, was, err
			}
		}
		now, ok, err := match(v)
		if ok {
			err = behind(v, now)
		}
		if ok || err != nil {
			return v, now, err
		}
		if time.Since(began) > appearsIn {
			if on.Here {
				return nil, was, noCursor(v, stayed)
			}
			if box := v.First(screen.Dialog); box >= 0 {
				return nil, was, fmt.Errorf("%s is not there; a box is in front: %s", quote(name), quote(v[box].Label()))
			}
			if err := greyed(v); err != nil {
				return nil, was, err
			}
			if further && !toType && on.Item == 0 && w.since.hangs {
				further, rest = false, unseenRest
			}
			if further {
				further, through = false, v // once: what it may bring is looked for above, as any other
				cut, err := w.further(ctx, v, ticking(first, v), name, match, below)
				if err != nil {
					return nil, was, err
				}
				if cut {
					rest = unseenRest
				}
				continue
			}
			if !toType && w.shown != nil && w.shown.app == w.app {
				return nil, was, fmt.Errorf("%s goes by no such name%s: look again, and click it where you see it in the picture", quote(name), rest)
			}
			return nil, was, fmt.Errorf("%s is not on the screen, or not as it was%s: look again", quote(name), rest)
		}
		if err := pause(ctx, 5*lookEvery); err != nil {
			return nil, was, err
		}
	}
}

// unseenRest is added to why something was not found, where the window goes on further than it was looked through.
const unseenRest = ", and the rest of the window was not looked through"

// noCursor is why nothing is done where the cursor is.
func noCursor(v screen.View, stayed int) error {
	if box := v.First(screen.Dialog); box >= 0 && (stayed < 0 || !v.Inside(stayed, box)) {
		return fmt.Errorf("the cursor is in no field of the box in front: %s. Nothing was done", quote(v[box].Label()))
	}
	if stayed >= 0 {
		return fmt.Errorf("the cursor is in %s, which may be the old one, so nothing was done there: look, and name the field you mean", quote(v[stayed].Label()))
	}
	return errors.New("the cursor is in no field: look, and name the field you mean")
}

// further goes down the window until it shows what match takes, as a person does who does not see it
// yet: many lists have only what is in sight. Where that comes nowhere, or it is there and greyed
// out, the window is left as it was, as near as its pages come to that. It fails where the window
// shows something else by then, or a box: they may have gone there, and nothing is pressed in what
// was not looked through. live is what changes there by itself. cut is that it took too long to go on.
func (w *Worker) further(
	ctx context.Context, start screen.View, live []screen.Item, name string,
	match func(screen.View) (screen.Item, bool, error), greyed func(screen.View) error,
) (cut bool, err error) {
	if is, err := w.on.Scrolls(ctx, w.app); err != nil || !is {
		return false, err
	}
	went, left := false, func() { w.did("Scrolled down") }
	page := func(v screen.View, up bool) (screen.View, error) {
		began, until := time.Now(), wait{most: scrollsIn, enough: func(now screen.View) bool { return moved(v, now, live) }}
		got, err := w.act(ctx, v, until, func() error {
			err := w.on.Scroll(ctx, w.app, up)
			went = went || err == nil
			return err
		})
		if err == nil && got.then == nil && !moved(v, got.view, live) {
			var changed bool
			if changed, got.then, err = w.wheels(ctx, v, up, nil, began); changed && err == nil && got.then == nil {
				got.view, err = w.look(ctx)
			}
		}
		if err = cmp.Or(err, got.then); err == nil {
			err = elsewhere(start, got.view, name)
		}
		if err != nil && went {
			left()
		}
		return got.view, err
	}
	v, down, since := start, 0, time.Now()
	var no error
	for range furtherMost {
		if time.Since(since) > furtherFor { // it reads or scrolls slowly: the agent finds it sooner by itself
			cut = true
			break
		}
		now, err := page(v, false)
		if err != nil {
			return false, err
		}
		if _, ok, err := match(now); ok || err != nil {
			w.did("Scrolled down to " + quote(name))
			return false, nil //nolint:nilerr // whoever looks for it finds out the same
		}
		if !moved(v, now, live) { // it goes no further
			break
		}
		down, v = down+1, now
		if no = greyed(v); no != nil {
			break
		}
	}
	cut = cut || down == furtherMost // it may go on for ever
	for range down {
		now, err := page(v, true)
		if err != nil {
			return false, err
		}
		if !moved(v, now, live) { // it does not go back
			left()
			break
		}
		v = now
	}
	return cut, no
}

// elsewhere says so where a window shows something else than what was looked through, or a box.
func elsewhere(start, now screen.View, name string) error {
	if now == nil || now.Title() != start.Title() {
		return fmt.Errorf("%s was looked for further down, and another window came: look again", quote(name))
	}
	if box := now.First(screen.Dialog); box >= 0 {
		return fmt.Errorf("%s was looked for further down, and a box came in front: %s", quote(name), quote(now[box].Label()))
	}
	return nil
}

// moved is whether a window was scrolled between two looks: something in it is at another height,
// something to use gave way to another, or more of it is gone than a sign that something loads. What
// was changing by itself before (live) tells nothing.
func moved(was, now screen.View, live []screen.Item) bool {
	ticks := func(t screen.Item) bool {
		return slices.ContainsFunc(live, func(l screen.Item) bool { return counted(l, t) })
	}
	heights := map[string][]float64{}
	of := func(t screen.Item) string { return string(t.Kind) + "\x00" + t.Label() }
	had := map[string]bool{}
	for _, t := range was {
		had[of(t)] = true
	}
	came := false
	for _, t := range now {
		heights[of(t)] = append(heights[of(t)], t.Y)
		came = came || t.Label() != "" && t.Kind.Usable() && !had[of(t)]
	}
	gone, left := 0, false
	for _, t := range was {
		if t.Label() == "" || t.Kind == screen.Window || t.Kind == screen.Page || ticks(t) {
			continue
		}
		switch at := heights[of(t)]; {
		case len(at) == 0:
			gone++
			left = left || t.Kind.Usable()
		case !slices.ContainsFunc(at, func(y float64) bool { return math.Abs(y-t.Y) <= 1 }):
			return true
		}
	}
	return gone > 2 || left && came
}

// ticking is what in a window counts by itself, as a clock or "Resend in 9": it is at the same place
// with other digits than at first, though nobody did anything.
func ticking(first, now screen.View) (live []screen.Item) {
	for _, t := range now {
		as := func(o screen.Item) bool { return counted(o, t) }
		if slices.ContainsFunc(first, as) && !slices.ContainsFunc(first, func(o screen.Item) bool { return as(o) && o.Label() == t.Label() }) {
			live = append(live, t)
		}
	}
	return live
}

// counted is whether two items are one but for the digits in what they say.
func counted(a, b screen.Item) bool {
	bare := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsDigit(r) {
				return -1
			}
			return r
		}, s)
	}
	return a.Kind == b.Kind && math.Abs(a.X-b.X) <= 1 && math.Abs(a.Y-b.Y) <= 1 && bare(a.Label()) == bare(b.Label())
}

// behind says so when a box is in front of an item. The box may hold the
// person's work, so it is for the agent to see, and nothing behind it is
// worked.
func behind(v screen.View, it screen.Item) error {
	if box := v.First(screen.Dialog); box >= 0 && !v.Inside(v.Place(it), box) {
		return fmt.Errorf("a box is in front of %s: %s", quote(it.Label()), quote(v[box].Label()))
	}
	return nil
}

// again is an item as it is now, and the window it is in.
func (w *Worker) again(ctx context.Context, it screen.Item) (screen.View, screen.Item, error) {
	v, err := w.look(ctx)
	if err != nil {
		return nil, it, err
	}
	now, ok := w.now(v, it)
	if !ok {
		return nil, it, fmt.Errorf("%s is gone, or not as it was: look again", quote(it.Label()))
	}
	return v, now, behind(v, now)
}

// picked is the item with the number a step gives, when it goes by the name
// the step gives with it.
func picked(list screen.List, on steps.Target) (screen.Item, error) {
	if it, ok := list.Pick(on.Item, on.Name); ok {
		return it, nil
	}
	if it, ok := list.Pick(on.Item, ""); ok {
		return it, fmt.Errorf("item %d is %s, not %s", on.Item, quote(it.Label()), quote(on.Name))
	}
	return screen.Item{}, fmt.Errorf("there is no item %d on the list: look again", on.Item)
}

// goesBy is the item that goes by a name. Of several with one whole name, such
// as the Reply above a mail and the one below it, it is the first where
// pressing it loses nothing. Otherwise the agent has to say which. So it has
// where the name is only in what an item is called, and pressing that may lose
// something: who says archive does not mean “Send and archive”.
func (w *Worker) goesBy(v screen.View, name string, toType bool) (screen.Item, bool, error) {
	got, fit := v.Named(name, toType)
	if !toType && fit != screen.Whole {
		if shown, better := v.Shown(name); better > fit {
			got, fit = shown, better
		}
	}
	if len(got) == 0 {
		return screen.Item{}, false, nil
	}
	loses := !toType && pressing(got[0], w.allSaid()) != free
	if got[0].Kind.Shows() { // of words no rule knows the whole is asked about, so a part may name them
		loses = !toType && pressing(got[0], w.allSaid()) == ask
	}
	if len(got) == 1 {
		if fit == screen.Within && loses {
			return screen.Item{}, false, fmt.Errorf("%s is only a part of %s: look, and give its number if you mean it", quote(name), quote(got[0].Label()))
		}
		return got[0], true, nil
	}
	alike := true
	for _, t := range got {
		alike = alike && t.Label() == got[0].Label()
	}
	switch {
	case alike && got[0].Kind.Shows(): // "Open" beneath each of two bills
		return screen.Item{}, false, fmt.Errorf("%s stands there %d times: look with picture, and click the one you mean", quote(name), len(got))
	case alike && !toType && !loses && !slices.ContainsFunc(got, func(t screen.Item) bool { return t.Of != "" }):
		return got[0], true, nil
	}
	if !got[0].Kind.Usable() { // these have no number
		var all []string
		for _, t := range got[:min(len(got), severalMost)] {
			all = append(all, quote(t.Label()))
		}
		return screen.Item{}, false, fmt.Errorf("%s may be %d things here: %s. Say all the words of the one you mean", quote(name), len(got), strings.Join(all, ", "))
	}
	return screen.Item{}, false, fmt.Errorf("%s may be %d things here: look, and give the number of the one you mean", quote(name), len(got))
}

// now is an item as it is now. One that is not surely the same, as what stands
// around it changed, is the only one there of its whole name, where nothing is
// lost by a mistake: a box to type in, a button that is free to press, one that
// sends what was typed, since the question then shows all of it, or one no rule
// knows that was the only one of its name before, as the Save of a form is.
func (w *Worker) now(v screen.View, it screen.Item) (screen.Item, bool) {
	if len(it.With) > 0 { // each of its words has to be there, as it was
		var all []screen.Item
		for _, p := range append([]screen.Item{it}, it.With...) {
			at := v.Place(p, w.wrote()...)
			if at < 0 || !SameThing(p, v[at]) {
				return screen.Item{}, false
			}
			all = append(all, v[at])
		}
		now := all[0]
		now.With = all[1:]
		return now, true
	}
	if now, ok := v.Again(it, w.wrote()...); ok {
		return now, true
	}
	got, fit := v.Named(it.Label(), it.Kind.TakesText())
	if len(got) != 1 || fit != screen.Whole || got[0].Kind != it.Kind || got[0].Of != it.Of {
		return screen.Item{}, false
	}
	r := pressing(got[0], w.allSaid())
	safe := it.Kind.TakesText() || r == free || r == unsure && it.Alone() || w.goes(v, deed{it: got[0]}).sends()
	return got[0], safe
}

// wait is how long to wait for what a step brings, and for what.
type wait struct {
	most time.Duration
	// enough says of a view whether it will do, where not every change does.
	enough func(screen.View) bool
	// leads is whether the step may bring another app to the front, where the
	// work then goes on. Typing brings none: when another comes then, it is
	// the person who went there, and the work stays.
	leads bool
}

// brought is what a step brought about. A step that was done is noted whatever
// came of it.
type brought struct {
	changed bool        // the window shows something else, or another app is in front
	view    screen.View // the window as it is now; none in another app
	// then is why the work cannot go on from there: it was stopped, or it is
	// in an app that is not to be used.
	then error
}

// unseen is what is said beside a step that nothing showed.
func (b brought) unseen() string {
	switch {
	case b.changed:
		return ""
	case b.then != nil:
		return ", and it was stopped before that showed"
	}
	return ", and nothing changed that can be seen"
}

// act does something to the app and waits for what that brings: a window that
// shows something else than before and then holds still, or another app that
// came in front. An error is of the deed itself, and says that it was not done
// only where it is ErrChanged or Held.
//
// Only an app that was in front can give way to another. One the person left,
// to do something else meanwhile, is worked on behind them.
func (w *Worker) act(ctx context.Context, before screen.View, until wait, do func() error) (brought, error) {
	if err := w.still(ctx); err != nil {
		return brought{}, err
	}
	if err := w.mayUse(ctx, w.app); err != nil {
		return brought{}, Held(err.Error())
	}
	front, err := w.on.Front(ctx)
	leads := until.leads && err == nil && front == w.app
	if err := do(); err != nil {
		return brought{}, err
	}
	var out brought
	was, last := before.Mark(), uint64(0)
	var since time.Time
	for began := time.Now(); time.Since(began) < until.most; {
		if out.then = pause(ctx, lookEvery); out.then != nil {
			return out, nil //nolint:nilerr // it was done, and why the work stops goes with that
		}
		if leads {
			if front, err := w.on.Front(ctx); err == nil && front != w.app && front.PID != 0 {
				w.app = front
				return brought{changed: true, then: w.mayUse(ctx, w.app)}, nil
			}
		}
		v, err := w.read(ctx)
		if errors.Is(err, ErrNoWindow) {
			return brought{changed: len(before) > 0}, nil // it closed
		}
		if errors.Is(err, errPrivate) {
			return brought{changed: true, then: err}, nil
		}
		if no := unusableError(""); errors.As(err, &no) {
			out.then = err
			return out, nil
		}
		if err != nil {
			continue // busy for a moment, as an app is while it changes
		}
		now := v.Mark()
		if now != was && since.IsZero() {
			since, out.changed = time.Now(), true
		}
		still := now == last || !since.IsZero() && time.Since(since) > restless
		last, out.view = now, v
		if now != was && still && (until.enough == nil || until.enough(v)) {
			return out, nil
		}
	}
	return out, nil
}

// still is nil where the next thing may be done, else why not (Held).
func (w *Worker) still(ctx context.Context) error {
	if err := w.who.Still(ctx); err != nil {
		return Held(err.Error())
	}
	return nil
}

func pause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// goTo waits until an app is in front and moves the work there.
func (w *Worker) goTo(ctx context.Context, is func(App) bool, what string) error {
	for began := time.Now(); ; {
		if front, err := w.on.Front(ctx); err == nil && front.PID != 0 && is(front) {
			w.app = front
			return nil
		}
		if time.Since(began) > frontIn {
			return fmt.Errorf("%s did not come to the front", what)
		}
		if err := pause(ctx, 4*lookEvery); err != nil {
			return err
		}
	}
}

// Sight is an app as an agent is shown it.
type Sight struct {
	App   App
	Title string
	List  screen.List
	// Names are the first few names in it.
	Names []string
	Menus string
	// Fits is what of a web page fits the request, wherever on it that is.
	Fits string
	// Picture is the window as it looks, where it tells nothing or the agent wants to see it, and
	// NoPicture why there is none then.
	Picture   *Picture
	NoPicture string

	page string // all the words of the web page, if one is in it
	mark uint64 // what it shows (View.Mark)
}

// For is the same for something they said, where it was looked at before that was known.
func (s Sight) For(said string) Sight {
	s.Fits = screen.Passages(s.page, said, passagesMost)
	return s
}

const (
	// passagesMost is how much of a page is given beside the list.
	passagesMost = 3200
	namesMost    = 8
)

// Glance is the window the work is in, without what takes a while to read: its menus
// and the words of a web page.
func (w *Worker) Glance(ctx context.Context) (Sight, error) {
	out, _, err := w.glance(ctx)
	return out, err
}

// Untold is whether whoever listens is not told a name: it is an answer, or a number that may open
// something or pay.
func Untold(name string) bool { return code.MatchString(name) || answers.MatchString(name) }

// Names are what somebody may say of the window the work is in, so many at most.
func (w *Worker) Names(ctx context.Context, most int) ([]string, error) {
	v, err := w.look(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(v.Spoken(most), Untold), nil
}

func (w *Worker) glance(ctx context.Context) (Sight, screen.View, error) {
	out := Sight{App: w.app}
	v, err := w.look(ctx)
	if err != nil && !errors.Is(err, ErrNoWindow) {
		return out, nil, err
	}
	out.Title, out.List, out.Names = v.Title(), v.List(), v.Names(namesMost)
	return out, v, nil
}

// Look is the window the work is in, for the agent to go on from. An app that
// is open with no window has its menus alone. With sees it wants a picture, whatever that takes.
func (w *Worker) Look(ctx context.Context, sees bool) (Sight, error) {
	return w.LookThen(ctx, sees, func(Sight) {})
}

// LookThen is Look, and tells read what the window says before a picture is taken that nobody asked for.
func (w *Worker) LookThen(ctx context.Context, sees bool, read func(Sight)) (Sight, error) {
	out, v, err := w.glance(ctx)
	w.puts(nil) // what it points in is of this look, or none
	if err != nil {
		return out, err
	}
	out.mark = v.Mark()
	if m, err := w.on.Menus(ctx, w.app); err == nil {
		out.Menus = m.String()
	}
	if sees || Bare(v) { // it is what the window has to tell
		out.Picture, out.NoPicture = w.sees(ctx, v, sees)
	}
	if page := v.First(screen.Page); page >= 0 {
		if p, err := w.on.Page(ctx, w.app, v[page]); err == nil {
			out.page = p.Words
			out = out.For(w.allSaid())
		}
	}
	read(out)
	if !sees && !Bare(v) {
		out.Picture, out.NoPicture = w.beside(ctx, v)
	}
	return out, nil
}

// Told is that its agent has a sight: what it asks for next is what is new since.
func (w *Worker) Told(s Sight) { w.seen, w.since = s.mark, since{} }

// Changes waits until the window shows something else than what its agent has, and is whether it is
// to be looked at. It is once enough says that there is no more time to wait. Before a first look,
// all is new.
func (w *Worker) Changes(ctx context.Context, enough func() bool) bool {
	if w.seen == 0 {
		return true
	}
	for began := time.Now(); ; {
		if v, err := w.look(ctx); err != nil || v.Mark() != w.seen {
			return true // or the look tells what is wrong
		}
		switch {
		case time.Since(began) > newIn:
			return false
		case enough(), pause(ctx, 5*lookEvery) != nil:
			return true
		}
	}
}

// String is the sight in an agent's words.
func (s Sight) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "App: %s. Window: %q.\nOn the screen (what has no number is pressed by its words):\n", s.App.Name, words.Cut(s.Title, 160))
	if s.List.Text == "" {
		b.WriteString("(no window is open)\n")
	}
	b.WriteString(s.List.Text)
	if s.Picture != nil {
		d := s.Picture.Image.Bounds()
		fmt.Fprintf(&b, "A picture of this window comes with it, %d dots wide and %d high.\n", d.Dx(), d.Dy())
	}
	if s.NoPicture != "" {
		b.WriteString(s.NoPicture + "\n")
	}
	if s.Menus != "" {
		b.WriteString("Its menus:\n" + s.Menus)
	}
	if s.Fits != "" {
		b.WriteString("Parts of the whole page that fit what they said:\n" + s.Fits)
	}
	return b.String()
}
