package session

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// face is a photo of nobody: what is dark in it is hair, brows, eyes, a nose, a mouth and shoulders.
func face(wide, high int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, wide, high))
	draw.Draw(m, m.Bounds(), image.White, image.Point{}, draw.Src)
	round := func(cx, cy, rx, ry float64, dark bool) {
		c := map[bool]color.RGBA{true: {30, 26, 24, 255}, false: {238, 205, 180, 255}}[dark]
		for y := range high {
			for x := range wide {
				if a, b := (float64(x)/float64(wide)-cx)/rx, (float64(y)/float64(high)-cy)/ry; a*a+b*b <= 1 {
					m.SetRGBA(x, y, c)
				}
			}
		}
	}
	round(.5, 1.05, .34, .2, true) // shoulders
	round(.5, .4, .2, .33, true)   // hair
	round(.5, .47, .165, .29, false)
	for _, side := range []float64{-1, 1} {
		round(.5+side*.07, .36, .045, .014, true)
		round(.5+side*.07, .42, .022, .026, true)
	}
	round(.5, .52, .012, .045, true)
	round(.5, .64, .07, .02, true)
	return m
}

const across = 8 // dots of the canvas that one line covers (pretend.Drawing)

func dark(c color.Color) bool { r, g, b, _ := c.RGBA(); return r+g+b < 3*0x6000 }

// traced is an agent's drawing of a picture that it was shown: a way along every dark part of it, for a
// canvas of that size. So it can be no better than what it saw.
func traced(t *testing.T, photo []byte, canvas image.Rectangle) (steps []string) {
	t.Helper()
	m, err := jpeg.Decode(bytes.NewReader(photo))
	if err != nil {
		t.Fatalf("no picture to paint from: %v", err)
	}
	at := func(x, y int) color.Color {
		return m.At(x*m.Bounds().Dx()/canvas.Dx(), y*m.Bounds().Dy()/canvas.Dy())
	}
	var ways []string
	for y := across; y < canvas.Dy()-across; y += across {
		from := -1
		for x := across; x < canvas.Dx()-across; x++ {
			switch is := dark(at(x, y)) && x < canvas.Dx()-across-1; {
			case is && from < 0:
				from = x
			case !is && from >= 0:
				switch wide := x - from; {
				case wide >= 2*across:
					ways = append(ways, fmt.Sprintf("%d,%d %d,%d", from+across/2, y, x-across/2, y))
				case wide >= across/2: // no wider than the brush: a dot
					ways = append(ways, fmt.Sprintf("%d,%d", (from+x)/2, y))
				}
				from = -1
			}
		}
	}
	for part := range slices.Chunk(ways, 40) {
		steps = append(steps, fmt.Sprintf("drag %s %q", strings.Join(part, " / "), "the portrait"))
	}
	return steps
}

// alike is how much of what is dark in the photo is painted, and how much of what is painted is dark there.
func alike(photo, painted image.Image, is func(color.Color) bool) (found, right float64) {
	var darks, paints, both float64
	b := painted.Bounds()
	for y := range b.Dy() {
		for x := range b.Dx() {
			d, p := dark(photo.At(x*photo.Bounds().Dx()/b.Dx(), y*photo.Bounds().Dy()/b.Dy())), is(painted.At(x, y))
			if d {
				darks++
			}
			if p {
				paints++
			}
			if d && p {
				both++
			}
		}
	}
	return both / max(1, darks), both / max(1, paints)
}

// They look at a photo and say one sentence. The portrait is there when they look again: nothing had to
// be said twice, nothing was asked, and it looks like the photo. The agent has nothing to go by but what
// went along with that sentence.
func TestItPaintsAPortraitInOneGo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		photo, canvas, m := pretend.NewDrawing(), pretend.NewDrawing(), &minds{}
		seen := face(640, 480)
		photo.App, photo.Title = act.App{Name: "Browser"}, "A photo"
		photo.Items = []screen.Item{ // a page has names, and none of them says how the photo looks
			{Kind: screen.Button, Name: "Back", Enabled: true}, {Kind: screen.Link, Name: "Images", Enabled: true}, {Kind: screen.Link, Name: "Visit", Enabled: true}, {Kind: screen.Text, Value: "A photo of somebody"},
		}
		photo.Look = func() act.Picture {
			return act.Picture{Image: seen, X: photo.X, Y: photo.Y, W: float64(photo.W), H: float64(photo.H), Window: 3}
		}
		canvas.Shapes = nil
		on := pretend.New(&photo.Program, &canvas.Program)
		sam := &person{sees: []string{"Browser", "Blender"}}
		var after agents.Answer
		b := newBrain(nil)
		b.works = func(r *run) {
			r.does(`open "Blender"`)
			empty, _ := r.sees()
			if len(empty.Picture) == 0 {
				t.Fatal("it is shown no canvas")
			}
			size, _ := jpeg.DecodeConfig(bytes.NewReader(empty.Picture))
			r.does(traced(t, b.said[0].Computer.Picture, image.Rect(0, 0, size.Width, size.Height))...)
			after, _ = r.sees()
			r.told(t)
		}
		s := New(b, mac, on, sam, calm{}, m)
		s.Allow(true)
		if err := s.tells(t.Context(), "Can you paint this photo in Blender", true); err != nil {
			t.Fatal(err)
		}
		if after.Problem != "" || len(b.said) != 1 || len(sam.asked) != 0 {
			t.Errorf("it stopped with %q, they had to say %d things, and were asked %q", after.Problem, len(b.said), sam.asked)
		}
		painted, err := jpeg.Decode(bytes.NewReader(after.Picture))
		if err != nil {
			t.Fatalf("it is not shown what it painted: %v", err)
		}
		dots := 0
		for _, line := range canvas.Lines {
			if line[0] == line[len(line)-1] {
				dots++
			}
		}
		if dots == 0 {
			t.Error("no dot is in it, as in the narrow parts of a face")
		}
		found, right := alike(seen, painted, func(c color.Color) bool { r, g, b, _ := c.RGBA(); return min(r, g, b) > 0xB000 })
		if found < .85 || right < .85 {
			t.Errorf("%.0f %% of the photo is painted, and %.0f %% of what is painted is in it, with %d lines", 100*found, 100*right, len(canvas.Lines))
		}
	})
}
