package chartpng

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// Each sample is drawn as its golden picture, byte for byte: what a chat is
// sent was looked at once, and any change to it is seen in review. Run with
// -update to write them anew, then look at each before committing.
func TestEachChartIsDrawnAsItsGoldenPicture(t *testing.T) {
	for name, c := range samples {
		t.Run(name, func(t *testing.T) {
			got, err := PNG(c)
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
			if !bytes.Equal(got, want) {
				t.Errorf("%s differs from its golden picture; run go test -update, and look at it", name)
			}
		})
	}
}

// The same chart is the same bytes every time, so a reply sent again is the
// same picture.
func TestTheSameChartIsTheSameBytes(t *testing.T) {
	a, err := PNG(samples["lines"])
	if err != nil {
		t.Fatal(err)
	}
	b, err := PNG(samples["lines"])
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
		b, err := PNG(surface.Chart{Kind: kind, Title: strings.Repeat("t", 200), Unit: "US dollars", Categories: cats, Series: series})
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
			if _, err := PNG(c); !errors.Is(err, ErrText) {
				t.Errorf("PNG = %v, want ErrText", err)
			}
		})
	}
	// Latin with its accents, dashes and the rupee sign draw.
	c := base
	c.Title, c.Unit = "Dépenses — Q3", "₹"
	if _, err := PNG(c); err != nil {
		t.Errorf("PNG = %v", err)
	}
}

// The fonts embedded are fonts: a file swapped for something else fails
// here, not on a person's chart.
func TestTheEmbeddedFontsLoad(t *testing.T) {
	if _, err := load(); err != nil {
		t.Fatal(err)
	}
}
