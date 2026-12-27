package chartpng

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// brandFile is BRAND.md at the repository's root, found by the go.work
// beside it, so the tests do not depend on how deep this package sits.
func brandFile(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.work")); err == nil {
			break
		}
		if up := filepath.Dir(dir); up != dir {
			dir = up
			continue
		}
		t.Fatal("no go.work above the working directory")
	}
	b, err := os.ReadFile(filepath.Join(dir, "BRAND.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// brand is BRAND.md, the palette's source. The brain shares no code with the
// dashboard, so the picture's colours are a copy, and a copy nothing checks
// drifts: this reads the Light column of each table that has one.
func brand(t *testing.T) map[string]string {
	t.Helper()
	light, column := map[string]string{}, -1
	for _, line := range strings.Split(brandFile(t), "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 3 {
			column = -1
			continue
		}
		if i := slices.Index(cells, "Light"); i >= 0 {
			column = i
			continue
		}
		if column < 0 || column >= len(cells) || !strings.HasPrefix(cells[column], "`#") {
			continue
		}
		role := strings.Trim(cells[1], "`")
		if _, ok := light[role]; ok {
			t.Fatalf("BRAND.md gives %s two light colours", role)
		}
		light[role] = strings.Trim(cells[column], "`")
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

// floats is a cell's numbers, space separated.
func floats(t *testing.T, cell string) []float64 {
	t.Helper()
	var out []float64
	for _, f := range strings.Fields(cell) {
		v, err := strconv.ParseFloat(f, 64)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

func spaced[T any](xs []T, word func(T) string) string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = word(x)
	}
	return strings.Join(out, " ")
}

// numberCases is every row of BRAND.md's "Chart numbers" table. One that does
// not read as a case fails, rather than being a case nothing checks.
func numberCases(t *testing.T) [][]string {
	t.Helper()
	const head = "|Case|In|Reads|\n|---|---|---|\n"
	_, table, found := strings.Cut(brandFile(t), head)
	if !found {
		t.Fatal("BRAND.md has no Chart numbers table")
	}
	table, _, _ = strings.Cut(table, "\n\n")
	row := regexp.MustCompile("^\\|`([^`]+)`\\|`([^`]+)`\\|`([^`]+)`\\|$")
	var out [][]string
	for _, line := range strings.Split(table, "\n") {
		r := row.FindStringSubmatch(line)
		if r == nil {
			t.Fatalf("BRAND.md's Chart numbers table has the row %q, which is no case", line)
		}
		out = append(out, r[1:])
	}
	return out
}

// A chart is worked out as the dashboard works it out: every case in
// BRAND.md's "Chart numbers" table, which the dashboard's tests read too.
func TestNumbersReadAsTheDashboardReadsThem(t *testing.T) {
	plain := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	kinds := map[string]int{}
	for _, r := range numberCases(t) {
		kind, want := r[0], r[2]
		in := floats(t, r[1])
		kinds[kind]++
		var got string
		switch kind {
		case "number":
			got = number(in[0])
		case "tickLabels":
			got = strings.Join(tickLabels(in), " ")
		case "domain":
			lo, hi := domain([]surface.Series{{Values: in}})
			got = spaced([]float64{lo, hi}, plain)
		case "ticks":
			got = spaced(ticks(in[0], in[1]), plain)
		case "labelled":
			got = spaced(labelled(int(in[0]), int(in[1])), strconv.Itoa)
		default:
			t.Fatalf("BRAND.md's Chart numbers table has a %q case, which nothing works out", kind)
		}
		if got != want {
			t.Errorf("%s %s reads %q, want %q", kind, r[1], got, want)
		}
	}
	for _, kind := range []string{"number", "tickLabels", "domain", "ticks", "labelled"} {
		if kinds[kind] < 4 {
			t.Errorf("%d %s cases in BRAND.md's Chart numbers table", kinds[kind], kind)
		}
	}
}
