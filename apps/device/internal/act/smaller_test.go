package act

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"sync"
	"testing"
)

// A picture is made smaller whole, with its sides as they were to each other and each half in its place, and
// one that is small stays as large as it is.
func TestAPictureIsMadeSmaller(t *testing.T) {
	t.Parallel()
	half := func(w, h int) []byte { // red on the left, and blue
		m := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				m.SetRGBA(x, y, color.RGBA{R: 255, A: 255})
				if x >= w/2 {
					m.SetRGBA(x, y, color.RGBA{B: 255, A: 255})
				}
			}
		}
		var b bytes.Buffer
		if err := jpeg.Encode(&b, m, nil); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	for name, c := range map[string]struct{ w, h, wide, high int }{
		"wide":            {1280, 800, 784, 490},
		"high":            {600, 1200, 392, 784},
		"small":           {300, 200, 300, 200},
		"as large as may": {784, 100, 784, 100},
		"a line":          {1280, 1, 784, 1},
	} {
		got, err := Smaller(half(c.w, c.h), 784, 160<<10)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		m, err := jpeg.Decode(bytes.NewReader(got))
		if err != nil || m.Bounds().Dx() != c.wide || m.Bounds().Dy() != c.high {
			t.Fatalf("%s: it is %v (%v), want %d by %d", name, m.Bounds(), err, c.wide, c.high)
		}
		r, _, b, _ := m.At(c.wide/8, c.high/2).RGBA()
		r2, _, b2, _ := m.At(c.wide*7/8, c.high/2).RGBA()
		if r < 3*b || b2 < 3*r2 {
			t.Errorf("%s: left is %d red and %d blue, right %d and %d", name, r>>8, b>>8, r2>>8, b2>>8)
		}
	}
	if _, err := Smaller([]byte("no picture"), 784, 160<<10); err == nil {
		t.Error("what is no picture is made smaller")
	}
}

// BenchmarkSmaller is of a window full of text: lines of thin dark strokes on white.
func BenchmarkSmaller(b *testing.B) {
	m := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	for y := range 800 {
		for x := range 1280 {
			c := color.RGBA{R: 250, G: 250, B: 250, A: 255}
			if y%20 < 11 && (x*7+y/20*13)%11 < 3 {
				c = color.RGBA{R: 30, G: 30, B: 40, A: 255}
			}
			m.SetRGBA(x, y, c)
		}
	}
	var p bytes.Buffer
	_ = jpeg.Encode(&p, m, &jpeg.Options{Quality: 85})
	for b.Loop() { // as many as go with one look, at once
		var all sync.WaitGroup
		for range 6 {
			all.Go(func() {
				if _, err := Smaller(p.Bytes(), 784, 160<<10); err != nil {
					b.Error(err)
				}
			})
		}
		all.Wait()
	}
}
