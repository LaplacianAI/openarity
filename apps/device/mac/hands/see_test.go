//go:build darwin

package hands_test

import (
	"errors"
	"image"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/mac/hands"
	"github.com/LaplacianAI/openarity/apps/device/mac/testapp/window"
)

// drawing is a program with a square that only a picture shows, and what was done to it with
// the mouse. A click turns the square blue.
type drawing struct {
	*pretend.Program
	mu     sync.Mutex
	colour string
	did    []string
}

func newDrawing() *drawing {
	d := &drawing{colour: "red"}
	d.Program = program(func() []screen.Item {
		d.mu.Lock()
		defer d.mu.Unlock()
		it := thing(0, screen.Image, "", "")
		it.Hint, it.Value = "canvas", d.colour
		return []screen.Item{it}
	})
	d.Write = func(_ screen.Item, what string) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.did = append(d.did, what)
		if strings.HasPrefix(what, "click") {
			d.colour = "blue"
		}
	}
	return d
}

func (d *drawing) done() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.did)
}

// sees is the window, once macOS drew it, and where on the screen the middle of the square is.
func (d *drawing) sees(t *testing.T, on act.Computer, blue bool) (p act.Picture, x, y float64) {
	t.Helper()
	soon(t, "the square is in the picture", func() bool {
		var err error
		if p, err = on.See(t.Context(), d.App, nil); err != nil {
			t.Log(err)
			return false
		}
		in, ok := square(p.Image, blue)
		b := p.Image.Bounds()
		x = p.X + float64(in.Min.X+in.Max.X)/2/float64(b.Dx())*p.W
		y = p.Y + float64(in.Min.Y+in.Max.Y)/2/float64(b.Dy())*p.H
		return ok
	})
	if t.Failed() {
		t.FailNow()
	}
	return p, x, y
}

// square is where the picture is red, or blue, beneath the title with its red button. A display's
// own colours are not quite these.
func square(m *image.RGBA, blue bool) (in image.Rectangle, ok bool) {
	for y := m.Rect.Dy() / 10; y < m.Rect.Dy(); y++ {
		for x := range m.Rect.Dx() {
			c := m.RGBAAt(x, y)
			if r, b := int(c.R), int(c.B); c.G < 90 && (blue && b > r+120 || !blue && r > b+120) {
				in = in.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return in, in.Dx() > 15 && in.Dy() > 15
}

// Nothing in a drawing has a name. What the agent is shown is where the mouse then goes.
func TestADrawingIsSeenAndWorkedWithTheMouse(t *testing.T) {
	besides(t)
	if !hands.SeeAllowed() {
		t.Fatal("DEVICE_TEST_SCREEN needs screen recording to be allowed for what starts the tests")
	}
	d := newDrawing()
	on := show(t, d.Program)
	p, x, y := d.sees(t, on, false)
	if bare, err := on.Bare(t.Context(), d.App); err != nil || !bare {
		v, _ := on.Read(t.Context(), d.App)
		t.Errorf("bare is %v (%v), and it tells:\n%s", bare, err, v.List().Text)
	}
	b := p.Image.Bounds()
	if w, h := act.Fits(float64(b.Dx()), float64(b.Dy())); w != b.Dx() || h != b.Dy() {
		t.Errorf("the picture is %d by %d dots, more than a model sees", b.Dx(), b.Dy())
	}
	if p.Window == 0 || p.W < 500 || p.H < 700 {
		t.Errorf("window %d is %v by %v", p.Window, p.W, p.H)
	}

	px, py := window.Pointer()
	for _, c := range []struct {
		do   act.Mouse
		says string
	}{
		{act.Mouse{Do: steps.Click}, "click 1 320,220"},
		{act.Mouse{Do: steps.DoubleClick}, "click 2 320,220"},
		{act.Mouse{Do: steps.RightClick}, "right 320,220"},
		{act.Mouse{Do: steps.Drag, ToX: x - 200, ToY: y + 100}, "drag 320,220 120,320"},
		{act.Mouse{Do: steps.Drag, Lines: [][]act.Spot{{{X: x, Y: y}, {X: x + 60, Y: y + 40}, {X: x - 200, Y: y + 100}}}}, "drag 320,220 120,320"},
		{act.Mouse{Do: steps.Drag, Lines: [][]act.Spot{{{X: x, Y: y}, {X: x + 20, Y: y}}, {{X: x + 60, Y: y + 40}, {X: x + 60, Y: y + 90}}}}, "drag 380,260 380,310"},
		{act.Mouse{Do: steps.Scroll}, "down"},
		{act.Mouse{Do: steps.Scroll, Up: true}, "up"},
	} {
		time.Sleep(600 * time.Millisecond) // two clicks in a row would be a double one
		c.do.X, c.do.Y, c.do.Window = x, y, p.Window
		was := len(d.done())
		if err := on.Mouse(t.Context(), d.App, c.do); err != nil {
			t.Errorf("%s: %v", c.says, err)
			continue
		}
		soon(t, c.says, func() bool {
			return slices.ContainsFunc(d.done()[was:], func(got string) bool { return near(got, c.says) })
		})
		if nx, ny := window.Pointer(); nx != px || ny != py {
			t.Errorf("%s: the pointer is at %v,%v and was at %v,%v", c.says, nx, ny, px, py)
		}
	}
	t.Logf("%q", d.done())
	d.sees(t, on, true) // what came of the click

	if err := on.Mouse(t.Context(), d.App, act.Mouse{Do: steps.Hover, X: x, Y: y, Window: p.Window}); err != nil {
		t.Error(err)
	}
	soon(t, "it is pointed at", func() bool { return slices.Contains(d.done(), "over") })
	if nx, ny := window.Pointer(); nx < x-1 || nx > x+1 || ny < y-1 || ny > y+1 {
		t.Errorf("the pointer went to %v,%v, not to %v,%v", nx, ny, x, y)
	}
}

// near is whether two say the same, but for a point or two in a place.
func near(got, want string) bool {
	number := func(r rune) bool { return r == ' ' || r == ',' }
	a, b := strings.FieldsFunc(got, number), strings.FieldsFunc(want, number)
	return slices.EqualFunc(a, b, func(a, b string) bool {
		x, y := 0, 0
		for _, r := range a {
			x = x*10 + int(r-'0')
		}
		for _, r := range b {
			y = y*10 + int(r-'0')
		}
		return a == b || len(b) > 1 && x-y <= 2 && y-x <= 2
	})
}

// What the hands do with the mouse is no sign of the person, and what the person does is one.
func TestWhoMovesTheMouseIsKnown(t *testing.T) {
	besides(t)
	d := newDrawing()
	on := show(t, d.Program)
	p, x, y := d.sees(t, on, false)
	rests := func() time.Duration {
		r, err := on.Rests(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	soon(t, "nobody is at the mouse", func() bool { return rests() > time.Second })
	if err := on.Mouse(t.Context(), d.App, act.Mouse{Do: steps.Click, X: x, Y: y, Window: p.Window}); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		if r := rests(); r < time.Second {
			t.Fatalf("its own click counts as theirs: they left the mouse alone for %s", r)
		}
		time.Sleep(20 * time.Millisecond)
	}
	window.Nudge()
	soon(t, "their hand is seen", func() bool { return rests() < 500*time.Millisecond })
}

// Another window has come over the place: a click would be one in that.
func TestAPlaceThatIsCoveredIsNotClicked(t *testing.T) {
	besides(t)
	under, over := newDrawing(), newDrawing()
	on := show(t, under.Program)
	p, x, y := under.sees(t, on, false)
	top := show(t, over.Program)
	soon(t, "it is in front", func() bool { app, err := top.Front(t.Context()); return err == nil && app.PID == over.PID })
	over.sees(t, top, false)
	for _, m := range []act.Mouse{{Do: steps.Click, X: x, Y: y}, {Do: steps.Scroll, X: x, Y: y}, {Do: steps.Drag, X: x, Y: y, ToX: x + 50, ToY: y}} {
		m.Window = p.Window
		if err := on.Mouse(t.Context(), under.App, m); err == nil {
			t.Errorf("%s: it says that it did", m.Do)
		}
	}
	time.Sleep(200 * time.Millisecond)
	for who, d := range map[string]*drawing{"what is covered": under, "what covers it": over} {
		// The pointer may rest there from before.
		if did := slices.DeleteFunc(d.done(), func(what string) bool { return what == "over" }); len(did) != 0 {
			t.Errorf("%s was told %q", who, did)
		}
	}
	// It is seen all the same, without what lies on it.
	if _, err := on.See(t.Context(), under.App, nil); err != nil {
		t.Error(err)
	}
}

// A window that nobody sees has no picture, and no leave is asked for in finding that out.
func TestNoPictureOfNoWindow(t *testing.T) {
	h := hands.New()
	defer h.Close()
	if p, err := h.See(t.Context(), act.App{Name: "Gone", PID: 999999}, nil); !errors.Is(err, act.ErrNoWindow) || p.Image != nil {
		t.Errorf("%v", err)
	}
}

// In full screen the tabs of a browser are a window of their own, and in front. A picture of these alone
// is of no use, and is not the window that was read.
func TestWhichWindowIsSeen(t *testing.T) {
	t.Parallel()
	page, tabs, address, both := [4]float64{0, 88, 1440, 812}, [4]float64{0, 0, 1440, 41}, [4]float64{0, 41, 1440, 47}, [4]float64{0, 0, 1440, 132}
	for name, c := range map[string]struct {
		all  [][4]float64
		want int
	}{
		"a browser in full screen": {[][4]float64{tabs, address, both, page}, 3},
		"in another order":         {[][4]float64{both, page, tabs, address}, 1},
		"one window":               {[][4]float64{{40, 60, 900, 600}}, 0},
		"two, the one in front":    {[][4]float64{{40, 60, 900, 600}, {0, 0, 1440, 900}}, 0},
		"a small one in front":     {[][4]float64{{500, 300, 400, 120}, {0, 0, 1440, 900}}, 0},
		"one below the other":      {[][4]float64{{0, 0, 1440, 100}, {0, 140, 1440, 700}}, 0}, // with room between them
		"one that is no bar":       {[][4]float64{{0, 0, 1440, 300}, {0, 200, 1440, 700}}, 0},
		"a lower one below it":     {[][4]float64{{0, 0, 1440, 100}, {0, 100, 1440, 60}}, 0},
		"a palette as wide":        {[][4]float64{{0, 700, 1440, 100}, {0, 0, 1440, 900}}, 0}, // at its bottom
		"a bar alone":              {[][4]float64{tabs}, 0},
		"none":                     {nil, -1},
	} {
		if got := hands.Pick(nil, c.all...); got != c.want {
			t.Errorf("%s: it is number %d, want %d", name, got, c.want)
		}
	}
}

// A field has what it suggests open in a window of its own, over the one that was read. That one is seen,
// and the front one still where the window is not among them, for act to refuse. What lies over the window and
// begins a little lower looks like the page under its bars: the window itself comes before it.
func TestTheWindowThatWasReadIsSeen(t *testing.T) {
	t.Parallel()
	suggests, over, page := [4]float64{120, 90, 900, 320}, [4]float64{0, 100, 1440, 800}, [4]float64{0, 41, 1440, 859}
	of := func(want [4]float64) func(act.Picture) bool {
		return func(p act.Picture) bool {
			low := p.Y - want[1]
			return p.X == want[0] && p.W == want[2] && p.Y+p.H == want[1]+want[3] && (low == 0 || p.Bars && low > 0 && low <= act.BarsMost)
		}
	}
	for name, c := range map[string]struct {
		of   func(act.Picture) bool
		all  [][4]float64
		want int
	}{
		"the page was read":         {of(page), [][4]float64{suggests, page, page}, 1},
		"with a sheet over it":      {of(page), [][4]float64{over, page}, 1},
		"the page under its bars":   {of([4]float64{0, 0, 1440, 900}), [][4]float64{suggests, over}, 1},
		"what it suggests was read": {of(suggests), [][4]float64{suggests, page, page}, 0},
		"another one was":           {of([4]float64{1, 2, 3, 4}), [][4]float64{suggests, page, page}, 0},
		"nobody says":               {nil, [][4]float64{suggests, page, page}, 0},
	} {
		if got := hands.Pick(c.of, c.all...); got != c.want {
			t.Errorf("%s: it is number %d, want %d", name, got, c.want)
		}
	}
}
