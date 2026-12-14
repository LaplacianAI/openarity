// Package chartpng draws a Chart a run showed as a PNG, for a chat that
// shows pictures: the dashboard's bars and lines in its light look, at twice
// the size it is read at, so it stays sharp on a phone.
//
// It draws only what it can draw truly. Text in a script IBM Plex Sans does
// not hold (Chinese, Devanagari, an emoji) would come out as empty boxes, so
// such a chart is refused with ErrText and the chat sends its words alone.
// The same chart makes the same bytes on one machine; on another CPU an
// anti-aliased edge may round a step differently.
package chartpng

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"slices"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"

	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// ErrText is a chart whose words hold a character the picture's font
// cannot draw.
var ErrText = errors.New("the chart's words hold characters its picture cannot draw")

var (
	//go:embed fonts/IBMPlexSans-Regular.ttf
	regularTTF []byte
	//go:embed fonts/IBMPlexSans-Medium.ttf
	mediumTTF []byte
)

// scale is device pixels to a logical pixel: a picture twice the size it
// is laid out at.
const scale = 2

// The light look's colours: BRAND.md's bg, text and muted, the dashboard's
// rule, and its four series in order.
var (
	paper  = color.RGBA{0xFB, 0xF7, 0xEF, 0xFF}
	ink    = color.RGBA{0x2E, 0x3A, 0x3D, 0xFF}
	muted  = color.RGBA{0x5F, 0x67, 0x63, 0xFF}
	rule   = color.RGBA{0xE8, 0xE5, 0xDD, 0xFF}
	series = []color.RGBA{
		{0x2F, 0x6F, 0xB3, 0xFF},
		{0xC8, 0x62, 0x2A, 0xFF},
		{0x00, 0x91, 0x7C, 0xFF},
		{0x8A, 0x5C, 0xC2, 0xFF},
	}
	// dashes is each line's dash in logical pixels, as the dashboard draws
	// it: solid, then 6 3, 1.5 3, 8 3 1.5 3.
	dashes = [][]float64{nil, {6, 3}, {1.5, 3}, {8, 3, 1.5, 3}}
)

// The layout, in logical pixels.
const (
	width   = 600
	pad     = 24
	titleSz = 15
	textSz  = 12
	tickSz  = 11
	// A bar chart's rows and its columns of names and values.
	rowOne  = 28
	barOne  = 16
	barMany = 10
	// barGap is between a category's bars, wide enough that the value
	// beside each, in 12px type, stands apart from the next.
	barGap    = 6
	rowGap    = 12
	nameMost  = 160
	colGap    = 12
	plotH     = 220
	plotTop   = 12
	plotBelow = 28
	// Room an axis label takes, to decide how many fit along the bottom.
	labelRoom = 88
	// Markers on every point while the points are few enough to tell apart.
	marked = 16
)

type faces struct{ title, text, tick font.Face }

// fonts are the two embedded fonts, parsed once: a parsed font is safe to
// make faces from at once, where a face is not, so each picture makes its
// own. Parsing can fail only if a file is not a font, which a test pins.
var fonts = sync.OnceValues(func() ([2]*opentype.Font, error) {
	reg, err := opentype.Parse(regularTTF)
	if err != nil {
		return [2]*opentype.Font{}, err
	}
	med, err := opentype.Parse(mediumTTF)
	return [2]*opentype.Font{reg, med}, err
})

// load is the fonts at their sizes, for one picture.
func load() (faces, error) {
	fts, err := fonts()
	if err != nil {
		return faces{}, err
	}
	reg, med := fts[0], fts[1]
	at := func(f *opentype.Font, size float64) (font.Face, error) {
		return opentype.NewFace(f, &opentype.FaceOptions{Size: size * scale, DPI: 72, Hinting: font.HintingNone})
	}
	var fs faces
	if fs.title, err = at(med, titleSz); err != nil {
		return faces{}, err
	}
	if fs.text, err = at(reg, textSz); err != nil {
		return faces{}, err
	}
	if fs.tick, err = at(reg, tickSz); err != nil {
		return faces{}, err
	}
	return fs, nil
}

// drawing holds the pictures being drawn at once to two: a chart at its
// caps is about 35 MB of pixels while it is drawn, and a worker runs many
// runs.
var drawing = make(chan struct{}, 2)

// PNG is the chart as a picture. ErrText if its words hold a character the
// font cannot draw. A third drawing waits for one of two to finish.
func PNG(c surface.Chart) ([]byte, error) {
	fs, err := load()
	if err != nil {
		return nil, fmt.Errorf("chartpng: the embedded font: %w", err)
	}
	if !drawable(fs.text, c) {
		return nil, ErrText
	}
	drawing <- struct{}{}
	defer func() { <-drawing }()
	p := &picture{c: c, fs: fs}
	img := p.draw()
	var b bytes.Buffer
	// The fastest compression: a sixth larger than the best, and a fifth of
	// its time, which is most of a picture's.
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img); err != nil {
		return nil, fmt.Errorf("chartpng: %w", err)
	}
	return b.Bytes(), nil
}

// drawable is whether every character the chart writes is in the font.
func drawable(f font.Face, c surface.Chart) bool {
	words := []string{c.Title, c.Unit}
	words = append(words, c.Categories...)
	for _, s := range c.Series {
		words = append(words, s.Name)
	}
	for _, w := range words {
		for _, r := range w {
			if _, ok := f.GlyphAdvance(r); !ok {
				return false
			}
		}
	}
	return true
}

type picture struct {
	c   surface.Chart
	fs  faces
	img *image.RGBA
	// pending is polygons queued to paint in colour, in one pass.
	pending [][]pt
	colour  color.RGBA
}

// draw lays the chart out top to bottom: title, legend, plot, unit.
func (p *picture) draw() *image.RGBA {
	head := p.headHeight()
	body := p.barsHeight()
	if p.c.Line() {
		body = plotH
	}
	foot := 0.0
	if p.c.Unit != "" {
		foot = textSz + 12
	}
	h := pad + head + body + foot + pad
	p.img = image.NewRGBA(image.Rect(0, 0, width*scale, int(math.Ceil(h*scale))))
	draw.Draw(p.img, p.img.Bounds(), image.NewUniform(paper), image.Point{}, draw.Src)
	y := float64(pad)
	y = p.drawHead(y)
	if p.c.Line() {
		p.drawLines(y)
	} else {
		p.drawBars(y)
	}
	if p.c.Unit != "" {
		p.text(p.fs.text, muted, pad, y+body+12+textSz, "In "+p.c.Unit+".")
	}
	p.flush()
	return p.img
}

func (p *picture) headHeight() float64 {
	h := 0.0
	if p.c.Title != "" {
		h += titleSz + 10
	}
	if len(p.c.Series) > 1 {
		h += textSz + 12
	}
	return h
}

func (p *picture) drawHead(y float64) float64 {
	if p.c.Title != "" {
		p.text(p.fs.title, ink, pad, y+titleSz, p.fit(p.fs.title, p.c.Title, width-2*pad))
		y += titleSz + 10
	}
	if len(p.c.Series) > 1 {
		x := float64(pad)
		for i, s := range p.c.Series {
			mid := y + textSz/2 + 1
			if p.c.Line() {
				p.stroke([]pt{{x, mid}, {x + 16, mid}}, 2, dashes[i], series[i])
			} else {
				p.rect(x, mid-4, 12, 8, 2, 2, series[i])
			}
			x += 22
			name := p.fit(p.fs.text, s.Name, 140)
			p.text(p.fs.text, muted, x, y+textSz, name)
			x += p.measure(p.fs.text, name) + 14
		}
		y += textSz + 12
	}
	return y
}

func (p *picture) barsHeight() float64 {
	if len(p.c.Series) == 1 {
		return float64(len(p.c.Categories))*rowOne + rowGap
	}
	row := float64(len(p.c.Series))*(barMany+barGap) - barGap + rowGap
	return float64(len(p.c.Categories))*row + rowGap
}

// drawBars is a row a category: its name, a bar a series from one baseline,
// and each value beside its bar's column.
func (p *picture) drawBars(top float64) {
	lo, hi := domain(p.c.Series)
	nameW := 0.0
	for _, c := range p.c.Categories {
		nameW = math.Max(nameW, p.measure(p.fs.text, c))
	}
	nameW = math.Min(nameW, nameMost)
	valueW := 0.0
	for _, s := range p.c.Series {
		for _, v := range s.Values {
			valueW = math.Max(valueW, p.measure(p.fs.text, number(v)))
		}
	}
	x0 := pad + nameW + colGap
	x1 := width - pad - valueW - 8
	span := hi - lo
	at := func(v float64) float64 { return x0 + (v-lo)/span*(x1-x0) }

	several := len(p.c.Series) > 1
	bar := float64(barOne)
	row := float64(rowOne)
	if several {
		bar = barMany
		row = float64(len(p.c.Series))*(barMany+barGap) - barGap + rowGap
	}
	p.line(pad, top, width-pad, top, rule)
	y := top + rowGap/2
	for j, name := range p.c.Categories {
		block := row - rowGap
		if !several {
			block = bar
		}
		mid := y + (row-rowGap/2)/2
		p.text(p.fs.text, ink, pad, mid+textSz/2-2, p.fit(p.fs.text, name, nameW))
		by := mid - block/2
		for i, s := range p.c.Series {
			v := s.Values[j]
			from, to := at(math.Min(v, 0)), at(math.Max(v, 0))
			left, right := 0.0, 4.0
			if v < 0 {
				left, right = 4, 0
			}
			if to-from > 0 {
				p.rect(from, by, to-from, bar, left, right, series[i])
			}
			label := number(v)
			p.text(p.fs.text, ink, width-pad-p.measure(p.fs.text, label), by+bar/2+textSz/2-2, label)
			by += bar + barGap
		}
		y += row
	}
	if lo < 0 {
		zero := at(0)
		p.line(zero, top, zero, top+p.barsHeight(), muted)
	}
	p.line(pad, top+p.barsHeight(), width-pad, top+p.barsHeight(), rule)
}

// drawLines is lines over the categories from one axis that holds zero.
func (p *picture) drawLines(top float64) {
	lo0, hi0 := domain(p.c.Series)
	marks := ticks(lo0, hi0)
	labels := tickLabels(marks)
	lo, hi := marks[0], marks[len(marks)-1]
	left := float64(pad)
	for _, l := range labels {
		left = math.Max(left, pad+p.measure(p.fs.tick, l)+8)
	}
	right := float64(width - pad)
	plotW := right - left
	ph := float64(plotH - plotTop - plotBelow)
	n := len(p.c.Categories)
	x := func(j int) float64 {
		if n == 1 {
			return left + plotW/2
		}
		return left + float64(j)*plotW/float64(n-1)
	}
	y := func(v float64) float64 { return top + plotTop + (hi-v)/(hi-lo)*ph }

	for k, m := range marks {
		p.line(left, y(m), right, y(m), rule)
		p.text(p.fs.tick, muted, left-8-p.measure(p.fs.tick, labels[k]), y(m)+4, labels[k])
	}
	for _, j := range labelled(n, int(math.Max(1, math.Floor(plotW/labelRoom)))) {
		name := p.fit(p.fs.tick, p.c.Categories[j], labelRoom-8)
		w := p.measure(p.fs.tick, name)
		lx := x(j) - w/2
		switch {
		case n > 1 && j == 0:
			lx = x(j)
		case n > 1 && j == n-1:
			lx = x(j) - w
		}
		p.text(p.fs.tick, muted, lx, top+plotH-8, name)
	}
	for i, s := range p.c.Series {
		pts := make([]pt, n)
		for j, v := range s.Values {
			pts[j] = pt{x(j), y(v)}
		}
		p.stroke(pts, 2, dashes[i], series[i])
		for j := range pts {
			if n <= marked || j == n-1 {
				p.dot(pts[j], 4, series[i])
			}
		}
	}
}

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
