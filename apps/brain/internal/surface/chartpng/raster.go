package chartpng

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// The drawing a picture is made of, in logical pixels: filled shapes
// queued by colour and rasterized together, strokes in a dash, and text.

// pt is a point in logical pixels.
type pt struct{ x, y float64 }

// poly queues a filled polygon, in logical pixels, to be painted in c
// with the others of its colour that follow it: shapes of one colour are
// rasterized in one pass, over only the box they cover. Each is wound one
// way, so where two overlap they add up rather than cancel into a hole.
func (p *picture) poly(c color.RGBA, pts []pt) {
	if len(pts) < 3 {
		return
	}
	if len(p.pending) > 0 && p.colour != c {
		p.flush()
	}
	p.colour = c
	area := 0.0
	for i, a := range pts {
		b := pts[(i+1)%len(pts)]
		area += a.x*b.y - b.x*a.y
	}
	if area < 0 {
		slices.Reverse(pts)
	}
	p.pending = append(p.pending, pts)
}

// flush paints the queued polygons, anti-aliased, and clears them. Text is
// drawn straight onto the picture, so it flushes first to keep the order
// things were drawn in.
func (p *picture) flush() {
	if len(p.pending) == 0 {
		return
	}
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, poly := range p.pending {
		for _, q := range poly {
			minX, minY = math.Min(minX, q.x*scale), math.Min(minY, q.y*scale)
			maxX, maxY = math.Max(maxX, q.x*scale), math.Max(maxY, q.y*scale)
		}
	}
	box := image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX)), int(math.Ceil(maxY))).
		Intersect(p.img.Bounds())
	if !box.Empty() {
		z := vector.NewRasterizer(box.Dx(), box.Dy())
		z.DrawOp = draw.Over
		at := func(q pt) (float32, float32) {
			return float32(q.x*scale - float64(box.Min.X)), float32(q.y*scale - float64(box.Min.Y))
		}
		for _, poly := range p.pending {
			z.MoveTo(at(poly[0]))
			for _, q := range poly[1:] {
				z.LineTo(at(q))
			}
			z.ClosePath()
		}
		z.Draw(p.img, box, image.NewUniform(p.colour), image.Point{})
	}
	p.pending = p.pending[:0]
}

// rect is a rectangle with the given radius on its left and right ends.
func (p *picture) rect(x, y, w, h, left, right float64, c color.RGBA) {
	left, right = math.Min(left, w/2), math.Min(right, w/2)
	var pts []pt
	corner := func(cx, cy, r, from float64) {
		for k := 0; k <= 8; k++ {
			a := from + float64(k)*math.Pi/16
			pts = append(pts, pt{cx + r*math.Cos(a), cy + r*math.Sin(a)})
		}
	}
	if right > 0 {
		corner(x+w-right, y+right, right, -math.Pi/2)
		corner(x+w-right, y+h-right, right, 0)
	} else {
		pts = append(pts, pt{x + w, y}, pt{x + w, y + h})
	}
	if left > 0 {
		corner(x+left, y+h-left, left, math.Pi/2)
		corner(x+left, y+left, left, math.Pi)
	} else {
		pts = append(pts, pt{x, y + h}, pt{x, y})
	}
	p.poly(c, pts)
}

// dot is a marker: a filled circle in the series colour, ringed in paper.
func (p *picture) dot(at pt, r float64, c color.RGBA) {
	p.circle(at, r+1, paper)
	p.circle(at, r-1, c)
}

func (p *picture) circle(at pt, r float64, c color.RGBA) {
	const steps = 32
	pts := make([]pt, steps)
	for k := range pts {
		a := float64(k) * 2 * math.Pi / steps
		pts[k] = pt{at.x + r*math.Cos(a), at.y + r*math.Sin(a)}
	}
	p.poly(c, pts)
}

// line is a rule: a straight line one pixel wide.
func (p *picture) line(x0, y0, x1, y1 float64, c color.RGBA) {
	p.segment(pt{x0, y0}, pt{x1, y1}, 1, c)
}

// segment is a straight piece of line w wide, its ends square.
func (p *picture) segment(a, b pt, w float64, c color.RGBA) {
	dx, dy := b.x-a.x, b.y-a.y
	l := math.Hypot(dx, dy)
	if l == 0 {
		return
	}
	nx, ny := -dy/l*w/2, dx/l*w/2
	p.poly(c, []pt{{a.x + nx, a.y + ny}, {b.x + nx, b.y + ny}, {b.x - nx, b.y - ny}, {a.x - nx, a.y - ny}})
}

// stroke draws a line through pts, w wide, in its dash, with round joins
// and ends, as the dashboard draws it.
func (p *picture) stroke(pts []pt, w float64, dash []float64, c color.RGBA) {
	if len(pts) == 1 {
		return
	}
	on, k, left := true, 0, math.Inf(1)
	if len(dash) > 0 {
		left = dash[0]
	}
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		l := math.Hypot(b.x-a.x, b.y-a.y)
		for done := 0.0; done < l; {
			step := math.Min(left, l-done)
			if on {
				s := lerp(a, b, done/l)
				e := lerp(a, b, (done+step)/l)
				p.segment(s, e, w, c)
				p.circle(s, w/2, c)
				p.circle(e, w/2, c)
			}
			done += step
			left -= step
			if left <= 1e-9 && len(dash) > 0 {
				k = (k + 1) % len(dash)
				left = dash[k]
				on = k%2 == 0
			}
		}
	}
}

func lerp(a, b pt, t float64) pt { return pt{a.x + (b.x-a.x)*t, a.y + (b.y-a.y)*t} }

// text writes s with its baseline at y, from x, in logical pixels.
func (p *picture) text(f font.Face, c color.Color, x, y float64, s string) {
	p.flush()
	d := font.Drawer{Dst: p.img, Src: image.NewUniform(c), Face: f, Dot: fixed.Point26_6{
		X: fixed.Int26_6(x * scale * 64), Y: fixed.Int26_6(y * scale * 64),
	}}
	d.DrawString(s)
}

// measure is s's width in logical pixels.
func (p *picture) measure(f font.Face, s string) float64 {
	return float64(font.MeasureString(f, s)) / 64 / scale
}

// fit is s, cut to most logical pixels with an ellipsis where it is longer.
func (p *picture) fit(f font.Face, s string, most float64) string {
	if p.measure(f, s) <= most {
		return s
	}
	rs := []rune(s)
	for len(rs) > 0 && p.measure(f, strings.TrimRight(string(rs), " ")+"…") > most {
		rs = rs[:len(rs)-1]
	}
	return strings.TrimRight(string(rs), " ") + "…"
}
