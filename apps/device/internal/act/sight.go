package act

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"slices"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// What has no name is worked by sight: a drawing, a map, a game. The agent is shown a picture
// of the one window, and points in it. Before anything is done there the five checks of place
// are made, on every system by this.

// Picture is one window as it looks, without what else is on the screen.
type Picture struct {
	Image *image.RGBA // at most SideMost dots wide and high
	// X, Y, W and H are where the window is, in points of the screen from its top left, and
	// Window which one of its app's it is, as its system knows it.
	X, Y, W, H float64
	Window     uint64
	// Bars is that the window has bars at its top that are windows of their own, and not in the picture.
	Bars bool
}

// SideMost is how wide and high a picture is at most, and pictureMost of how many bytes: what
// the brain takes. A model makes a larger one smaller anyway.
const (
	SideMost    = 1280
	pictureMost = 512 << 10
	// BarsMost is how high bars at the top of a window are at most, in points (Picture.Bars).
	BarsMost = 150
)

// Mouse is one thing to do with the mouse, at a place of the screen.
type Mouse struct {
	Do       steps.Verb // Click, DoubleClick, RightClick, Hover, Drag or Scroll
	X, Y     float64
	ToX, ToY float64 // where a drag ends
	Up       bool    // which way a scroll goes
	// Lines are what a drag goes along, where that is more than from one place to another, each by its
	// places. X and Y are where the first begins, and ToX and ToY where the last ends.
	Lines [][]Spot
	// Window is the one in the picture (Picture.Window). Where another one is on top at the place,
	// also of the same app, nothing is done.
	Window uint64
}

// Spot is a place of the screen.
type Spot struct{ X, Y float64 }

var (
	// ErrNoPicture is a system that takes none.
	ErrNoPicture = errors.New("no picture can be taken on this computer")
	// ErrNoLeave is a system that has to be told first that this app may take them.
	ErrNoLeave = errors.New("the system does not let this app take pictures of windows yet")

	errUnseen    = errors.New("you were shown no picture to point in: look with picture first")
	errOther     = errors.New("another window is in front than in the picture: look again")
	errDifferent = errors.New("that place does not look as it did in the picture, so nothing was done: look again")
)

const (
	restsFor = 2 * time.Second // the mouse and the keys, once they had them
	waitsFor = 5 * time.Minute // for that
	spotSide = 48              // dots of the picture around a place that has to look the same
	otherDot = 40              // how far apart two colours are, of 255, that are not the same
	likeDot  = 24              // and at most where they are
	spotWide = 320             // and that they, or the small model, are shown of it
	spotHigh = 200
	fewNames = 3 // a window with fewer tells nothing
	// viewsMost is how many pictures from before are kept to compare with, of up to 6.5 MB each.
	viewsMost = 6
	fewDots   = 5 // of a thousand: a button that is marked changes no more of a window, and what comes up does
	// besideIn is how long a picture may take that nobody asked for: the names do not wait longer for it.
	besideIn = 700 * time.Millisecond
)

// Fits is how many dots a picture of a window has, that is so wide and high. A model's provider
// makes one smaller, unsaid, that is larger than this, and what the model points at in that is
// somewhere else in the window: more than so many dots on a side, or squares that cover it.
func Fits(wide, high float64) (w, h int) {
	const squares, side = 1568, 28
	by := min(1, SideMost/max(wide, high, 1))
	for ; ; by *= .98 {
		w, h = max(1, int(wide*by)), max(1, int(high*by))
		if ((w+side-1)/side)*((h+side-1)/side) <= squares {
			return w, h
		}
	}
}

// Bare is whether a window tells nothing of what is in it, as a drawing does: all that has a name
// is what every window has.
func Bare(v screen.View) bool {
	n := 0
	for _, t := range v {
		if t.Kind != screen.Window && t.Kind != screen.Group && t.Kind != screen.Image && t.Label() != "" {
			n++
		}
	}
	return len(v) > 0 && v.First(screen.Page) < 0 && n < fewNames
}

// pictured is the picture that an agent points in, of which app it is, and when it was taken.
type pictured struct {
	Picture
	app App
	at  time.Time
	// looked are the places of it that the small model saw to be harmless, so that it is not asked about
	// each line of a drawing. They are of this one picture alone. A yes is none: it is for the one step
	// that they were asked about.
	looked []image.Point
	// saw is the picture as the agent has it, kept once Image is brought up to date (leaves), and clicked
	// the places of it that were clicked since.
	saw     *image.RGBA
	clicked []image.Point
}

// turned is whether a step clicks again where something else is by now than what the agent saw there: a
// trash can that asks to be sure in its own place. The one beside it is farther off than a third of a spot.
func (p *pictured) turned(s steps.Step, now Picture) bool {
	if !clicking(s.Verb) {
		return false
	}
	to, saw := image.Pt(int(s.On.X), int(s.On.Y)), p.Picture
	saw.Image = p.saw
	return slices.ContainsFunc(p.clicked, func(was image.Point) bool {
		d := to.Sub(was)
		return max(d.X, -d.X, d.Y, -d.Y) <= spotSide/3 && !same(saw, now, s.On)
	})
}

func clicking(v steps.Verb) bool {
	return v == steps.Click || v == steps.DoubleClick || v == steps.RightClick
}

// had is whether the small model saw a place, now being how it looks: one next to it, or one on the same
// empty ground, as on a sheet of paper.
func (p *pictured) had(at steps.Target, now Picture) bool {
	to := image.Pt(int(at.X), int(at.Y))
	return slices.ContainsFunc(p.looked, func(was image.Point) bool {
		d := to.Sub(was)
		return max(d.X, -d.X, d.Y, -d.Y) <= spotSide/2 || now.empty(was, to)
	})
}

// empty is whether there is nothing between two places, nor around them.
func (p Picture) empty(a, b image.Point) bool {
	box := image.Rectangle{Min: a, Max: b}.Canon().Inset(-spotSide).Intersect(p.Image.Bounds())
	is := p.Image.RGBAAt(a.X, a.Y)
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			if differ(is, p.Image.RGBAAt(x, y)) > 6 {
				return false
			}
		}
	}
	return true
}

func differ(a, b color.RGBA) int {
	of := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
	return max(of(a.R, b.R), of(a.G, b.G), of(a.B, b.B))
}

// sees takes a picture for the agent, where the window tells nothing or it asked for one, and
// they let agents see it. A no is told in its words.
func (w *Worker) sees(ctx context.Context, v screen.View, wants bool) (*Picture, string) {
	switch {
	case len(v) == 0:
		return nil, ""
	case !w.on.Pictures() && !wants:
		return nil, ""
	case !w.on.Pictures():
		return nil, "No picture: " + ErrNoPicture.Error() + "."
	}
	may, err := w.who.MaySee(ctx, w.app, Bare(v))
	switch {
	case err != nil:
		return nil, "No picture: " + err.Error()
	case !may:
		return nil, "No picture: they do not let agents see " + w.app.Name + "."
	}
	p, err := w.shoots(ctx)
	if errors.Is(err, ErrNoLeave) {
		w.who.NoPictures()
	}
	if err != nil {
		return nil, "No picture: " + err.Error() + "."
	}
	return p, ""
}

// beside takes one that nobody asked for, wherever they let agents see the app: names tell nothing of a
// photo, and an agent without a picture says that it cannot see. They are asked and told nothing for it,
// and it may take a moment alone.
func (w *Worker) beside(ctx context.Context, v screen.View) (*Picture, string) {
	if len(v) == 0 || !w.on.Pictures() || !w.who.Sees(w.app) {
		return nil, ""
	}
	soon, done := context.WithTimeout(ctx, besideIn)
	defer done()
	p, err := w.shoots(soon)
	switch {
	case err == nil:
		return p, ""
	case errors.Is(err, ErrNoLeave), errors.Is(err, ErrNoPicture):
		return nil, ""
	case errors.Is(soon.Err(), context.DeadlineExceeded):
		return nil, "No picture: it took too long. Look with picture true for one."
	}
	return nil, "No picture: " + err.Error() + "."
}

// shoots takes a picture that the agent points in from then on.
func (w *Worker) shoots(ctx context.Context) (*Picture, error) {
	at := time.Now()
	p, err := w.picture(ctx)
	if err != nil {
		return nil, err
	}
	w.shown = &pictured{Picture: p, app: w.app, at: at}
	return &p, nil
}

// picture is the window the work is in, as it looks. It is the only way to one: an app that is
// never touched, one that may not be seen, and a private window are not looked at. What a
// password box holds is painted over.
func (w *Worker) picture(ctx context.Context) (Picture, error) {
	v, err := w.look(ctx)
	if err != nil {
		return Picture{}, err
	}
	if !w.who.Sees(w.app) {
		return Picture{}, unusableError("the person does not want " + w.app.Name + " seen")
	}
	p, err := w.on.See(ctx, w.app, func(p Picture) bool { return p.of(v) })
	if err != nil {
		return Picture{}, err
	}
	// It may have become a private one, or another, while it was taken.
	now, err := w.look(ctx)
	if err != nil || now.Title() != v.Title() || !p.of(v) || !p.of(now) {
		return Picture{}, errOther
	}
	// A password box may have come or moved meanwhile: it is painted over where it was and where it is.
	for _, t := range slices.Concat(v, now) {
		if t.Kind == screen.Password {
			x, y := p.dot(t.X, t.Y)
			x2, y2 := p.dot(t.X+t.W, t.Y+t.H)
			draw.Draw(p.Image, image.Rect(x-2, y-2, x2+2, y2+2), image.NewUniform(color.Black), image.Point{}, draw.Src)
		}
	}
	return p, nil
}

// of is whether the picture is of the window that was read, or of a box on it: what lies on top of
// that is a window of its own, which nobody has looked at. In full screen the bars at the top of one may
// be windows of their own as well: then it is the rest of it.
func (p Picture) of(v screen.View) bool {
	near := func(a, b float64) bool { return math.Abs(a-b) <= 2 }
	return slices.ContainsFunc(v, func(t screen.Item) bool {
		return (t.Kind == screen.Window || t.Kind == screen.Dialog) && near(t.X, p.X) && near(t.W, p.W) && near(t.Y+t.H, p.Y+p.H) &&
			(near(t.Y, p.Y) || p.Bars && t.Kind == screen.Window && p.Y > t.Y && p.Y-t.Y <= BarsMost)
	})
}

// dot is where a place of the screen is in the picture, and point where on the screen a dot of it is.
func (p Picture) dot(x, y float64) (int, int) {
	b := p.Image.Bounds()
	return int(math.Round((x - p.X) / p.W * float64(b.Dx()))), int(math.Round((y - p.Y) / p.H * float64(b.Dy())))
}

func (p Picture) point(x, y float64) (float64, float64) {
	b := p.Image.Bounds()
	return p.X + (x+.5)/float64(b.Dx())*p.W, p.Y + (y+.5)/float64(b.Dy())*p.H
}

func (p Picture) has(t steps.Target) bool {
	return t.Point && image.Pt(int(t.X), int(t.Y)).In(p.Image.Bounds())
}

// JPEG is the picture as it is sent, as good as fits.
func (p Picture) JPEG() ([]byte, error) { return packed(p.Image, pictureMost) }

func packed(m image.Image, most int) ([]byte, error) {
	for _, quality := range []int{85, 70, 50, 30, 15} {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: quality}); err != nil {
			return nil, err
		}
		if b.Len() <= most {
			return b.Bytes(), nil
		}
	}
	return nil, fmt.Errorf("the picture is larger than %d KiB", most>>10)
}

// Smaller is a JPEG made to be so many dots wide and high at most, and of so many bytes.
func Smaller(picture []byte, side, most int) ([]byte, error) {
	m, err := jpeg.Decode(bytes.NewReader(picture))
	if err != nil {
		return nil, err
	}
	b := m.Bounds()
	long := max(b.Dx(), b.Dy())
	if long <= side {
		return packed(m, most)
	}
	from := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(from, from.Bounds(), m, b.Min, draw.Src)
	to := image.NewRGBA(image.Rect(0, 0, max(1, b.Dx()*side/long), max(1, b.Dy()*side/long)))
	w, h := to.Rect.Dx(), to.Rect.Dy()
	for y := range h {
		y0, y1 := y*b.Dy()/h, max((y+1)*b.Dy()/h, y*b.Dy()/h+1)
		for x := range w {
			x0, x1 := x*b.Dx()/w, max((x+1)*b.Dx()/w, x*b.Dx()/w+1)
			var sum [3]int
			for v := y0; v < y1; v++ { // the mean of what a dot stands for, or thin letters break
				for i := from.PixOffset(x0, v); i < from.PixOffset(x1, v); i += 4 {
					sum[0], sum[1], sum[2] = sum[0]+int(from.Pix[i]), sum[1]+int(from.Pix[i+1]), sum[2]+int(from.Pix[i+2])
				}
			}
			n := (x1 - x0) * (y1 - y0)
			to.SetRGBA(x, y, color.RGBA{R: uint8(sum[0] / n), G: uint8(sum[1] / n), B: uint8(sum[2] / n), A: 255}) //nolint:gosec // a mean of bytes is one
		}
	}
	return packed(to, most)
}

// around is what of the picture is around a place, so wide and high, with that in the middle.
func (p Picture) around(x, y float64, wide, high int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, wide, high))
	draw.Draw(out, out.Bounds(), p.Image, image.Pt(int(x)-wide/2, int(y)-high/2), draw.Src)
	return out
}

// same is whether a place looks in one picture as it did in another. A letter that blinks is no
// difference, a ball that rolled away is one.
func same(was, now Picture, t steps.Target) bool {
	if was.Image.Bounds() != now.Image.Bounds() { // it was made larger or smaller
		return false
	}
	a, b := was.around(t.X, t.Y, spotSide, spotSide), now.around(t.X, t.Y, spotSide, spotSide)
	other := 0
	for i := 0; i < len(a.Pix); i += 4 {
		d := 0
		for c := range 3 {
			d = max(d, int(math.Abs(float64(a.Pix[i+c])-float64(b.Pix[i+c]))))
		}
		if d > otherDot {
			other++
		}
	}
	return other*100 <= 6*spotSide*spotSide
}

// sighted are the steps that point in a picture, in words for the person once they are done.
var sighted = map[steps.Verb]string{
	steps.Click: "Clicked", steps.DoubleClick: "Double-clicked", steps.RightClick: "Right-clicked", steps.Hover: "Pointed at", steps.Drag: "Dragged", steps.Scroll: "Scrolled",
}

// point does a step at a place of the picture, once the five checks are made: the window may be used
// and seen, and is the one in the picture; the step is harmless, or they said yes to it; the place looks
// as it did; and they are not at the mouse themselves.
func (w *Worker) point(ctx context.Context, s steps.Step) error {
	if w.shown == nil {
		return errUnseen
	}
	was := *w.shown
	switch b := was.Image.Bounds(); {
	case was.app != w.app:
		return errOther
	case slices.ContainsFunc(goesBy(s), func(at steps.Target) bool { return !was.has(at) }):
		return fmt.Errorf("the picture is %d by %d dots, and that is outside of it", b.Dx(), b.Dy())
	case s.Text == "" && s.Verb != steps.Scroll && s.Verb != steps.Hover && s.Way == "": // of a way each end is looked at in any case
		return errors.New(`say what is there too, as in: click 412,300 "the red ball"`)
	}
	v, now, err := w.ready(ctx, was, s, was.at)
	if err != nil {
		return err
	}
	since := time.Now()
	name, asks, judged := w.asksAt(ctx, v, now, s)
	if len(asks) > 0 {
		q := Question{Text: "Click " + quote(name) + " in " + w.app.Name + "?", Yes: "Click it"}
		if s.Verb == steps.Drag {
			q.Text, q.Yes = "Drag it "+quote(name)+" in "+w.app.Name+"?", "Drag it"
			if name == "" {
				q.Text = "Drag along there in " + w.app.Name + "?"
			}
		}
		if q.Spot, err = packed(now.showing(asks), pictureMost); err != nil {
			return err
		}
		q.about = q.Text
		if err := w.once(ctx, q); err != nil {
			return err
		}
		// They took their time, and may have pressed the yes with the mouse.
		since = time.Now()
	}
	// A yes and the judge both take time, in which they or the window may move.
	if len(asks) > 0 || judged {
		if v, now, err = w.ready(ctx, was, s, since); err != nil {
			return err
		}
	}
	if s.Verb == steps.Click || s.Verb == steps.DoubleClick {
		x, y := now.point(s.On.X, s.On.Y)
		w.since.meant, _ = v.At(x, y) // none is no field
	}
	if err := w.clicks(ctx, v, now, s); err != nil {
		return err
	}
	w.leaves(ctx, s)
	return nil
}

// goesBy is every place of the picture that a step goes by, and presses those where the button of the
// mouse goes down or up.
func goesBy(s steps.Step) (all []steps.Target) {
	if s.Verb == steps.Drag {
		return slices.Concat(s.Lines()...)
	}
	return presses(s)
}

func presses(s steps.Step) (all []steps.Target) {
	if s.Verb != steps.Drag {
		return []steps.Target{s.On}
	}
	for _, line := range s.Lines() { // where one ends tells most
		all = append(all, line[len(line)-1], line[0])
	}
	return all
}

// leaves has the picture that the agent points in look, where it went, as it does by now. Else what it
// left there itself would keep it from going on: a tool that it chose is marked, and the one beside it
// is not any more. Where more than that changed it has to look.
func (w *Worker) leaves(ctx context.Context, s steps.Step) {
	if w.shown != nil {
		if w.shown.saw == nil {
			w.shown.saw = image.NewRGBA(w.shown.Image.Bounds())
			draw.Draw(w.shown.saw, w.shown.saw.Bounds(), w.shown.Image, w.shown.saw.Bounds().Min, draw.Src)
		}
		if clicking(s.Verb) {
			w.shown.clicked = append(w.shown.clicked, image.Pt(int(s.On.X), int(s.On.Y)))
		}
	}
	now, err := w.picture(ctx)
	if err != nil || w.shown == nil || now.Window != w.shown.Window || now.Image.Bounds() != w.shown.Image.Bounds() {
		return // the next step tells what is wrong
	}
	w.after = &now
	// What looks different now has to be looked at anew, though it be by what was drawn there.
	w.shown.looked = slices.DeleteFunc(w.shown.looked, func(was image.Point) bool {
		return !same(w.shown.Picture, now, steps.Target{Point: true, X: float64(was.X), Y: float64(was.Y)})
	})
	many := changed(w.shown.Picture, now) > fewDots
	w.shown.painted(s, now)
	if s.Way == "" && many {
		return
	}
	lines, wide := [][]steps.Target{{s.On}}, spotSide // so that the one beside a button is in it
	if s.Verb == steps.Drag {
		lines, wide = s.Lines(), spotSide/2
	}
	along(lines, func(x, y int) { // close by it alone: what came up elsewhere nobody has seen
		at := image.Rect(x-wide, y-wide, x+wide, y+wide).Intersect(now.Image.Bounds())
		draw.Draw(w.shown.Image, at, now.Image, at.Min, draw.Src)
	})
}

// painted has the picture know what a step erased, filled or drew over with one colour, however far that
// goes: where it was done there is a colour now that was not. All else that changed is not known, as the
// words and the buttons of a box that came up are.
func (p *pictured) painted(s steps.Step, now Picture) {
	switch {
	case s.Verb == steps.Drag:
		p.drawnOver(s.Lines(), now)
	case clicking(s.Verb):
		p.filled(image.Pt(int(s.On.X), int(s.On.Y)), now)
	}
}

// drawnOver is that of a drag: the colour that is new along most of its way, in all that lies between its
// places and a little beyond, as a brush is wide.
func (p *pictured) drawnOver(lines [][]steps.Target, now Picture) {
	var in image.Rectangle
	for _, at := range slices.Concat(lines...) {
		in = in.Union(image.Rect(int(at.X), int(at.Y), int(at.X)+1, int(at.Y)+1))
	}
	in = in.Inset(-spotSide).Intersect(p.Image.Bounds())
	new := func(x, y int) bool { return differ(p.Image.RGBAAt(x, y), now.Image.RGBAAt(x, y)) > otherDot }
	var paint []color.RGBA
	along(lines, func(x, y int) {
		if image.Pt(x, y).In(in) && new(x, y) {
			paint = append(paint, now.Image.RGBAAt(x, y))
		}
	})
	most, by := 0, color.RGBA{}
	for _, c := range paint {
		n := 0
		for _, other := range paint {
			if differ(c, other) <= likeDot {
				n++
			}
		}
		if n > most {
			most, by = n, c
		}
	}
	if most*2 <= len(paint) { // of many colours, or of none: that is no paint
		return
	}
	for y := in.Min.Y; y < in.Max.Y; y++ {
		for x := in.Min.X; x < in.Max.X; x++ {
			if is := now.Image.RGBAAt(x, y); new(x, y) && differ(is, by) <= likeDot {
				p.Image.SetRGBA(x, y, is)
			}
		}
	}
}

// filled is that of a click: all that had one colour around it has another. Where only a part of that has,
// something came up on it, though it be as plain.
func (p *pictured) filled(at image.Point, now Picture) {
	in := p.Image.Bounds()
	if !at.In(in) {
		return
	}
	was, by := p.Image.RGBAAt(at.X, at.Y), now.Image.RGBAAt(at.X, at.Y)
	if differ(was, by) <= otherDot {
		return
	}
	seen := make([]bool, in.Dx()*in.Dy())
	index := func(q image.Point) int { return (q.Y-in.Min.Y)*in.Dx() + q.X - in.Min.X }
	part, has := []image.Point{at}, 0
	seen[index(at)] = true
	for i := 0; i < len(part); i++ {
		q := part[i]
		if differ(now.Image.RGBAAt(q.X, q.Y), by) <= likeDot {
			has++
		}
		for _, to := range []image.Point{{q.X + 1, q.Y}, {q.X - 1, q.Y}, {q.X, q.Y + 1}, {q.X, q.Y - 1}} {
			if to.In(in) && !seen[index(to)] && differ(p.Image.RGBAAt(to.X, to.Y), was) <= likeDot {
				seen[index(to)] = true
				part = append(part, to)
			}
		}
	}
	if has*100 < len(part)*97 { // all of it, but for its edge
		return
	}
	for _, q := range part {
		p.Image.SetRGBA(q.X, q.Y, now.Image.RGBAAt(q.X, q.Y))
	}
}

// along goes by the places of some lines, a quarter of a spot apart.
func along(lines [][]steps.Target, at func(x, y int)) {
	for _, line := range lines {
		for i, to := range line {
			from := line[max(0, i-1)]
			n := 1 + int(math.Hypot(to.X-from.X, to.Y-from.Y))/(spotSide/4)
			for k := range n + 1 {
				by := float64(k) / float64(n)
				at(int(from.X+(to.X-from.X)*by), int(from.Y+(to.Y-from.Y)*by))
			}
		}
	}
}

// showing is what of the picture is around some places, with a ring at each: one part below the other,
// or all of the picture where that would be too many.
func (p Picture) showing(all []steps.Target) *image.RGBA {
	const most, between = 4, 8
	var parts []image.Rectangle
	for _, at := range all {
		x, y := int(at.X), int(at.Y)
		if !slices.ContainsFunc(parts, func(r image.Rectangle) bool { return image.Pt(x, y).In(r.Inset(spotSide)) }) {
			parts = append(parts, image.Rect(x-spotWide/2, y-spotHigh/2, x+spotWide/2, y+spotHigh/2))
		}
	}
	if len(parts) > most {
		parts = []image.Rectangle{p.Image.Bounds()}
	}
	out := image.NewRGBA(image.Rect(0, 0, parts[0].Dx(), len(parts)*(parts[0].Dy()+between)-between))
	for i, part := range parts {
		in := image.Rectangle{Max: part.Size()}.Add(image.Pt(0, i*(part.Dy()+between)))
		draw.Draw(out, in, p.Image, part.Min, draw.Src)
		for _, at := range all {
			if to := image.Pt(int(at.X), int(at.Y)); to.In(part) {
				ring(out, in, to.Sub(part.Min).Add(in.Min))
			}
		}
	}
	return out
}

// ring marks a place inside of a part, so that it is seen on whatever is there. It is wide, as they are to
// read what stands there.
func ring(m *image.RGBA, in image.Rectangle, at image.Point) {
	const wide = 70
	for y := -wide; y <= wide; y++ {
		for x := -wide; x <= wide; x++ {
			switch far := math.Hypot(float64(x), float64(y)); {
			case !at.Add(image.Pt(x, y)).In(in):
			case far > wide-6 && far <= wide-2:
				m.SetRGBA(at.X+x, at.Y+y, color.RGBA{0x5F, 0xD3, 0xBC, 0xFF})
			case far > wide-8 && far <= wide:
				m.SetRGBA(at.X+x, at.Y+y, color.RGBA{0x06, 0x21, 0x1C, 0xFF})
			}
		}
	}
}

// puts gives the agent another picture to point in, or none, and keeps the one before as it was shown it.
func (w *Worker) puts(shown *pictured) {
	if w.shown != nil {
		was := w.shown.Picture
		if w.shown.saw != nil {
			was.Image = w.shown.saw
		}
		// One that looks like another takes the place of that, so that they do not push out what differs.
		w.views = slices.DeleteFunc(w.views, func(v Picture) bool { return v.Window == was.Window && looksLike(v, was) })
		if w.views = append(w.views, was); len(w.views) > viewsMost {
			w.views = slices.Delete(w.views, 0, 1)
		}
	}
	w.shown, w.after = shown, nil
}

// stepped is that a step was done. What the window shows right after it is what the step brought, as far as
// anybody can tell, and what changes later came by itself.
func (w *Worker) stepped(ctx context.Context) {
	if w.after = nil; len(w.views) == 0 || w.shown == nil || w.shown.app != w.app || !w.who.Sees(w.app) {
		return
	}
	if p, err := w.picture(ctx); err == nil {
		w.after = &p
	}
}

// knows is whether the places of a step look as the agent saw them before, all in one picture: what one tool
// offers comes up again with it, and a page as it goes back there. They have looked so since its last step.
// What came up by itself after that is looked at anew.
func (w *Worker) knows(now Picture, places []steps.Target) bool {
	if w.after == nil {
		return false
	}
	in := func(was Picture) bool {
		return was.Window == now.Window && !slices.ContainsFunc(places, func(at steps.Target) bool { return !same(was, now, at) })
	}
	return in(*w.after) && slices.ContainsFunc(w.views, in)
}

// ready is the window and how it looks, once they leave the mouse and the keys alone and the place
// looks as it did in the picture. What they did before since is of no matter.
func (w *Worker) ready(ctx context.Context, was pictured, s steps.Step, since time.Time) (screen.View, Picture, error) {
	for {
		if err := w.handsOff(ctx, since); err != nil {
			return nil, Picture{}, err
		}
		since = time.Now()
		now, err := w.picture(ctx)
		switch {
		case errors.Is(err, ErrNoLeave):
			w.who.NoPictures()
			return nil, now, err
		case err != nil:
			return nil, now, err
		case now.Window != was.Window:
			return nil, now, errOther
		case was.turned(s, now), slices.ContainsFunc(presses(s), func(at steps.Target) bool { return !same(was.Picture, now, at) }) && !w.knows(now, presses(s)):
			return nil, now, errDifferent
		}
		v, err := w.look(ctx)
		if err != nil {
			return nil, now, err
		}
		if touched, err := w.touched(ctx, since); err != nil || !touched {
			return v, now, err
		}
	}
}

// touched is whether they used the mouse or the keys since some time, or went to another app.
func (w *Worker) touched(ctx context.Context, since time.Time) (bool, error) {
	front, err := w.on.Front(ctx)
	if err != nil {
		return false, err
	}
	rests, err := w.on.Rests(ctx)
	return front != w.app || time.Since(since) > rests, err
}

// handsOff waits until the app is in front and they have left the mouse and the keys alone for a
// moment, where they used them since some time. They are told that they have them meanwhile.
func (w *Worker) handsOff(ctx context.Context, since time.Time) error {
	touched, err := w.touched(ctx, since)
	if err != nil || !touched {
		return err
	}
	told := false
	for began := time.Now(); time.Since(began) < waitsFor; {
		front, err := w.on.Front(ctx)
		if err != nil {
			return err
		}
		rests, err := w.on.Rests(ctx)
		if err != nil {
			return err
		}
		if front == w.app && rests >= restsFor {
			return nil
		}
		if !told {
			told = true
			w.who.Waits(w.app, true)
			defer w.who.Waits(w.app, false)
		}
		if err := w.still(ctx); err != nil {
			return err
		}
		if err := pause(ctx, 20*lookEvery); err != nil {
			return err
		}
	}
	return fmt.Errorf("they used their mouse, or another app, for %s: say what is not done, and stop", waitsFor)
}

// asksAt is at which places of a step they are to be asked first, if at any, and what it is called in
// the question. The agent's words go by the rules, and so does the name of what the system knows to be
// there, if it knows. The agent's words can only have them asked: where the rules do not, the small model
// looks at each place itself, and is told none of those words. judged is that it did, which takes time.
// What is only pointed at, scrolled, or opens a menu loses nothing.
func (w *Worker) asksAt(ctx context.Context, v screen.View, now Picture, s steps.Step) (name string, asks []steps.Target, judged bool) {
	if s.Verb != steps.Click && s.Verb != steps.DoubleClick && s.Verb != steps.Drag {
		return s.Text, nil, false
	}
	all := presses(s) // what is dragged away tells as much as where it ends
	for _, at := range all {
		x, y := now.point(at.X, at.Y)
		if it, ok := v.At(x, y); ok && pressing(it, w.allSaid()) == ask {
			asks, name = append(asks, at), cmp.Or(name, it.Label())
		}
	}
	name = cmp.Or(name, s.Text)
	if pressing(screen.Item{Kind: screen.Button, Name: s.Text}, w.allSaid()) == ask {
		return name, all, false
	}
	for _, at := range all {
		if slices.Contains(asks, at) || s.Verb == steps.Drag && same(w.shown.Picture, now, at) && w.shown.had(at, now) {
			continue
		}
		if w.judge == nil {
			asks = append(asks, at)
			continue
		}
		judged = true
		spot, err := packed(now.around(at.X, at.Y, spotWide, spotHigh), pictureMost)
		risky := err != nil
		if !risky {
			risky, err = w.judge.RiskyAt(ctx, w.app, spot)
		}
		if risky || err != nil { // the others are looked at too: they say yes to all of it at once
			asks = append(asks, at)
		} else {
			w.shown.looked = append(w.shown.looked, image.Pt(int(at.X), int(at.Y)))
		}
	}
	return name, asks, judged
}

// clicks does the step, and waits a moment for what comes of it.
func (w *Worker) clicks(ctx context.Context, v screen.View, before Picture, s steps.Step) error {
	m := Mouse{Do: s.Verb, Up: s.Text == "up", Window: before.Window}
	m.X, m.Y = before.point(s.On.X, s.On.Y)
	if s.Verb == steps.Drag {
		m.ToX, m.ToY = before.point(s.To.X, s.To.Y)
	}
	if s.Way != "" {
		for _, line := range s.Lines() {
			spots := make([]Spot, len(line))
			for i, at := range line {
				spots[i].X, spots[i].Y = before.point(at.X, at.Y)
			}
			m.Lines = append(m.Lines, spots)
		}
	}
	if s.Verb != steps.Scroll && s.Verb != steps.Drag { // what is dragged may be a slider
		w.worksAt(v, m.X, m.Y)
	}
	changed, then, err := w.hand(ctx, before, m)
	if err != nil {
		return err
	}
	what := sighted[s.Verb]
	if s.Text != "" && s.Verb != steps.Scroll {
		what += " " + quote(s.Text)
	}
	if !changed && then == nil {
		what += ", and nothing changed that can be seen"
	}
	w.did(what)
	return then
}

// hand does something with the mouse, if nobody stopped that by now, and tells what comes of it.
func (w *Worker) hand(ctx context.Context, before Picture, m Mouse) (changed bool, then, err error) {
	if err := w.still(ctx); err != nil {
		return false, nil, err
	}
	if err := w.mayUse(ctx, w.app); err != nil {
		return false, nil, Held(err.Error())
	}
	if !w.who.Sees(w.app) {
		return false, nil, Held("the person does not want " + w.app.Name + " seen")
	}
	w.who.Aims(m)
	on, over := w.whileStill(ctx, len(m.Lines) > 0)
	err = w.on.Mouse(on, w.app, m)
	over()
	if stopped := context.Cause(on); err != nil && isHeld(stopped) {
		return false, nil, Held(stopped.Error() + ". Some of the way may be done")
	}
	if isHeld(err) {
		return false, nil, err
	} else if err != nil {
		return false, nil, fmt.Errorf("%w (%w). %s", errUnknown, err, onlyOnce)
	}
	changed, then = w.shows(ctx, before)
	return changed, then, nil
}

// wheels scrolls with the mouse, as a hand does, where a window did not by itself: a part of it, or a box in
// it, may scroll on its own. It begins where the last step was done, and goes on in the middle, but never over
// what the wheel would change, nor where nobody knows what stands there. since is when the step began: once they are at the mouse, or elsewhere, it is theirs.
func (w *Worker) wheels(ctx context.Context, v screen.View, up bool, lives alive, since time.Time) (changed bool, then, err error) {
	if len(v) == 0 || v.Cut() || !w.on.Pictures() || !w.who.Sees(w.app) {
		return false, nil, nil
	}
	in, spots := v[0], []Spot{{v[0].X + v[0].W/2, v[0].Y + v[0].H/2}}
	if w.workedIn == (workplace{w.app, v.Title()}) {
		spots = slices.Insert(spots, 0, w.worked)
	}
	for _, at := range spots {
		if at.X <= in.X || at.Y <= in.Y || at.X >= in.X+in.W || at.Y >= in.Y+in.H || v.TurnsAt(at.X, at.Y) {
			continue
		}
		before, err := w.picture(ctx)
		if err != nil {
			return false, nil, nil //nolint:nilerr // with no picture nobody can tell where to
		}
		if touched, err := w.touched(ctx, since); err != nil || touched {
			return false, nil, err
		}
		app := w.app
		_, then, err := w.hand(ctx, before, Mouse{Do: steps.Scroll, Up: up, Window: before.Window, X: at.X, Y: at.Y})
		if then != nil {
			return true, then, nil
		}
		if err != nil { // they stopped it, or something lies over that place alone
			if err := cmp.Or(ctx.Err(), w.still(ctx), w.mayUse(ctx, w.app)); err != nil {
				return false, nil, err
			}
			continue
		}
		if w.app != app || w.otherWindow(ctx, before) || w.otherThan(ctx, before, lives) {
			return true, nil, nil // where something else came up, v tells nothing of where to go on
		}
	}
	return false, nil, nil
}

// workplace is an app and its window. A place on the screen means nothing in another.
type workplace struct {
	app   App
	title string
}

// worksAt is that a step is done at a place.
func (w *Worker) worksAt(v screen.View, x, y float64) {
	w.worked, w.workedIn = Spot{x, y}, workplace{w.app, v.Title()}
}

// alive is which parts of a window change by themselves, such as a film, or a sign that something loads. Each is
// so many dots wide and high.
type alive map[image.Point]bool

const partSide = 32

// lives finds them in two pictures with no step between.
func lives(a, b Picture) alive {
	out := alive{}
	if a.Image.Bounds() != b.Image.Bounds() {
		return out
	}
	each(a, b, func(at image.Point) {
		if len(out)*partSide*partSide*2 > a.Image.Bounds().Dx()*a.Image.Bounds().Dy() {
			return // more than half of it: it still moves, or is a film, and would hide whatever comes
		}
		for y := -1; y <= 1; y++ { // and what is next to it, where it may go on
			for x := -1; x <= 1; x++ {
				out[at.Div(partSide).Add(image.Pt(x, y))] = true
			}
		}
	})
	return out
}

// each goes through the dots, of every third, that differ.
func each(a, b Picture, do func(image.Point)) {
	for i := 0; i+2 < len(a.Image.Pix); i += 4 * 3 {
		if differ(color.RGBA{a.Image.Pix[i], a.Image.Pix[i+1], a.Image.Pix[i+2], 0}, color.RGBA{b.Image.Pix[i], b.Image.Pix[i+1], b.Image.Pix[i+2], 0}) > 24 {
			do(image.Pt(i%a.Image.Stride/4, i/a.Image.Stride))
		}
	}
}

// otherWindow is whether another window is in front than the one in a picture.
func (w *Worker) otherWindow(ctx context.Context, before Picture) bool {
	now, err := w.picture(ctx)
	return errors.Is(err, errOther) || err == nil && now.Window != before.Window
}

// otherThan is whether the same window looks other than before, but for what changes by itself.
func (w *Worker) otherThan(ctx context.Context, before Picture, by alive) bool {
	now, err := w.picture(ctx)
	if err != nil || now.Window != before.Window || now.Image.Bounds() != before.Image.Bounds() {
		return false
	}
	other := 0
	if len(by)*partSide*partSide*2 > before.Image.Bounds().Dx()*before.Image.Bounds().Dy() {
		by = nil
	}
	each(before, now, func(at image.Point) {
		if !by[at.Div(partSide)] {
			other++
		}
	})
	return other > 20
}

// whileStill is a time that ends as they stop the work, which a long way is not to outlast.
func (w *Worker) whileStill(ctx context.Context, long bool) (on context.Context, over func()) {
	on, stop := context.WithCancelCause(ctx)
	if !long {
		return on, func() { stop(nil) }
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for pause(on, lookEvery) == nil {
			if err := w.still(on); err != nil && on.Err() == nil {
				stop(err)
			}
		}
	}()
	return on, func() { stop(nil); <-ended }
}

// shows waits until the window looks other than before and then holds still, or another app came to
// the front, where the work goes on.
func (w *Worker) shows(ctx context.Context, before Picture) (changed bool, then error) {
	last, others := before, 0
	for began := time.Now(); time.Since(began) < showsIn; {
		if err := pause(ctx, 10*lookEvery); err != nil {
			return changed, err
		}
		if front, err := w.on.Front(ctx); err == nil && front != w.app && front.PID != 0 {
			w.app = front
			return true, w.mayUse(ctx, w.app)
		}
		now, err := w.picture(ctx)    // by the same way as any other: it may be a private one by now
		if errors.Is(err, errOther) { // such as a box that came up: there is no picture of that yet
			if changed, others = true, others+1; others > 1 {
				return true, nil
			}
		}
		if err != nil {
			continue
		}
		still := looksLike(last, now)
		changed = changed || now.Window != before.Window || !looksLike(before, now)
		if last = now; changed && still {
			return true, nil
		}
	}
	return changed, nil
}

// changed is what part of a window looks other than it did, in thousandths.
func changed(a, b Picture) int {
	other, all := 0, 0
	for i := 0; i+2 < min(len(a.Image.Pix), len(b.Image.Pix)); i += 4 * 3 { // every third dot tells enough
		all++
		if differ(color.RGBA{a.Image.Pix[i], a.Image.Pix[i+1], a.Image.Pix[i+2], 0}, color.RGBA{b.Image.Pix[i], b.Image.Pix[i+1], b.Image.Pix[i+2], 0}) > 24 {
			other++
		}
	}
	return other * 1000 / max(1, all)
}

// looksLike is whether two pictures look the same, but for a few dots.
func looksLike(a, b Picture) bool {
	if a.Image.Bounds() != b.Image.Bounds() {
		return false
	}
	other := 0
	for i := 0; i+2 < len(a.Image.Pix); i += 4 * 3 { // every third dot tells enough
		if differ(color.RGBA{a.Image.Pix[i], a.Image.Pix[i+1], a.Image.Pix[i+2], 0}, color.RGBA{b.Image.Pix[i], b.Image.Pix[i+1], b.Image.Pix[i+2], 0}) > 24 {
			other++
		}
	}
	return other <= 20
}
