package chartpng

import (
	"math"
	"strconv"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// The arithmetic a chart is drawn with, as the dashboard's lib/chart.ts
// does it, so a picture and the page agree: a range from zero, ticks in
// round steps, which categories are labelled, and numbers in words.

// domain is the range one axis covers: every value, and zero. Never empty.
func domain(ss []surface.Series) (float64, float64) {
	lo, hi := 0.0, 0.0
	for _, s := range ss {
		for _, v := range s.Values {
			lo, hi = math.Min(lo, v), math.Max(hi, v)
		}
	}
	if lo == hi {
		return lo, lo + 1
	}
	return lo, hi
}

// ticks is about count round values covering [lo, hi], in steps of 1, 2 or 5
// times a power of ten. The brain's values are 1e-9 to 1e15, so a step is
// always one a float can take.
func ticks(lo, hi float64) []float64 {
	const count = 4
	raw := (hi - lo) / count
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	norm := raw / mag
	step := 10 * mag
	switch {
	case norm <= 1:
		step = mag
	case norm <= 2:
		step = 2 * mag
	case norm <= 5:
		step = 5 * mag
	}
	var out []float64
	for i := math.Floor(lo / step); i <= math.Ceil(hi/step); i++ {
		// Multiplied, not summed, and rounded, so 0.1 + 0.2 never shows its tail.
		v, _ := strconv.ParseFloat(strconv.FormatFloat(i*step, 'g', 12, 64), 64)
		out = append(out, v)
	}
	return out
}

// labelled is which of n categories to label with room for room labels:
// the first and the last always, evenly between, none crowding the last.
func labelled(n, room int) []int {
	if n <= 0 {
		return nil
	}
	var out []int
	if n <= room {
		for i := range n {
			out = append(out, i)
		}
		return out
	}
	step := int(math.Ceil(float64(n-1) / math.Max(1, float64(room-1))))
	for i := 0; i < n-1; i += step {
		out = append(out, i)
	}
	if len(out) > 1 && float64(n-1-out[len(out)-1]) <= float64(step)/2 {
		out = out[:len(out)-1]
	}
	return append(out, n-1)
}

// number is a value as read beside a bar: grouped in threes, two decimals
// at most, and a minus only on what is below zero once rounded.
func number(v float64) string {
	s := strconv.FormatFloat(v, 'f', 2, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "-0" {
		s = "0"
	}
	return grouped(s)
}

// grouped puts a comma between each three digits of s's whole part.
func grouped(s string) string {
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	whole, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if frac != "" {
		b.WriteString("." + frac)
	}
	return sign + b.String()
}

// tickLabels is an axis's ticks as labels: short (25K, 1.5M) with the
// fewest decimals that round none of them, so 1.5M never reads 2M and a
// fine step never prints "0" twice; six significant digits past three.
func tickLabels(marks []float64) []string {
	at := func(digits int) []string {
		out := make([]string, len(marks))
		for i, m := range marks {
			out[i] = compact(m, digits)
		}
		return out
	}
	whole := at(3)
	for digits := 0; digits <= 3; digits++ {
		out := at(digits)
		if equal(out, whole) && distinct(out) {
			return out
		}
	}
	out := make([]string, len(marks))
	for i, m := range marks {
		six, _ := strconv.ParseFloat(strconv.FormatFloat(m, 'g', 6, 64), 64)
		out[i] = trim(strconv.FormatFloat(six, 'f', -1, 64))
	}
	return out
}

// compact is v as 25K, 1.5M, 2B or 3T, digits decimals at most.
func compact(v float64, digits int) string {
	units := []struct {
		at   float64
		name string
	}{{1e12, "T"}, {1e9, "B"}, {1e6, "M"}, {1e3, "K"}}
	for _, u := range units {
		if math.Abs(v) >= u.at {
			return trim(strconv.FormatFloat(v/u.at, 'f', digits, 64)) + u.name
		}
	}
	return trim(strconv.FormatFloat(v, 'f', digits, 64))
}

// trim drops a fraction's trailing zeros, and the sign of a zero.
func trim(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" {
		return "0"
	}
	return s
}

func equal(a, b []string) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return len(a) == len(b)
}

func distinct(xs []string) bool {
	seen := make(map[string]bool, len(xs))
	for _, x := range xs {
		if seen[x] {
			return false
		}
		seen[x] = true
	}
	return true
}
