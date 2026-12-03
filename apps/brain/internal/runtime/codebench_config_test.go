package runtime

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type benchConfig struct {
	baseURL, apiKey string
	models, tasks   []string
	runs, parallel  int
	out             string
	// dry lists the runs to make, and makes none.
	dry bool
}

// benchConfigFrom reads the benchmark's settings. Its errors name the make
// variable a person sets, beside the environment variable it becomes.
func benchConfigFrom(getenv func(string) string) (benchConfig, error) {
	c := benchConfig{
		baseURL: getenv("OPENARITY_LLM_BASE_URL"), apiKey: getenv("OPENARITY_LLM_API_KEY"),
		models: benchList(getenv("CODEBENCH_MODELS")), tasks: benchList(getenv("CODEBENCH_TASKS")),
		runs: benchMinRuns, parallel: 4, out: getenv("CODEBENCH_OUT"),
	}
	if s := getenv("CODEBENCH_DRY"); s != "" {
		dry, err := strconv.ParseBool(s)
		if err != nil {
			return c, fmt.Errorf("dry= (CODEBENCH_DRY) must be 1 or 0, and is %q", s)
		}
		c.dry = dry
	}
	for _, v := range []struct {
		make, env string
		into      *int
	}{{"runs", "CODEBENCH_RUNS", &c.runs}, {"parallel", "CODEBENCH_PARALLEL", &c.parallel}} {
		if s := getenv(v.env); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 {
				return c, fmt.Errorf("%s= (%s) must be a whole number above 0, and is %q", v.make, v.env, s)
			}
			*v.into = n
		}
	}
	switch {
	case c.baseURL == "" && !c.dry:
		return c, errors.New("OPENARITY_LLM_BASE_URL is not set: the benchmark needs a real gateway (its stub test runs in make check)")
	case c.out == "":
		return c, errors.New("bench_out= (CODEBENCH_OUT) is not set: where runs.jsonl and report.md go")
	case len(c.models) == 0:
		return c, errors.New("models= (CODEBENCH_MODELS) is not set: the models to run, comma separated")
	case len(c.models) < 2 && len(c.tasks) == 0:
		return c, errors.New("the benchmark needs two models at least; set tasks= (CODEBENCH_TASKS) for a trial with one")
	}
	for _, id := range c.tasks {
		if !slices.ContainsFunc(benchTasks(), func(t benchTask) bool { return t.ID == id }) {
			return c, fmt.Errorf("tasks= (CODEBENCH_TASKS) names %q, which is no task", id)
		}
	}
	return c, nil
}

func benchList(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func benchRunKey(model, task, arm string, run int) string {
	return fmt.Sprintf("%s\x00%s\x00%s\x00%d", model, task, arm, run)
}

// benchJudgeVersion is raised whenever a task's Check, or how a run is
// counted, changes: code the suite cannot hash, so a resume never mixes
// runs judged two ways.
const benchJudgeVersion = 1

// benchSuite names what a run was made against: the tasks and how they are
// judged, every tool a catalogue can hold, the data, the approval rules, and
// how the agent is set. Two runs.jsonl files with one suite can be read as
// one benchmark.
var benchSuite = sync.OnceValue(func() string {
	h := sha256.New()
	w := func(parts ...any) { _, _ = fmt.Fprintln(h, parts...) }
	w(benchJudgeVersion, benchApprovalMode, benchDenied)
	for _, t := range benchTasks() {
		w(t.ID, t.Prompt, t.Rule, t.FailClose)
	}
	for _, t := range append(benchTaskToolset(), benchFillers(benchSizes[len(benchSizes)-1]-benchTaskTools)...) {
		w(t.server, t.name, t.description, t.schema, t.hints)
	}
	d := benchDataset()
	data, _ := json.Marshal([]any{d.invoices, d.issues, d.email, benchRates, benchToday})
	w(string(data), benchInstructions, benchMaxSteps, benchMaxTokens, benchSizes)
	return hex.EncodeToString(h.Sum(nil))[:12]
})

// readBenchRuns reads runs.jsonl; a file not there yet holds no runs. A last
// line with no newline was cut off as it was written, by a benchmark
// stopped then: it is never read, and with cut it is cut from the file, so
// the next run appended starts a line of its own.
func readBenchRuns(path string, cut bool) ([]benchRecord, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []benchRecord
	r := bufio.NewReader(f)
	var at int64
	for {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			if len(line) > 0 && cut {
				return out, os.Truncate(path, at)
			}
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		var rec benchRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			return nil, fmt.Errorf("%s: the line at byte %d is not a run: %w", path, at, err)
		}
		out = append(out, rec)
		at += int64(len(line))
	}
}

// latestBenchRuns is each run once: the run that was made, or, for one
// never made, the last try. A run made once is never replaced, so a resume
// cannot turn a model's failure into a later success.
func latestBenchRuns(all []benchRecord) []benchRecord {
	chosen := map[string]int{}
	for i, r := range all {
		k := benchRunKey(r.Model, r.Task, r.Arm, r.Run)
		if j, seen := chosen[k]; !seen || all[j].Err != "" {
			chosen[k] = i
		}
	}
	var out []benchRecord
	for i, r := range all {
		if chosen[benchRunKey(r.Model, r.Task, r.Arm, r.Run)] == i {
			out = append(out, r)
		}
	}
	return out
}

// benchJob is one run to make.
type benchJob struct {
	model string
	task  benchTask
	arm   benchArm
	run   int
}

// benchPlan is the runs cfg asks for that done has not made, run by run, so
// a benchmark stopped early has every cell alike.
func benchPlan(cfg benchConfig, done []benchRecord) []benchJob {
	made := map[string]bool{}
	for _, r := range done {
		if r.Err == "" {
			made[benchRunKey(r.Model, r.Task, r.Arm, r.Run)] = true
		}
	}
	var jobs []benchJob
	for run := range cfg.runs {
		for _, model := range cfg.models {
			for _, task := range benchTasks() {
				if len(cfg.tasks) > 0 && !slices.Contains(cfg.tasks, task.ID) {
					continue
				}
				for _, arm := range benchArms() {
					if !made[benchRunKey(model, task.ID, arm.String(), run)] {
						jobs = append(jobs, benchJob{model, task, arm, run})
					}
				}
			}
		}
	}
	return jobs
}

// benchMade counts the runs that were made, of runs.
func benchMade(runs []benchRecord) int {
	n := 0
	for _, r := range runs {
		if r.Err == "" {
			n++
		}
	}
	return n
}

// benchOtherSuite is the first run of another suite in runs, if any.
func benchOtherSuite(runs []benchRecord) (benchRecord, bool) {
	for _, r := range runs {
		if r.Suite != benchSuite() {
			return r, true
		}
	}
	return benchRecord{}, false
}

func benchEnvOf(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestTheBenchConfigRefusesWhatCannotBeRun(t *testing.T) {
	ok := map[string]string{
		"OPENARITY_LLM_BASE_URL": "http://gateway", "CODEBENCH_MODELS": "a, b", "CODEBENCH_OUT": "/tmp/x",
	}
	with := func(change map[string]string) map[string]string {
		vars := maps.Clone(ok)
		maps.Copy(vars, change)
		return vars
	}
	c, err := benchConfigFrom(benchEnvOf(ok))
	if err != nil || !slices.Equal(c.models, []string{"a", "b"}) || c.runs != 20 || c.parallel != 4 || c.dry {
		t.Fatalf("a whole config: %+v, %v", c, err)
	}
	for _, tc := range []struct {
		name   string
		change map[string]string
		says   string
	}{
		{"no gateway", map[string]string{"OPENARITY_LLM_BASE_URL": ""}, "OPENARITY_LLM_BASE_URL"},
		{"dry not a yes or no", map[string]string{"CODEBENCH_DRY": "maybe"}, "dry="},
		{"nowhere to write", map[string]string{"CODEBENCH_OUT": ""}, "bench_out="},
		{"no models", map[string]string{"CODEBENCH_MODELS": " , "}, "models="},
		{"one model, all tasks", map[string]string{"CODEBENCH_MODELS": "a"}, "two models"},
		{"no such task", map[string]string{"CODEBENCH_TASKS": "T9"}, `tasks= (CODEBENCH_TASKS) names "T9"`},
		{"runs not a number", map[string]string{"CODEBENCH_RUNS": "twenty"}, "runs="},
		{"no runs", map[string]string{"CODEBENCH_RUNS": "0"}, "runs="},
		{"parallel below one", map[string]string{"CODEBENCH_PARALLEL": "-1"}, "parallel="},
	} {
		_, err := benchConfigFrom(benchEnvOf(with(tc.change)))
		if err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want an error saying %q", tc.name, err, tc.says)
		}
	}
	c, err = benchConfigFrom(benchEnvOf(with(map[string]string{
		"CODEBENCH_MODELS": "a", "CODEBENCH_TASKS": "T1,T6", "CODEBENCH_RUNS": "3", "CODEBENCH_DRY": "1",
	})))
	if err != nil || c.runs != 3 || !slices.Equal(c.tasks, []string{"T1", "T6"}) || !c.dry {
		t.Errorf("a dry trial with one model: %+v, %v", c, err)
	}
	// A dry run says what it would make, so it needs no gateway; dry=0 is
	// not dry.
	if c, err := benchConfigFrom(benchEnvOf(with(map[string]string{"OPENARITY_LLM_BASE_URL": "", "CODEBENCH_DRY": "true"}))); err != nil || !c.dry {
		t.Errorf("dry with no gateway: %+v, %v", c, err)
	}
	if c, err := benchConfigFrom(benchEnvOf(with(map[string]string{"CODEBENCH_DRY": "0"}))); err != nil || c.dry {
		t.Errorf("dry=0: %+v, %v", c, err)
	}
}

func benchWriteRuns(t *testing.T, path, tail string, runs ...benchRecord) {
	t.Helper()
	var b strings.Builder
	for _, r := range runs {
		line, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(line, '\n'))
	}
	b.WriteString(tail)
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBenchRunsResumeFromTheirFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.jsonl")
	if runs, err := readBenchRuns(path, true); err != nil || runs != nil {
		t.Fatalf("no file yet: %v, %v", runs, err)
	}
	benchWriteRuns(t, path, "",
		benchRecord{Model: "a", Task: "T1", Arm: "code/6", Run: 0, Err: "gateway 502"},
		benchRecord{Model: "a", Task: "T1", Arm: "react/6", Run: 0, Failure: "max steps"},
		benchRecord{Model: "a", Task: "T1", Arm: "code/6", Run: 0, OK: true},
		// Made twice, as two benchmarks writing one file would: the first
		// made counts, so a failure is never traded for a later success.
		benchRecord{Model: "a", Task: "T1", Arm: "react/6", Run: 0, OK: true},
	)
	all, err := readBenchRuns(path, true)
	if err != nil || len(all) != 4 {
		t.Fatalf("read %d runs, %v", len(all), err)
	}
	if n := benchMade(all); n != 3 {
		t.Errorf("%d made, want 3: a run the gateway refused is not made", n)
	}
	latest := latestBenchRuns(all)
	if len(latest) != 2 || latest[0].Failure == "" || latest[1].Arm != "code/6" || !latest[1].OK {
		t.Errorf("latest runs = %+v, want react's failure kept and code's remade run in place of its error", latest)
	}
}

func TestBenchRunsCutATornLastLineAndRefuseAnyOther(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.jsonl")
	whole := benchRecord{Model: "a", Task: "T1", Arm: "code/6", Run: 0, OK: true}
	for _, tail := range []string{`{"model":"a","ta`, `{"model":"a"}`, "x"} {
		benchWriteRuns(t, path, tail, whole)
		// Read without cutting, as a dry run reads: the file is as it was.
		before, _ := os.ReadFile(path)
		if runs, err := readBenchRuns(path, false); err != nil || len(runs) != 1 {
			t.Errorf("torn %q, not cut: %d runs, %v", tail, len(runs), err)
		}
		if after, _ := os.ReadFile(path); !slices.Equal(before, after) {
			t.Errorf("torn %q: a read that may not cut changed the file", tail)
		}
		runs, err := readBenchRuns(path, true)
		if err != nil || len(runs) != 1 {
			t.Errorf("torn %q: %d runs, %v", tail, len(runs), err)
		}
		// The torn line is cut from the file, so the next run appended
		// starts a line of its own.
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		line, _ := json.Marshal(whole)
		_, _ = f.Write(append(line, '\n'))
		_ = f.Close()
		if again, err := readBenchRuns(path, true); err != nil || len(again) != 2 {
			t.Errorf("torn %q, then a run appended: %d runs, %v", tail, len(again), err)
		}
	}
	benchWriteRuns(t, path, "", whole)
	if err := os.WriteFile(path, []byte("not json\n"+`{"model":"a"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readBenchRuns(path, true); err == nil {
		t.Error("a whole line that is not a run was read")
	}
}

func TestABenchSuiteIsKnownAndAnotherIsNoticed(t *testing.T) {
	if _, err := hex.DecodeString(benchSuite()); err != nil || len(benchSuite()) != 12 {
		t.Fatalf("suite = %q", benchSuite())
	}
	if _, other := benchOtherSuite([]benchRecord{{Suite: benchSuite()}}); other {
		t.Error("this suite's run was taken for another's")
	}
	if r, other := benchOtherSuite([]benchRecord{{Suite: benchSuite()}, {Suite: "0123456789ab", Run: 4}}); !other || r.Run != 4 {
		t.Error("another suite's run went unnoticed")
	}
}

func TestTheBenchPlanMakesWhatIsNotMadeRunByRun(t *testing.T) {
	cfg := benchConfig{models: []string{"a", "b"}, runs: 2}
	all := benchPlan(cfg, nil)
	if want := 2 * 2 * len(benchTasks()) * len(benchArms()); len(all) != want {
		t.Fatalf("%d runs planned, want %d", len(all), want)
	}
	if all[0].run != 0 || all[len(all)-1].run != 1 || all[len(all)/2].run != 1 {
		t.Errorf("not run by run: first %d, middle %d, last %d", all[0].run, all[len(all)/2].run, all[len(all)-1].run)
	}
	j := all[0]
	done := []benchRecord{
		{Model: j.model, Task: j.task.ID, Arm: j.arm.String(), Run: j.run, Failure: "max steps"},
		{Model: all[1].model, Task: all[1].task.ID, Arm: all[1].arm.String(), Run: all[1].run, Err: "502"},
	}
	left := benchPlan(cfg, done)
	if len(left) != len(all)-1 || left[0].arm != all[1].arm || left[0].task.ID != all[1].task.ID {
		t.Errorf("after a failure and an error: %d left, first %+v; want the failure kept and the error made again", len(left), left[0])
	}
	cfg.tasks = []string{"T6"}
	if n := len(benchPlan(cfg, nil)); n != 2*2*len(benchArms()) {
		t.Errorf("a trial of T6 plans %d runs", n)
	}
}
