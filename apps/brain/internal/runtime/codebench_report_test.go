package runtime

// The report: medians with a bootstrap interval, code against ReAct run by
// run, and the design's decision rule applied to them.

import (
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

const (
	benchResamples = 10_000
	// benchLo and benchHi are the 2.5th and 97.5th percentiles' places
	// among the sorted resamples.
	benchLo = benchResamples * 25 / 1000
	benchHi = benchResamples*975/1000 - 1
	// benchMinRuns is the fewest runs an arm needs on a task for the rule to
	// be applied at all: at 20 one run is 5 points of success.
	benchMinRuns = 20
	// benchTokenCut is how far median total tokens must fall on a task
	// ruled benchCut.
	benchTokenCut = 0.30
	// benchSuccessSlack is how many points below ReAct's success code may be
	// on any task.
	benchSuccessSlack = 2.0
	// benchNoToolSlack is how much worse median tokens may be on a task
	// ruled benchNoWorse.
	benchNoToolSlack = 0.05
	// benchEpsilon keeps a share exactly on a line, 1.05 as a float, on the
	// right side of it.
	benchEpsilon = 1e-9
	// benchMinModels is the fewest models a verdict is drawn from.
	benchMinModels = 2
)

// benchMedian is the median of xs; NaN for none.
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

// benchBootstrap is the 95% interval of the median of xs, from resamples
// drawn with a fixed seed, so a report read twice says the same.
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
	return meds[benchLo], meds[benchHi]
}

// benchCell is one model's runs of one task in one arm.
type benchCell struct {
	runs []benchRecord
}

// usable is the runs that were made: a run the gateway or the bench could
// not make says nothing about the model, and its zero tokens would drag a
// median down.
func (c benchCell) usable() benchCell {
	return benchCell{runs: slices.DeleteFunc(slices.Clone(c.runs), func(r benchRecord) bool { return r.Err != "" })}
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
	// partial is a benchmark the rule cannot be applied to: a task missing,
	// an arm with too few runs made, or runs not made that a resume would
	// make.
	partial bool
	why     []string
}

func (v *benchVerdict) fail(partial bool, format string, args ...any) {
	v.holds = false
	v.partial = v.partial || partial
	v.why = append(v.why, fmt.Sprintf(format, args...))
}

func benchDecide(cells map[benchKey]benchCell, model string, size int) benchVerdict {
	v := benchVerdict{model: model, size: size, change: map[string]float64{}, successGap: map[string]float64{}, holds: true}
	for _, task := range benchTasks() {
		rawReact, rawCode := cells[benchKey{model, task.ID, false, size}], cells[benchKey{model, task.ID, true, size}]
		react, code := rawReact.usable(), rawCode.usable()
		if lost := len(rawReact.runs) + len(rawCode.runs) - len(react.runs) - len(code.runs); lost > 0 {
			v.fail(true, "%s: %d of %d runs could not be made", task.ID, lost, len(rawReact.runs)+len(rawCode.runs))
		}
		if len(react.runs) < benchMinRuns || len(code.runs) < benchMinRuns {
			v.fail(true, "%s: %d and %d runs made, fewer than %d in an arm", task.ID, len(react.runs), len(code.runs), benchMinRuns)
			continue
		}
		rt, ct := react.total(), code.total()
		// Written so a NaN fails it too, though a cell of benchMinRuns runs
		// made always has a median.
		if !(rt > 0) || !(ct > 0) {
			v.fail(false, "%s: no tokens were counted in an arm", task.ID)
			continue
		}
		change := ct/rt - 1
		v.change[task.ID] = change
		gap := code.success() - react.success()
		v.successGap[task.ID] = gap
		if gap < -benchSuccessSlack-benchEpsilon {
			v.fail(false, "%s success %.1f points below ReAct's", task.ID, -gap)
		}
		switch task.Rule {
		case benchCut:
			if change > -benchTokenCut+benchEpsilon {
				v.fail(false, "%s tokens %+.0f%%, not %.0f%% fewer", task.ID, 100*change, 100*benchTokenCut)
			}
		case benchNoWorse:
			if change > benchNoToolSlack+benchEpsilon {
				v.fail(false, "%s tokens %+.0f%%, more than %.0f%% worse", task.ID, 100*change, 100*benchNoToolSlack)
			}
		case benchSucceeds:
		}
	}
	return v
}

// benchDiff is code's total tokens less ReAct's, run by run: run i of one
// arm against run i of the other.
type benchDiff struct {
	Median, Lo, Hi float64
	Pairs          int
}

func benchPairedDiff(react, code benchCell) benchDiff {
	byRun := map[int]benchRecord{}
	for _, r := range react.usable().runs {
		byRun[r.Run] = r
	}
	var diffs []float64
	for _, c := range code.usable().runs {
		if r, ok := byRun[c.Run]; ok {
			diffs = append(diffs, float64(c.Total()-r.Total()))
		}
	}
	lo, hi := benchBootstrap(diffs)
	return benchDiff{Median: benchMedian(diffs), Lo: lo, Hi: hi, Pairs: len(diffs)}
}

// benchNum is x for a table: a dash where there is no number.
func benchNum(format string, x float64) string {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return "–"
	}
	return fmt.Sprintf(format, x)
}

// benchReport is what the report is drawn from.
type benchReport struct {
	cells  map[benchKey]benchCell
	models []string
	sizes  []int
	tasks  []benchTask
}

func newBenchReport(records []benchRecord) benchReport {
	r := benchReport{cells: benchGroup(records)}
	tasks := map[string]bool{}
	for _, rec := range records {
		if !slices.Contains(r.models, rec.Model) {
			r.models = append(r.models, rec.Model)
		}
		if !slices.Contains(r.sizes, rec.Size) {
			r.sizes = append(r.sizes, rec.Size)
		}
		tasks[rec.Task] = true
	}
	slices.Sort(r.models)
	slices.Sort(r.sizes)
	for _, t := range benchTasks() {
		if tasks[t.ID] {
			r.tasks = append(r.tasks, t)
		}
	}
	return r
}

// writeBenchReport writes the report as markdown: per model, every task and
// arm, code against ReAct, and the rule; and returns whether code mode is
// worth offering by it.
func writeBenchReport(w io.Writer, records []benchRecord) (bool, error) {
	r := newBenchReport(records)
	var b strings.Builder
	fmt.Fprintf(&b, "# Code mode against ReAct\n\n%d runs, suite %s. Tokens are input plus output, cached or not; "+
		"spent counts a cached token as a tenth. Medians, with a 95%% bootstrap interval of %d resamples. "+
		"A run that could not be made (the gateway refused, or went away) is left out and counted under Not made. "+
		"Tools are found with the brain's graph tool over a hashed bag of words, not the team's embedding model.\n",
		len(records), benchSuite(), benchResamples)
	fmt.Fprintf(&b, "\nThe rule compares medians, not intervals: at %d runs an arm, one run is %.0f points of success, "+
		"and a cut whose paired interval spans zero can still hold. Read the intervals beside it.\n",
		benchMinRuns, 100.0/benchMinRuns)
	fmt.Fprintf(&b, "\nThe rule, at every size for every model: on every task success no more than %.0f points below ReAct's; "+
		"on %s median tokens %.0f%% fewer; on %s no more than %.0f%% more; each arm with %d runs made at least; "+
		"%d models at least, each at sizes %v.\n",
		benchSuccessSlack, benchRuledIDs(benchCut), 100*benchTokenCut, benchRuledIDs(benchNoWorse), 100*benchNoToolSlack, benchMinRuns,
		benchMinModels, benchSizes)

	// One model says nothing of another: too few is partial, however well
	// the one did.
	offer, partial := len(r.models) >= benchMinModels, len(r.models) < benchMinModels
	for _, model := range r.models {
		fmt.Fprintf(&b, "\n## %s\n", model)
		r.writeArms(&b, model)
		r.writePairs(&b, model)
		holds, cut := r.writeRule(&b, model)
		offer = offer && holds
		partial = partial || cut
	}
	switch {
	case offer:
		b.WriteString("\n**Verdict:** code mode is worth offering: the rule holds for every model at every size.\n")
	case partial:
		b.WriteString("\n**Verdict:** none. The benchmark is partial: too few models, a task or size missing, " +
			"an arm with too few runs made, or runs not made that a resume would make.\n")
	default:
		b.WriteString("\n**Verdict:** code mode stays an experimental option.\n")
	}
	_, err := io.WriteString(w, b.String())
	return offer, err
}

func benchRuledIDs(rule benchRule) string {
	var ids []string
	for _, t := range benchTasks() {
		if t.Rule == rule {
			ids = append(ids, t.ID)
		}
	}
	return strings.Join(ids, ", ")
}

func (r benchReport) writeArms(b *strings.Builder, model string) {
	b.WriteString("\n| Task | Arm | Made | Not made | Success | Tokens | 95% CI | Spent | Steps | Calls | Nested | Script failures | Wall s |\n")
	b.WriteString("| --- | --- | --: | --: | --: | --: | --- | --: | --: | --: | --: | --: | --: |\n")
	for _, task := range r.tasks {
		for _, size := range r.sizes {
			for _, code := range []bool{false, true} {
				raw, ok := r.cells[benchKey{model, task.ID, code, size}]
				if !ok {
					continue
				}
				c := raw.usable()
				totals := c.of(func(r benchRecord) float64 { return float64(r.Total()) })
				lo, hi := benchBootstrap(totals)
				failures := 0
				for _, rec := range c.runs {
					failures += rec.CellFailures
				}
				med := func(f func(benchRecord) float64) float64 { return benchMedian(c.of(f)) }
				fmt.Fprintf(b, "| %s %s | %s | %d | %d | %s | %s | %s–%s | %s | %s | %s | %s | %d | %s |\n",
					task.ID, task.What, benchArm{Code: code, Size: size}, len(c.runs), len(raw.runs)-len(c.runs),
					benchNum("%.1f%%", c.success()), benchNum("%.0f", benchMedian(totals)), benchNum("%.0f", lo), benchNum("%.0f", hi),
					benchNum("%.0f", med(func(r benchRecord) float64 { return float64(r.Spent) })),
					benchNum("%.1f", med(func(r benchRecord) float64 { return float64(r.Steps) })),
					benchNum("%.1f", med(func(r benchRecord) float64 { return float64(r.Calls) })),
					benchNum("%.1f", med(func(r benchRecord) float64 { return float64(r.Nested) })),
					failures,
					benchNum("%.1f", med(func(r benchRecord) float64 { return float64(r.WallMS) / 1000 })))
			}
		}
	}
}

func (r benchReport) writePairs(b *strings.Builder, model string) {
	b.WriteString("\n| Task | Size | Tokens, code against ReAct | Paired difference | 95% CI | Pairs | Success, ReAct → code |\n")
	b.WriteString("| --- | --: | --: | --: | --- | --: | --- |\n")
	for _, task := range r.tasks {
		for _, size := range r.sizes {
			react, okR := r.cells[benchKey{model, task.ID, false, size}]
			code, okC := r.cells[benchKey{model, task.ID, true, size}]
			if !okR || !okC {
				continue
			}
			react, code = react.usable(), code.usable()
			d := benchPairedDiff(react, code)
			fmt.Fprintf(b, "| %s | %d | %s | %s | %s to %s | %d | %s → %s |\n",
				task.ID, size, benchNum("%+.0f%%", 100*(code.total()/react.total()-1)),
				benchNum("%+.0f", d.Median), benchNum("%+.0f", d.Lo), benchNum("%+.0f", d.Hi), d.Pairs,
				benchNum("%.1f%%", react.success()), benchNum("%.1f%%", code.success()))
		}
	}
}

// writeRule writes the rule's table for model, and whether it held at every
// size and whether the benchmark was too partial to say.
func (r benchReport) writeRule(b *strings.Builder, model string) (bool, bool) {
	b.WriteString("\n| Size |")
	for _, t := range benchTasks() {
		fmt.Fprintf(b, " %s |", t.ID)
	}
	b.WriteString(" Holds |\n| --: |" + strings.Repeat(" --: |", len(benchTasks())) + " --- |\n")
	holds, partial := true, false
	// Every size the benchmark has, not only those with runs: a size
	// missing makes its row partial.
	for _, size := range benchSizes {
		v := benchDecide(r.cells, model, size)
		fmt.Fprintf(b, "| %d |", size)
		for _, t := range benchTasks() {
			c, ok := v.change[t.ID]
			if !ok {
				c = math.NaN()
			}
			fmt.Fprintf(b, " %s |", benchNum("%+.0f%%", 100*c))
		}
		verdict := "yes"
		if !v.holds {
			verdict = "no: " + strings.Join(v.why, "; ")
		}
		fmt.Fprintf(b, " %s |\n", verdict)
		holds = holds && v.holds
		partial = partial || v.partial
	}
	return holds, partial
}

// --- its tests ---

// benchRuns are n runs of one cell, each with total tokens total, the first
// succeed of them ok.
func benchRuns(model, task string, code bool, size, n, total, succeed int) []benchRecord {
	out := make([]benchRecord, n)
	for i := range out {
		out[i] = benchRecord{Model: model, Task: task, Code: code, Size: size, Run: i, Input: total, OK: i < succeed}
	}
	return out
}

// benchSet is a whole benchmark at one model and size: every task's ReAct
// runs at 10,000 tokens and all ok, and code's at a share of that, with
// what a test changes.
type benchSet struct {
	share   float64        // code's tokens against ReAct's on the cut tasks
	t6Share float64        // and on T6
	succeed map[string]int // code's successes out of 100, by task; 100 when unset
	extra   func([]benchRecord) []benchRecord
}

func (s benchSet) runs() []benchRecord {
	var out []benchRecord
	for _, t := range benchTasks() {
		share := s.share
		if t.Rule == benchNoWorse {
			share = s.t6Share
		}
		ok, set := s.succeed[t.ID]
		if !set {
			ok = 100
		}
		out = append(out, benchRuns("m", t.ID, false, 200, 100, 10_000, 100)...)
		out = append(out, benchRuns("m", t.ID, true, 200, 100, int(10_000*share), ok)...)
	}
	if s.extra != nil {
		out = s.extra(out)
	}
	return out
}

func benchHolds(t *testing.T, s benchSet) benchVerdict {
	t.Helper()
	return benchDecide(benchGroup(s.runs()), "m", 200)
}

func TestTheRuleHoldsAtExactlyAThirtyPercentCut(t *testing.T) {
	if v := benchHolds(t, benchSet{share: 0.70, t6Share: 1}); !v.holds {
		t.Errorf("30%% fewer tokens should hold: %v", v.why)
	}
	if v := benchHolds(t, benchSet{share: 0.71, t6Share: 1}); v.holds {
		t.Error("29% fewer tokens held")
	}
}

func TestTheRuleHoldsEveryTaskToReActsSuccess(t *testing.T) {
	for _, task := range benchTasks() {
		if v := benchHolds(t, benchSet{share: 0.5, t6Share: 1, succeed: map[string]int{task.ID: 98}}); !v.holds {
			t.Errorf("%s two points below should hold: %v", task.ID, v.why)
		}
		v := benchHolds(t, benchSet{share: 0.5, t6Share: 1, succeed: map[string]int{task.ID: 97}})
		if v.holds || len(v.why) != 1 || !strings.HasPrefix(v.why[0], task.ID+" success") {
			t.Errorf("%s three points below: holds %v, why %v", task.ID, v.holds, v.why)
		}
	}
}

func TestAtTwentyRunsOneMoreFailureBreaksTheRule(t *testing.T) {
	v := benchHolds(t, benchSet{share: 0.5, t6Share: 1, extra: func(runs []benchRecord) []benchRecord {
		// Twenty a cell, and code's T7 fails once.
		runs = slices.DeleteFunc(runs, func(r benchRecord) bool { return r.Run >= benchMinRuns })
		for i, r := range runs {
			if r.Task == "T7" && r.Code && r.Run == 0 {
				runs[i].OK = false
			}
		}
		return runs
	}})
	if v.holds || v.partial {
		t.Errorf("19 of 20 against 20 of 20 held: %v", v.why)
	}
}

func TestTheRuleFailsOnTheNoToolTaskAlone(t *testing.T) {
	v := benchHolds(t, benchSet{share: 0.5, t6Share: 1.06})
	if v.holds || len(v.why) != 1 || !strings.HasPrefix(v.why[0], "T6") {
		t.Errorf("a T6 6%% worse and nothing else: holds %v, why %v", v.holds, v.why)
	}
	if v := benchHolds(t, benchSet{share: 0.5, t6Share: 1.05}); !v.holds {
		t.Errorf("a T6 5%% worse should hold: %v", v.why)
	}
}

func TestTheRuleIsPartialWithoutEveryTaskAndEnoughRuns(t *testing.T) {
	for name, drop := range map[string]func(benchRecord) bool{
		"T3's code arm":     func(r benchRecord) bool { return r.Task == "T3" && r.Code },
		"T6's ReAct arm":    func(r benchRecord) bool { return r.Task == "T6" && !r.Code },
		"T7 altogether":     func(r benchRecord) bool { return r.Task == "T7" },
		"all but 19 of T1s": func(r benchRecord) bool { return r.Task == "T1" && r.Run >= benchMinRuns-1 },
	} {
		v := benchHolds(t, benchSet{share: 0.5, t6Share: 1, extra: func(runs []benchRecord) []benchRecord {
			return slices.DeleteFunc(runs, drop)
		}})
		if v.holds || !v.partial {
			t.Errorf("without %s: holds %v, partial %v", name, v.holds, v.partial)
		}
	}
}

func TestTheRuleLeavesRunsNotMadeOutAndFails(t *testing.T) {
	// Twenty runs the gateway refused, at no tokens and not ok, beside the
	// hundred made: left out of the medians and the success, and making the
	// benchmark partial, as a resume would make them.
	v := benchHolds(t, benchSet{share: 0.5, t6Share: 1, extra: func(runs []benchRecord) []benchRecord {
		for i := range 20 {
			runs = append(runs, benchRecord{Model: "m", Task: "T1", Code: true, Size: 200, Run: 100 + i, Err: "gateway 502"})
		}
		return runs
	}})
	if v.change["T1"] != -0.5 || v.successGap["T1"] != 0 {
		t.Errorf("T1 change %v, gap %v: the runs not made were counted", v.change["T1"], v.successGap["T1"])
	}
	if v.holds || !v.partial || !strings.Contains(strings.Join(v.why, ";"), "20 of 220 runs could not be made") {
		t.Errorf("holds %v, partial %v, why %v", v.holds, v.partial, v.why)
	}
}

func TestTheRuleFailsWhenNoRunWasMadeOrCounted(t *testing.T) {
	allErr := func(runs []benchRecord) []benchRecord {
		for i := range runs {
			runs[i] = benchRecord{Model: runs[i].Model, Task: runs[i].Task, Code: runs[i].Code, Size: runs[i].Size, Run: runs[i].Run, Err: "bad key"}
		}
		return runs
	}
	if v := benchHolds(t, benchSet{share: 0.5, t6Share: 1, extra: allErr}); v.holds {
		t.Error("held with every run refused by the gateway")
	}
	noTokens := func(runs []benchRecord) []benchRecord {
		for i := range runs {
			runs[i].Input = 0
		}
		return runs
	}
	v := benchHolds(t, benchSet{share: 0.5, t6Share: 1, extra: noTokens})
	if v.holds || !strings.Contains(strings.Join(v.why, ";"), "no tokens") {
		t.Errorf("held with no tokens counted: %v", v.why)
	}
}

func TestMedianAndItsInterval(t *testing.T) {
	if m := benchMedian([]float64{5, 1, 3}); m != 3 {
		t.Errorf("median of 1 3 5 = %v", m)
	}
	if m := benchMedian([]float64{4, 1, 3, 2}); m != 2.5 {
		t.Errorf("median of 1 2 3 4 = %v", m)
	}
	if m := benchMedian(nil); !math.IsNaN(m) {
		t.Errorf("median of nothing = %v", m)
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
	// Out of order, as parallel runs finish; run 3 has no partner and run 4
	// was not made: both are left out, not paired with another.
	react := benchCell{runs: []benchRecord{{Run: 2, Input: 900}, {Run: 0, Input: 100}, {Run: 1, Input: 300}, {Run: 4, Input: 5}}}
	code := benchCell{runs: []benchRecord{{Run: 0, Input: 50}, {Run: 1, Input: 250}, {Run: 2, Input: 850}, {Run: 3, Input: 1}, {Run: 4, Err: "502"}}}
	if d := benchPairedDiff(react, code); d.Pairs != 3 || d.Median != -50 {
		t.Errorf("paired difference %v over %d pairs, want -50 over 3", d.Median, d.Pairs)
	}
	if d := benchPairedDiff(react, benchCell{}); d.Pairs != 0 || benchNum("%+.0f", d.Median) != "–" {
		t.Errorf("no pairs: %+v", d)
	}
}

// benchEverywhere is runs, benchMinRuns of a cell, at every size for two
// models: the whole benchmark the report needs to say anything.
func benchEverywhere(runs []benchRecord) []benchRecord {
	var out []benchRecord
	for _, model := range []string{"m", "n"} {
		for _, size := range benchSizes {
			for _, r := range runs {
				if r.Run < benchMinRuns {
					r.Model, r.Size = model, size
					out = append(out, r)
				}
			}
		}
	}
	return out
}

func TestTheReportSaysTheVerdict(t *testing.T) {
	only := func(keep func(benchRecord) bool) func([]benchRecord) []benchRecord {
		return func(runs []benchRecord) []benchRecord {
			return slices.DeleteFunc(runs, func(r benchRecord) bool { return !keep(r) })
		}
	}
	whole := func(s benchSet) []benchRecord { return benchEverywhere(s.runs()) }
	for _, tc := range []struct {
		name  string
		runs  []benchRecord
		offer bool
		says  []string
	}{
		{"passing", whole(benchSet{share: 0.5, t6Share: 1}), true, []string{"worth offering", "suite " + benchSuite()}},
		{"failing", whole(benchSet{share: 0.9, t6Share: 1}), false, []string{"stays an experimental option", "T1 tokens -10%"}},
		{
			"a trial", whole(benchSet{share: 0.5, t6Share: 1, extra: only(func(r benchRecord) bool { return r.Task == "T1" || r.Task == "T6" })}),
			false,
			[]string{"Verdict:** none", "T2: 0 and 0 runs made"},
		},
		{
			"one model", only(func(r benchRecord) bool { return r.Model == "m" })(whole(benchSet{share: 0.5, t6Share: 1})),
			false,
			[]string{"Verdict:** none"},
		},
		{
			"a size missing", only(func(r benchRecord) bool { return r.Size != 50 })(whole(benchSet{share: 0.5, t6Share: 1})),
			false,
			[]string{"Verdict:** none", "| 50 |"},
		},
	} {
		var b strings.Builder
		offer, err := writeBenchReport(&b, tc.runs)
		if err != nil || offer != tc.offer {
			t.Errorf("%s: offer %v, %v", tc.name, offer, err)
		}
		for _, s := range tc.says {
			if !strings.Contains(b.String(), s) {
				t.Errorf("%s: the report does not say %q:\n%s", tc.name, s, b.String())
			}
		}
		if strings.Contains(b.String(), "NaN") {
			t.Errorf("%s: the report prints NaN", tc.name)
		}
	}
}
