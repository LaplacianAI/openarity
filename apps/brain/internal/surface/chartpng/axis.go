package chartpng

import (
	"bytes"
	"math"
	"strconv"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// The arithmetic a chart is drawn with, as the dashboard's lib/chart.ts
// does it, so a picture and the page agree: a range from zero, ticks in
// round steps, which categories are labelled, and numbers in words, rounded
// as Intl.NumberFormat rounds. BRAND.md's "Chart numbers" table is read by
// both apps' tests, so the two cannot drift apart unnoticed.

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
// times a power of ten. A range a float cannot step through, which the
// brain's checks (values 1e-9 to 1e15) never pass, is drawn between its
// ends, as the dashboard draws it.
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
	if !(step > 0) || math.IsInf(step, 0) || math.IsInf(lo/step, 0) || math.IsInf(hi/step, 0) {
		return []float64{lo, hi}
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
	return grouped(trim(round(v, 2, 0)))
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
		_, point := shortest(m)
		out[i] = grouped(trim(round(m, 6-point, 0)))
	}
	return out
}

// units are compact's, by the power of ten each stands for.
var units = []struct {
	exp  int
	name string
}{{0, ""}, {3, "K"}, {6, "M"}, {9, "B"}, {12, "T"}}

// compact is v as 25K, 1.5M, 2B or 3T, digits decimals at most. What rounds
// up to a thousand of one unit is one of the next: 999,999 is 1M, not
// 1000K. Past T nothing is grouped: drawn refuses values that would need it.
func compact(v float64, digits int) string {
	u := 0
	for u+1 < len(units) && math.Abs(v) >= math.Pow10(units[u+1].exp) {
		u++
	}
	for {
		s := round(v, digits, units[u].exp)
		if u+1 < len(units) && thousand(s) {
			u++
			continue
		}
		return trim(s) + units[u].name
	}
}

// thousand is whether a rounded number is a thousand or more.
func thousand(s string) bool {
	whole, _, _ := strings.Cut(strings.TrimPrefix(s, "-"), ".")
	return len(whole) > 3
}

// shortest is |v|'s digits as the shortest decimal that reads back as v,
// and where its point goes: 0.125 is "125", 0, and 1234.5 is "12345", 4.
func shortest(v float64) (string, int) {
	mant, exp, _ := strings.Cut(strconv.FormatFloat(math.Abs(v), 'e', -1, 64), "e")
	e, _ := strconv.Atoi(exp)
	return strings.Replace(mant, ".", "", 1), e + 1
}

// round is v divided by 10^shift, to places decimals (fewer than none
// rounds to tens, hundreds and on), as Intl.NumberFormat rounds: on the
// shortest decimal that reads back as v, half away from zero, so 0.125 is
// 0.13 and 1.005 is 1.01 where the float's binary would round down. Zeros
// trail to the place; a zero is never signed.
func round(v float64, places, shift int) string {
	digits, point := shortest(v)
	point -= shift
	n := point + places
	var r []byte
	switch {
	case n < 0:
	case n >= len(digits):
		r = append([]byte(digits), bytes.Repeat([]byte("0"), n-len(digits))...)
	default:
		r = []byte(digits[:n])
		if digits[n] >= '5' {
			r = up(r)
		}
	}
	var whole, frac string
	if places > 0 {
		if len(r) < places+1 {
			r = append(bytes.Repeat([]byte("0"), places+1-len(r)), r...)
		}
		whole, frac = string(r[:len(r)-places]), string(r[len(r)-places:])
	} else {
		whole = string(r) + strings.Repeat("0", -places)
	}
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	sign := ""
	if v < 0 && strings.Trim(whole+frac, "0") != "" {
		sign = "-"
	}
	if frac != "" {
		return sign + whole + "." + frac
	}
	return sign + whole
}

// up adds one to a number's digits, carrying.
func up(r []byte) []byte {
	for i := len(r) - 1; i >= 0; i-- {
		if r[i] < '9' {
			r[i]++
			return r
		}
		r[i] = '0'
	}
	return append([]byte("1"), r...)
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
