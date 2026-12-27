package chartpng

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

var update = flag.Bool("update", false, "write the golden pictures from what is drawn now")

var samples = map[string]surface.Chart{
	"bars": {
		Kind: "bar", Title: "Spend by agent, 1–14 December", Unit: "US dollars",
		Categories: []string{"Researcher", "Triage", "Digest", "Builder", "Watcher"},
		Series:     []surface.Series{{Name: "Spend", Values: []float64{1140, 412.3, 286, 96, 58}}},
	},
	"grouped": {
		Kind: "bar", Title: "Runs this week, by outcome",
		Categories: []string{"Researcher", "Triage", "Digest"},
		Series: []surface.Series{
			{Name: "Succeeded", Values: []float64{42, 118, 14}},
			{Name: "Failed", Values: []float64{3, 9, 0}},
		},
	},
	"negative": {
		Kind: "bar", Title: "Change", Categories: []string{"Up", "Down"},
		Series: []surface.Series{{Name: "Change", Values: []float64{3, -1}}},
	},
	"lines": {
		Kind: "line", Title: "Tokens a day, by agent",
		Categories: []string{"1 Dec", "2 Dec", "3 Dec", "4 Dec", "5 Dec", "6 Dec", "7 Dec", "8 Dec", "9 Dec", "10 Dec", "11 Dec", "12 Dec", "13 Dec", "14 Dec"},
		Series: []surface.Series{
			{Name: "Researcher", Values: []float64{38e3, 42e3, 35e3, 61e3, 72e3, 68e3, 40e3, 44e3, 81e3, 90e3, 77e3, 52e3, 64e3, 70e3}},
			{Name: "Triage", Values: []float64{22e3, 25e3, 24e3, 27e3, 26e3, 30e3, 28e3, 24e3, 29e3, 31e3, 30e3, 27e3, 26e3, 28e3}},
			{Name: "Digest", Values: []float64{12e3, 11e3, 14e3, 12e3, 13e3, 11e3, 12e3, 15e3, 13e3, 12e3, 14e3, 13e3, 12e3, 11e3}},
		},
	},
	"one point": {
		Kind: "line", Categories: []string{"Today"},
		Series: []surface.Series{{Name: "Runs", Values: []float64{0}}},
	},
}

// Each sample is drawn as its golden picture: what a chat is sent was looked
// at once, and any change to it is seen in review. Compared pixel by pixel,
// each channel within one: another CPU may fuse a multiply and an add, and
// so round an anti-aliased edge one step differently. Run with -update to
// write them anew, then look at each before committing.
func TestEachChartIsDrawnAsItsGoldenPicture(t *testing.T) {
	for name, c := range samples {
		t.Run(name, func(t *testing.T) {
			got, err := PNG(t.Context(), c)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("testdata", strings.ReplaceAll(name, " ", "-")+".png")
			if *update {
				if err := os.WriteFile(path, got, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v; run go test -update to write it", err)
			}
			if err := samePicture(got, want, 1); err != nil {
				t.Errorf("%s differs from its golden picture (%v); run go test -update, and look at it", name, err)
			}
		})
	}
}

// The same chart is the same bytes every time on one machine, so a picture
// kept is the one the run drew.
func TestTheSameChartIsTheSameBytes(t *testing.T) {
	a, err := PNG(t.Context(), samples["lines"])
	if err != nil {
		t.Fatal(err)
	}
	b, err := PNG(t.Context(), samples["lines"])
	if err != nil || !bytes.Equal(a, b) {
		t.Errorf("two drawings differ (%v)", err)
	}
}

// A picture is a PNG twice the width it is laid out at, and a chart at its
// caps, 50 categories by four series, stays well under a megabyte.
func TestAPictureIsAPNGOfItsSizeAtEveryCap(t *testing.T) {
	cats := make([]string, 50)
	var series []surface.Series
	for i := range 4 {
		vs := make([]float64, 50)
		for j := range vs {
			vs[j] = float64((j*37+i*11)%97) * 1234.5
		}
		series = append(series, surface.Series{Name: fmt.Sprintf("Series %d", i+1), Values: vs})
	}
	for j := range cats {
		cats[j] = fmt.Sprintf("A category with a long name %02d", j)
	}
	for _, kind := range []string{"bar", "line"} {
		b, err := PNG(t.Context(), surface.Chart{Kind: kind, Title: strings.Repeat("t", 200), Unit: "US dollars", Categories: cats, Series: series})
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if w := img.Bounds().Dx(); w != width*scale {
			t.Errorf("%s: %d pixels wide, want %d", kind, w, width*scale)
		}
		if len(b) > 1<<20 {
			t.Errorf("%s: %d bytes, over a megabyte", kind, len(b))
		}
		// What drawing holds is the pixels: 4 bytes each, under 40 MB.
		if px := img.Bounds().Dx() * img.Bounds().Dy(); px*4 > 40<<20 {
			t.Errorf("%s: %d by %d pixels, %d MB while drawn", kind, img.Bounds().Dx(), img.Bounds().Dy(), px*4>>20)
		}
	}
}

func TestAValueNoChartCanDrawIsRefused(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 2e15, -2e15} {
		c := surface.Chart{Kind: "bar", Categories: []string{"a"}, Series: []surface.Series{{Name: "s", Values: []float64{v}}}}
		if _, err := PNG(t.Context(), c); err == nil {
			t.Errorf("a chart of %v was drawn", v)
		}
	}
	for _, v := range []float64{1e15, -1e15} {
		c := surface.Chart{Kind: "bar", Categories: []string{"a"}, Series: []surface.Series{{Name: "s", Values: []float64{v}}}}
		if err := drawn(c); err != nil {
			t.Errorf("a chart of %v was refused: %v", v, err)
		}
	}
}

// Words the font cannot draw are refused, wherever they are, rather than
// drawn as empty boxes; the chat then sends the chart's words alone.
func TestAChartInAScriptTheFontLacksIsRefused(t *testing.T) {
	base := samples["bars"]
	for name, edit := range map[string]func(c *surface.Chart){
		"a title":    func(c *surface.Chart) { c.Title = "各代理的支出" },
		"a unit":     func(c *surface.Chart) { c.Unit = "रुपये" },
		"a category": func(c *surface.Chart) { c.Categories = []string{"研究", "b", "c", "d", "e"} },
		"a series name": func(c *surface.Chart) {
			c.Series = []surface.Series{{Name: "Spend 💸", Values: base.Series[0].Values}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := base
			c.Categories = append([]string(nil), base.Categories...)
			edit(&c)
			if _, err := PNG(t.Context(), c); !errors.Is(err, ErrText) {
				t.Errorf("PNG = %v, want ErrText", err)
			}
		})
	}
	// Latin with its accents, dashes and the rupee sign draw.
	c := base
	c.Title, c.Unit = "Dépenses — Q3", "₹"
	if _, err := PNG(t.Context(), c); err != nil {
		t.Errorf("PNG = %v", err)
	}
}

// samePicture is nil when two PNGs are the same size and no channel of any
// pixel differs by more than tol.
func samePicture(got, want []byte, tol int) error {
	a, err := rgba(got)
	if err != nil {
		return fmt.Errorf("drawn: %w", err)
	}
	b, err := rgba(want)
	if err != nil {
		return fmt.Errorf("golden: %w", err)
	}
	if a.Rect != b.Rect {
		return fmt.Errorf("size %v, want %v", a.Rect, b.Rect)
	}
	for i := range a.Pix {
		if d := int(a.Pix[i]) - int(b.Pix[i]); d > tol || d < -tol {
			return fmt.Errorf("byte %d is %d, want %d within %d", i, a.Pix[i], b.Pix[i], tol)
		}
	}
	return nil
}

func rgba(b []byte) (*image.RGBA, error) {
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
	return out, nil
}

// samePicture takes a channel off by one, and nothing more: a size, a
// channel off by two, or a file that is no PNG.
func TestSamePictureTakesOneStepAndNoMore(t *testing.T) {
	encode := func(v uint8, w int) []byte {
		img := image.NewRGBA(image.Rect(0, 0, w, 1))
		for i := range img.Pix {
			img.Pix[i] = v
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	base := encode(100, 2)
	if err := samePicture(encode(101, 2), base, 1); err != nil {
		t.Errorf("one step: %v", err)
	}
	for name, got := range map[string][]byte{
		"two steps": encode(102, 2), "another size": encode(100, 3), "not a PNG": []byte("GIF89a"),
	} {
		if err := samePicture(got, base, 1); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

// hold takes n of the drawing slots until the test ends, however it ends,
// so a failure here never leaves a later test waiting on one.
func hold(t *testing.T, n int) (release func()) {
	t.Helper()
	held := 0
	for range n {
		drawing <- struct{}{}
		held++
	}
	release = func() {
		for ; held > 0; held-- {
			<-drawing
		}
	}
	t.Cleanup(release)
	return release
}

// At most two pictures are drawn at once; the rest wait their turn rather
// than fail.
func TestDrawingsWaitTheirTurn(t *testing.T) {
	release := hold(t, cap(drawing))
	done := make(chan error, 1)
	go func() {
		_, err := PNG(context.WithoutCancel(t.Context()), samples["negative"])
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("a third drawing did not wait (%v)", err)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A run that ends while its picture waits for a turn stops waiting: it is
// not held behind two drawings it no longer needs.
func TestAWaitingDrawingEndsWithItsRun(t *testing.T) {
	hold(t, cap(drawing))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := PNG(ctx, samples["negative"])
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want the run's end", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting after its run ended")
	}
}

// A chart this package cannot draw truly is refused with an error, never a
// panic inside show: surface's checks hold every chart to this shape, and
// the picture does not trust them.
func TestAChartOfTheWrongShapeIsRefused(t *testing.T) {
	one := []surface.Series{{Name: "s", Values: []float64{1}}}
	for name, c := range map[string]surface.Chart{
		"no categories":    {Kind: "bar", Series: []surface.Series{{Name: "s"}}},
		"no series":        {Kind: "bar", Categories: []string{"a"}},
		"five series":      {Kind: "bar", Categories: []string{"a"}, Series: slices.Repeat(one, 5)},
		"a value short":    {Kind: "bar", Categories: []string{"a", "b"}, Series: one},
		"a value too many": {Kind: "line", Categories: []string{"a"}, Series: []surface.Series{{Name: "s", Values: []float64{1, 2}}}},
	} {
		t.Run(name, func(t *testing.T) {
			b, err := PNG(t.Context(), c)
			if err == nil || errors.Is(err, ErrText) || b != nil {
				t.Errorf("PNG = %d bytes, %v; want refused", len(b), err)
			}
		})
	}
}

// The fonts embedded are fonts: a file swapped for something else fails
// here, not on a person's chart.
func TestTheEmbeddedFontsLoad(t *testing.T) {
	if _, err := load(); err != nil {
		t.Fatal(err)
	}
}
