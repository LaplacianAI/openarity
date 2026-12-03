package runtime

import (
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// The report: medians with a bootstrap interval, code against ReAct run by
// run, and the design's decision rule applied to them.

const (
	benchResamples = 10_000
	// benchTokenCut is how far median total tokens must fall on T1 to T4.
	benchTokenCut = 0.30
	// benchSuccessSlack is how many points below ReAct's success code may be.
	benchSuccessSlack = 2.0
	// benchNoToolSlack is how much worse T6's median tokens may be.
	benchNoToolSlack = 0.05
	// benchEpsilon keeps a share exactly on a line, 1.05 as a float, on the right side of it.
	benchEpsilon = 1e-9
)

// benchRuled are the tasks the token rule is weighed on.
var benchRuled = []string{"T1", "T2", "T3", "T4"}

func benchMedian(xs []float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	s := slices.Sorted(slices.Values(xs))
	m := len(s) / 2
	if len(s)%2 == 1 {
		return s[m]
	}
	return (s[m-1] + s[m]) / 2
}

// bootstrap is the 95% interval of the median of xs, from resamples drawn
// with a fixed seed, so a report read twice says the same.
func benchBootstrap(xs []float64) (float64, float64) {
	if len(xs) == 0 {
		return math.NaN(), math.NaN()
	}
	r := rand.New(rand.NewPCG(7, 11))
	meds := make([]float64, benchResamples)
	sample := make([]float64, len(xs))
	for i := range meds {
		for j := range sample {
			sample[j] = xs[r.IntN(len(xs))]
		}
		meds[i] = benchMedian(sample)
	}
	slices.Sort(meds)
	return meds[int(0.025*float64(benchResamples))], meds[int(0.975*float64(benchResamples))-1]
}

// benchCell is one model's runs of one task in one arm.
type benchCell struct {
	runs []benchRecord
}

func (c benchCell) of(f func(benchRecord) float64) []float64 {
	out := make([]float64, len(c.runs))
	for i, r := range c.runs {
		out[i] = f(r)
	}
	return out
}

func (c benchCell) success() float64 {
	if len(c.runs) == 0 {
		return math.NaN()
	}
	n := 0
	for _, r := range c.runs {
		if r.OK {
			n++
		}
	}
	return 100 * float64(n) / float64(len(c.runs))
}

func (c benchCell) total() float64 {
	return benchMedian(c.of(func(r benchRecord) float64 { return float64(r.Total()) }))
}

type benchKey struct {
	model, task string
	code        bool
	size        int
}

func benchGroup(records []benchRecord) map[benchKey]benchCell {
	out := map[benchKey]benchCell{}
	for _, r := range records {
		k := benchKey{r.Model, r.Task, r.Code, r.Size}
		c := out[k]
		c.runs = append(c.runs, r)
		out[k] = c
	}
	return out
}

// benchVerdict is the decision rule at one model and size.
type benchVerdict struct {
	model string
	size  int
	// change is code's median total tokens against ReAct's, by task: -0.4
	// is 40% fewer.
	change map[string]float64
	// successGap is code's success less ReAct's, in points, by task.
	successGap map[string]float64
	holds      bool
	why        []string
}

func benchDecide(cells map[benchKey]benchCell, model string, size int) benchVerdict {
	v := benchVerdict{model: model, size: size, change: map[string]float64{}, successGap: map[string]float64{}, holds: true}
	for _, task := range append(slices.Clone(benchRuled), "T6") {
		react, code := cells[benchKey{model, task, false, size}], cells[benchKey{model, task, true, size}]
		if len(react.runs) == 0 || len(code.runs) == 0 {
			v.holds = false
			v.why = append(v.why, task+" has no runs in one arm")
			continue
		}
		v.change[task] = code.total()/react.total() - 1
		v.successGap[task] = code.success() - react.success()
	}
	for _, task := range benchRuled {
		change, ok := v.change[task]
		if !ok {
			continue
		}
		if change > -benchTokenCut+benchEpsilon {
			v.holds = false
			v.why = append(v.why, fmt.Sprintf("%s tokens %+.0f%%, not %.0f%% fewer", task, 100*change, 100*benchTokenCut))
		}
		if gap := v.successGap[task]; gap < -benchSuccessSlack-benchEpsilon {
			v.holds = false
			v.why = append(v.why, fmt.Sprintf("%s success %.1f points below ReAct's", task, -gap))
		}
	}
	if change, ok := v.change["T6"]; ok && change > benchNoToolSlack+benchEpsilon {
		v.holds = false
		v.why = append(v.why, fmt.Sprintf("T6 tokens %+.0f%%, more than %.0f%% worse", 100*change, 100*benchNoToolSlack))
	}
	return v
}

// pairedDiff is code's total tokens less ReAct's, run by run (run i of one
// arm against run i of the other), as its median and interval.
func benchPairedDiff(react, code benchCell) (float64, float64, float64, int) {
	byRun := map[int]benchRecord{}
	for _, r := range react.runs {
		byRun[r.Run] = r
	}
	var diffs []float64
	for _, c := range code.runs {
		if r, ok := byRun[c.Run]; ok {
			diffs = append(diffs, float64(c.Total()-r.Total()))
		}
	}
	lo, hi := benchBootstrap(diffs)
	return benchMedian(diffs), lo, hi, len(diffs)
}

// writeBenchReport writes the report as markdown: per model, every task and
// arm, code against ReAct, and the rule.
func writeBenchReport(w io.Writer, records []benchRecord) bool {
	cells := benchGroup(records)
	var models []string
	sizes := map[int]bool{}
	tasks := map[string]bool{}
	for _, r := range records {
		if !slices.Contains(models, r.Model) {
			models = append(models, r.Model)
		}
		sizes[r.Size], tasks[r.Task] = true, true
	}
	slices.Sort(models)
	sizeList := slices.Sorted(func(yield func(int) bool) {
		for s := range sizes {
			if !yield(s) {
				return
			}
		}
	})
	var taskList []string
	for _, t := range benchTasks() {
		if tasks[t.ID] {
			taskList = append(taskList, t.ID)
		}
	}

	fmt.Fprintf(w, "# Code mode against ReAct\n\n%d runs. Tokens are input plus output, cached or not; spent counts a cached token as a tenth. "+
		"Medians, with a 95%% bootstrap interval of %d resamples.\n", len(records), benchResamples)
	offer := len(models) > 0
	for _, model := range models {
		fmt.Fprintf(w, "\n## %s\n\n", model)
		fmt.Fprintln(w, "| Task | Arm | Runs | Success | Tokens | 95% CI | Spent | Steps | Calls | Nested | Script failures | Errors | Wall s |")
		fmt.Fprintln(w, "| --- | --- | --: | --: | --: | --- | --: | --: | --: | --: | --: | --: | --: |")
		for _, task := range taskList {
			for _, size := range sizeList {
				for _, code := range []bool{false, true} {
					c, ok := cells[benchKey{model, task, code, size}]
					if !ok {
						continue
					}
					totals := c.of(func(r benchRecord) float64 { return float64(r.Total()) })
					lo, hi := benchBootstrap(totals)
					failures, errs := 0, 0
					for _, r := range c.runs {
						failures += r.CellFailures
						if r.Err != "" {
							errs++
						}
					}
					fmt.Fprintf(w, "| %s | %s | %d | %.1f%% | %.0f | %.0f–%.0f | %.0f | %.1f | %.1f | %.1f | %d | %d | %.1f |\n",
						task, benchArm{Code: code, Size: size}, len(c.runs), c.success(), benchMedian(totals), lo, hi,
						benchMedian(c.of(func(r benchRecord) float64 { return float64(r.Spent) })),
						benchMedian(c.of(func(r benchRecord) float64 { return float64(r.Steps) })),
						benchMedian(c.of(func(r benchRecord) float64 { return float64(r.Calls) })),
						benchMedian(c.of(func(r benchRecord) float64 { return float64(r.Nested) })),
						failures, errs,
						benchMedian(c.of(func(r benchRecord) float64 { return float64(r.WallMS) / 1000 })))
				}
			}
		}

		fmt.Fprintln(w, "\n| Task | Size | Tokens, code against ReAct | Paired difference | 95% CI | Pairs | Success, ReAct → code |")
		fmt.Fprintln(w, "| --- | --: | --: | --: | --- | --: | --- |")
		for _, task := range taskList {
			for _, size := range sizeList {
				react, okR := cells[benchKey{model, task, false, size}]
				code, okC := cells[benchKey{model, task, true, size}]
				if !okR || !okC {
					continue
				}
				d, lo, hi, n := benchPairedDiff(react, code)
				fmt.Fprintf(w, "| %s | %d | %+.0f%% | %+.0f | %+.0f to %+.0f | %d | %.1f%% → %.1f%% |\n",
					task, size, 100*(code.total()/react.total()-1), d, lo, hi, n, react.success(), code.success())
			}
		}

		fmt.Fprintf(w, "\nThe rule: on T1 to T4, median tokens %.0f%% fewer with success no more than %.0f points below ReAct's, "+
			"and T6 no more than %.0f%% worse.\n\n", 100*benchTokenCut, benchSuccessSlack, 100*benchNoToolSlack)
		fmt.Fprintln(w, "| Size | T1 | T2 | T3 | T4 | T6 | Holds |")
		fmt.Fprintln(w, "| --: | --: | --: | --: | --: | --: | --- |")
		for _, size := range sizeList {
			v := benchDecide(cells, model, size)
			row := []string{fmt.Sprint(size)}
			for _, task := range append(slices.Clone(benchRuled), "T6") {
				if c, ok := v.change[task]; ok {
					row = append(row, fmt.Sprintf("%+.0f%%", 100*c))
				} else {
					row = append(row, "–")
				}
			}
			holds := "yes"
			if !v.holds {
				holds = "no: " + strings.Join(v.why, "; ")
				offer = false
			}
			fmt.Fprintf(w, "| %s | %s |\n", strings.Join(row, " | "), holds)
		}
	}
	verdict := "stays an experimental option"
	if offer {
		verdict = "is worth offering: the rule holds for every model at every size"
	}
	fmt.Fprintf(w, "\n**Verdict:** code mode %s.\n", verdict)
	return offer
}

// --- its tests ---

// benchRuns are n runs of one cell, each with total tokens total and ok for
// the first succeed of them.
func benchRuns(model, task string, code bool, size, n, total, succeed int) []benchRecord {
	out := make([]benchRecord, n)
	for i := range out {
		out[i] = benchRecord{Model: model, Task: task, Code: code, Size: size, Run: i, Input: total, OK: i < succeed}
	}
	return out
}

// benchRuledRuns are react and code runs of T1 to T4 and T6, code's tokens
// a share of ReAct's, and T6's code a share of its own.
func benchRuledRuns(codeShare, t6Share float64, codeSucceed int) []benchRecord {
	var out []benchRecord
	for _, task := range benchRuled {
		out = append(out, benchRuns("m", task, false, 200, 100, 10_000, 100)...)
		out = append(out, benchRuns("m", task, true, 200, 100, int(10_000*codeShare), codeSucceed)...)
	}
	out = append(out, benchRuns("m", "T6", false, 200, 100, 1_000, 100)...)
	out = append(out, benchRuns("m", "T6", true, 200, 100, int(1_000*t6Share), 100)...)
	return out
}

func TestTheRuleHoldsAtExactlyAThirtyPercentCut(t *testing.T) {
	if v := benchDecide(benchGroup(benchRuledRuns(0.70, 1, 100)), "m", 200); !v.holds {
		t.Errorf("30%% fewer tokens should hold: %v", v.why)
	}
	if v := benchDecide(benchGroup(benchRuledRuns(0.71, 1, 100)), "m", 200); v.holds {
		t.Error("29% fewer tokens held")
	}
}

func TestTheRuleFailsOnSuccessMoreThanTwoPointsBelow(t *testing.T) {
	if v := benchDecide(benchGroup(benchRuledRuns(0.5, 1, 98)), "m", 200); !v.holds {
		t.Errorf("two points below should hold: %v", v.why)
	}
	if v := benchDecide(benchGroup(benchRuledRuns(0.5, 1, 97)), "m", 200); v.holds {
		t.Error("three points below held")
	}
}

func TestTheRuleFailsOnT6Alone(t *testing.T) {
	v := benchDecide(benchGroup(benchRuledRuns(0.5, 1.06, 100)), "m", 200)
	if v.holds || len(v.why) != 1 || !strings.HasPrefix(v.why[0], "T6") {
		t.Errorf("a T6 6%% worse and nothing else: holds %v, why %v", v.holds, v.why)
	}
	if v := benchDecide(benchGroup(benchRuledRuns(0.5, 1.05, 100)), "m", 200); !v.holds {
		t.Errorf("a T6 5%% worse should hold: %v", v.why)
	}
}

func TestTheRuleFailsWhenAnArmHasNoRuns(t *testing.T) {
	runs := slices.DeleteFunc(benchRuledRuns(0.5, 1, 100), func(r benchRecord) bool { return r.Task == "T3" && r.Code })
	if v := benchDecide(benchGroup(runs), "m", 200); v.holds {
		t.Error("held with T3's code arm missing")
	}
}

func TestMedianAndItsInterval(t *testing.T) {
	if m := benchMedian([]float64{5, 1, 3}); m != 3 {
		t.Errorf("median of 1 3 5 = %v", m)
	}
	if m := benchMedian([]float64{4, 1, 3, 2}); m != 2.5 {
		t.Errorf("median of 1 2 3 4 = %v", m)
	}
	if lo, hi := benchBootstrap([]float64{7, 7, 7}); lo != 7 || hi != 7 {
		t.Errorf("a constant's interval = %v–%v", lo, hi)
	}
	xs := make([]float64, 100)
	for i := range xs {
		xs[i] = float64(i)
	}
	lo, hi := benchBootstrap(xs)
	if lo >= benchMedian(xs) || hi <= benchMedian(xs) || lo < 30 || hi > 70 {
		t.Errorf("interval of 0..99 = %v–%v", lo, hi)
	}
}

func TestThePairedDifferenceIsRunByRun(t *testing.T) {
	// Out of order, as parallel runs finish, and run 3 has no partner: it is
	// left out, not paired with another.
	react := benchCell{runs: []benchRecord{{Run: 2, Input: 900}, {Run: 0, Input: 100}, {Run: 1, Input: 300}}}
	code := benchCell{runs: []benchRecord{{Run: 0, Input: 50}, {Run: 1, Input: 250}, {Run: 2, Input: 850}, {Run: 3, Input: 1}}}
	d, _, _, n := benchPairedDiff(react, code)
	if n != 3 || d != -50 {
		t.Errorf("paired difference %v over %d pairs, want -50 over 3", d, n)
	}
}

func TestTheReportSaysTheVerdict(t *testing.T) {
	var b strings.Builder
	if !writeBenchReport(&b, benchRuledRuns(0.5, 1, 100)) || !strings.Contains(b.String(), "worth offering") {
		t.Errorf("a passing set reported:\n%s", b.String())
	}
	b.Reset()
	if writeBenchReport(&b, benchRuledRuns(0.9, 1, 100)) || !strings.Contains(b.String(), "experimental") ||
		!strings.Contains(b.String(), "T1 tokens -10%") {
		t.Errorf("a failing set reported:\n%s", b.String())
	}
}
