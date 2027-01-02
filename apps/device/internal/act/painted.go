package act

import (
	"image"
	"image/color"
	"math"
	"slices"

	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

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

// drawnOver is that of a drag: a new colour that most of its way has by now, as far beside the way as a wide
// brush goes. What changed farther off is not known, though it be between the places of the drag.
func (p *pictured) drawnOver(lines [][]steps.Target, now Picture) {
	var in image.Rectangle
	for _, at := range slices.Concat(lines...) {
		in = in.Union(image.Rect(int(at.X), int(at.Y), int(at.X)+1, int(at.Y)+1))
	}
	in = in.Inset(-brushSide).Intersect(p.Image.Bounds())
	isNew := func(x, y int) bool { return differ(p.Image.RGBAAt(x, y), now.Image.RGBAAt(x, y)) > otherDot }
	var way, paint []color.RGBA
	along(lines, func(x, y int) {
		if !image.Pt(x, y).In(in) {
			return
		}
		is := now.Image.RGBAAt(x, y)
		if way = append(way, is); isNew(x, y) {
			paint = append(paint, is)
		}
	})
	most, by := 0, color.RGBA{}
	for i := 0; i < len(paint); i += 1 + len(paint)/mostVotes { // what most of them have is among these too
		c, n := paint[i], 0
		for _, other := range paint {
			if differ(c, other) <= likeDot {
				n++
			}
		}
		if n > most {
			most, by = n, c
		}
	}
	has := 0 // what had that colour before counts too, as the ground between thin lines that are erased
	for _, c := range way {
		if differ(c, by) <= likeDot {
			has++
		}
	}
	if most == 0 || has*2 <= len(way) { // not on most of its way: that is no paint of this drag
		return
	}
	near, brush := make([]bool, in.Dx()*in.Dy()), slices.Repeat([]bool{true}, 2*brushSide)
	along(lines, func(x, y int) {
		at := image.Rect(x-brushSide, y-brushSide, x+brushSide, y+brushSide).Intersect(in)
		for y := at.Min.Y; y < at.Max.Y; y++ {
			row := (y - in.Min.Y) * in.Dx()
			copy(near[row+at.Min.X-in.Min.X:row+at.Max.X-in.Min.X], brush)
		}
	})
	for i, painted := range near {
		x, y := in.Min.X+i%in.Dx(), in.Min.Y+i/in.Dx()
		if is := now.Image.RGBAAt(x, y); painted && differ(is, by) <= likeDot && isNew(x, y) {
			p.Image.SetRGBA(x, y, is)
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
		p.Image.SetRGBA(q.X, q.Y, by) // what else is there came up on it, though it has the colour from before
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
