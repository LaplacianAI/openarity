package pretend

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// Shape is one thing of a drawing: a square with its middle at X and Y of the window, and half as
// wide as R.
type Shape struct {
	X, Y, R int
	Color   color.RGBA
}

// Drawing is an app that names nothing, as those that draw their window themselves do. A click
// picks what is there, and a drag moves it.
type Drawing struct {
	Program
	Shapes []*Shape
	Picked *Shape
	Title  string
	// X and Y are where the window is on the screen, W and H how large it is in points. Its
	// picture has two dots a point, as on a sharp screen.
	X, Y   float64
	W, H   int
	Window uint64
	Items  []screen.Item // what it names all the same, if anything
	Clicks []act.Mouse
	Lines  [][]act.Spot // that were dragged along on it
	// OnLines is what comes of that, if anything.
	OnLines func()
}

// The colours of its shapes.
var (
	Red  = color.RGBA{220, 40, 40, 255}
	Blue = color.RGBA{40, 90, 220, 255}
	Grey = color.RGBA{60, 60, 64, 255}
)

// NewDrawing is one with a red ball at 100,100 and a blue box at 300,200 of a window that is at
// 50,40 of the screen.
func NewDrawing() *Drawing {
	d := &Drawing{Title: "Untitled", X: 50, Y: 40, W: 400, H: 300, Window: 7, Shapes: []*Shape{{100, 100, 20, Red}, {300, 200, 30, Blue}}}
	d.Program = Program{App: act.App{Name: "Blender"}, Draw: d.items, Look: d.look, Mouse: d.mouse}
	return d
}

func (d *Drawing) items() []screen.Item {
	return append([]screen.Item{{Kind: screen.Window, Name: d.Title, Parent: -1, X: d.X, Y: d.Y, W: float64(d.W), H: float64(d.H), Enabled: true}}, d.Items...)
}

func (d *Drawing) look() act.Picture {
	m := image.NewRGBA(image.Rect(0, 0, 2*d.W, 2*d.H))
	draw.Draw(m, m.Bounds(), image.NewUniform(Grey), image.Point{}, draw.Src)
	for _, s := range d.Shapes {
		if s == d.Picked { // with a light edge
			draw.Draw(m, image.Rect(2*(s.X-s.R-4), 2*(s.Y-s.R-4), 2*(s.X+s.R+4), 2*(s.Y+s.R+4)), image.White, image.Point{}, draw.Src)
		}
		draw.Draw(m, image.Rect(2*(s.X-s.R), 2*(s.Y-s.R), 2*(s.X+s.R), 2*(s.Y+s.R)), image.NewUniform(s.Color), image.Point{}, draw.Src)
	}
	for _, line := range d.Lines {
		for i, to := range line {
			from := line[max(0, i-1)]
			n := max(1, int(math.Hypot(to.X-from.X, to.Y-from.Y)))
			for k := range n + 1 {
				x, y := int(2*(from.X+(to.X-from.X)*float64(k)/float64(n)-d.X)), int(2*(from.Y+(to.Y-from.Y)*float64(k)/float64(n)-d.Y))
				draw.Draw(m, image.Rect(x-4, y-4, x+4, y+4), image.White, image.Point{}, draw.Src)
			}
		}
	}
	return act.Picture{Image: m, X: d.X, Y: d.Y, W: float64(d.W), H: float64(d.H), Window: d.Window}
}

func (d *Drawing) mouse(m act.Mouse) {
	d.Clicks = append(d.Clicks, m)
	s := d.at(m.X, m.Y)
	if m.Do == steps.Click || m.Do == steps.DoubleClick {
		d.Picked = s
	}
	if len(m.Lines) > 0 {
		d.Lines = append(d.Lines, m.Lines...)
		if d.OnLines != nil {
			d.OnLines()
		}
		return
	}
	if m.Do == steps.Drag && s != nil {
		s.X, s.Y = int(m.ToX-d.X), int(m.ToY-d.Y)
	}
}

func (d *Drawing) at(x, y float64) *Shape {
	for _, s := range d.Shapes {
		if math.Abs(x-d.X-float64(s.X)) <= float64(s.R) && math.Abs(y-d.Y-float64(s.Y)) <= float64(s.R) {
			return s
		}
	}
	return nil
}
