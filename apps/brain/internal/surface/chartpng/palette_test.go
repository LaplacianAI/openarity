package chartpng

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func brandFile(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "BRAND.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// brand is BRAND.md, the palette's source. The brain shares no code with the
// dashboard, so the picture's colours are a copy, and a copy nothing checks
// drifts: this reads the light column of BRAND.md's tables.
func brand(t *testing.T) map[string]string {
	t.Helper()
	light := map[string]string{}
	for _, m := range regexp.MustCompile("(?m)^\\|`([a-z0-9-]+)`\\|`(#[0-9A-F]{6})`\\|`(#[0-9A-F]{6})`\\|").FindAllStringSubmatch(brandFile(t), -1) {
		light[m[1]] = m[3]
	}
	return light
}

func hex(c color.RGBA) string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }

// The picture is drawn in BRAND.md's light look: its sheet, ink and muted
// roles, and the chart series in order.
func TestThePictureWearsBrandsLightLook(t *testing.T) {
	light := brand(t)
	want := map[string]color.RGBA{"bg": paper, "text": ink, "muted": muted}
	for i, c := range series {
		want[fmt.Sprintf("series-%d", i+1)] = c
	}
	for role, c := range want {
		if got, ok := light[role]; !ok || got != hex(c) {
			t.Errorf("%s is %s here, %q in BRAND.md", role, hex(c), got)
		}
	}
	if _, ok := light["series-5"]; ok || len(series) != 4 {
		t.Errorf("BRAND.md and the picture disagree on how many series there are")
	}
}

// A value and an axis read as the dashboard reads them: every case in
// BRAND.md's "Chart numbers" table, which the dashboard's tests read too.
func TestNumbersReadAsTheDashboardReadsThem(t *testing.T) {
	rows := regexp.MustCompile("(?m)^\\|`(number|ticks)`\\|`([^`]*)`\\|`([^`]*)`\\|").FindAllStringSubmatch(brandFile(t), -1)
	if len(rows) < 20 {
		t.Fatalf("%d cases in BRAND.md's Chart numbers table", len(rows))
	}
	for _, r := range rows {
		var in []float64
		for _, f := range strings.Fields(r[2]) {
			v, err := strconv.ParseFloat(f, 64)
			if err != nil {
				t.Fatal(err)
			}
			in = append(in, v)
		}
		var got string
		if r[1] == "number" {
			got = number(in[0])
		} else {
			got = strings.Join(tickLabels(in), " ")
		}
		if got != r[3] {
			t.Errorf("%s %s reads %q, want %q", r[1], r[2], got, r[3])
		}
	}
}
