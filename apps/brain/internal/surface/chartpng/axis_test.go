package chartpng

import (
	"math"
	"reflect"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// The arithmetic is the dashboard's (lib/chart.test.ts), so a picture and
// the page agree.

func TestTheDomainRunsFromZero(t *testing.T) {
	for _, tc := range []struct {
		vs     []float64
		lo, hi float64
	}{
		{[]float64{3, 9}, 0, 9},
		{[]float64{-2, 5}, -2, 5},
		{[]float64{100, 120}, 0, 120},
		{[]float64{0, 0}, 0, 1},
	} {
		lo, hi := domain([]surface.Series{{Values: tc.vs}})
		if lo != tc.lo || hi != tc.hi {
			t.Errorf("domain(%v) = %v, %v; want %v, %v", tc.vs, lo, hi, tc.lo, tc.hi)
		}
	}
}

func TestTicksStepByOneTwoOrFive(t *testing.T) {
	for _, tc := range []struct {
		lo, hi float64
		want   []float64
	}{
		{0, 100, []float64{0, 50, 100}},
		{0, 1140, []float64{0, 500, 1000, 1500}},
		{0, 7, []float64{0, 2, 4, 6, 8}},
		{-2, 5, []float64{-2, 0, 2, 4, 6}},
		{0, 0.3, []float64{0, 0.1, 0.2, 0.3}},
	} {
		if got := ticks(tc.lo, tc.hi); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ticks(%v, %v) = %v, want %v", tc.lo, tc.hi, got, tc.want)
		}
	}
}

func TestLabelledNamesTheEndsAndEvenlyBetween(t *testing.T) {
	for _, tc := range []struct {
		n, room int
		want    []int
	}{
		{3, 5, []int{0, 1, 2}},
		{14, 4, []int{0, 5, 10, 13}},
		{11, 4, []int{0, 4, 10}},
		{1, 1, []int{0}},
		{5, 1, []int{0, 4}},
		{0, 4, nil},
	} {
		if got := labelled(tc.n, tc.room); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("labelled(%d, %d) = %v, want %v", tc.n, tc.room, got, tc.want)
		}
	}
}

func TestANumberIsGroupedAndNeverASignedZero(t *testing.T) {
	for v, want := range map[float64]string{
		1140: "1,140", 412.345: "412.35", -3: "-3", 0: "0", -0.001: "0", -0.005: "-0.01",
		1e15: "1,000,000,000,000,000", 123456.78: "123,456.78", 1e-9: "0",
	} {
		if got := number(v); got != want {
			t.Errorf("number(%v) = %q, want %q", v, got, want)
		}
	}
}

func TestTickLabelsAreShortWithoutRounding(t *testing.T) {
	for _, tc := range []struct {
		marks []float64
		want  []string
	}{
		{[]float64{0, 25000, 50000}, []string{"0", "25K", "50K"}},
		{[]float64{0, 500000, 1000000, 1500000}, []string{"0", "500K", "1M", "1.5M"}},
		{[]float64{0, 0.01, 0.02, 0.03}, []string{"0", "0.01", "0.02", "0.03"}},
		{[]float64{0, 0.0002, 0.0004}, []string{"0", "0.0002", "0.0004"}},
		{[]float64{0, 1e-7}, []string{"0", "0.0000001"}},
		{[]float64{-2e12, 0, 2e12}, []string{"-2T", "0", "2T"}},
	} {
		if got := tickLabels(tc.marks); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("tickLabels(%v) = %v, want %v", tc.marks, got, tc.want)
		}
	}
}

// A range a float cannot step through is drawn between its ends, as the
// dashboard draws it, rather than as a tick that is not a number. The
// brain's checks never pass one; this is the picture not trusting them.
func TestARangeNoStepCoversIsDrawnBetweenItsEnds(t *testing.T) {
	got := ticks(-math.MaxFloat64, math.MaxFloat64)
	if len(got) != 2 || got[0] != -math.MaxFloat64 || got[1] != math.MaxFloat64 {
		t.Errorf("ticks = %v, want its ends", got)
	}
}
