package runtime

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type benchConfig struct {
	baseURL, apiKey string
	models, tasks   []string
	runs, parallel  int
	out             string
}

func benchConfigFrom(getenv func(string) string) (benchConfig, error) {
	c := benchConfig{
		baseURL: getenv("OPENARITY_LLM_BASE_URL"), apiKey: getenv("OPENARITY_LLM_API_KEY"),
		models: benchList(getenv("CODEBENCH_MODELS")), tasks: benchList(getenv("CODEBENCH_TASKS")),
		runs: 20, parallel: 4, out: getenv("CODEBENCH_OUT"),
	}
	for name, into := range map[string]*int{"CODEBENCH_RUNS": &c.runs, "CODEBENCH_PARALLEL": &c.parallel} {
		if v := getenv(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return c, fmt.Errorf("%s must be a whole number above 0, and is %q", name, v)
			}
			*into = n
		}
	}
	switch {
	case c.baseURL == "":
		return c, errors.New("OPENARITY_LLM_BASE_URL is not set: the benchmark needs a real gateway (its stub test runs in make check)")
	case c.out == "":
		return c, errors.New("CODEBENCH_OUT is not set: where runs.jsonl and report.md go")
	case len(c.models) == 0:
		return c, errors.New("CODEBENCH_MODELS is not set: the models to run, comma separated")
	case len(c.models) < 2 && len(c.tasks) == 0:
		return c, errors.New("the benchmark needs two models at least; set CODEBENCH_TASKS for a trial with one")
	}
	for _, id := range c.tasks {
		if !slices.ContainsFunc(benchTasks(), func(t benchTask) bool { return t.ID == id }) {
			return c, fmt.Errorf("CODEBENCH_TASKS names %q, which is no task", id)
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

// readBenchRuns reads runs.jsonl; a file not there yet holds no runs.
func readBenchRuns(path string) ([]benchRecord, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []benchRecord
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for s.Scan() {
		var r benchRecord
		if err := json.Unmarshal(s.Bytes(), &r); err != nil {
			return nil, fmt.Errorf("%s: a line is not a run: %w", path, err)
		}
		out = append(out, r)
	}
	return out, s.Err()
}

// latestBenchRuns keeps the last record of each run: a run that failed to
// run and was made again counts once, as the run that was made.
func latestBenchRuns(all []benchRecord) []benchRecord {
	last := map[string]int{}
	for i, r := range all {
		last[benchRunKey(r.Model, r.Task, r.Arm, r.Run)] = i
	}
	var out []benchRecord
	for i, r := range all {
		if last[benchRunKey(r.Model, r.Task, r.Arm, r.Run)] == i {
			out = append(out, r)
		}
	}
	return out
}

func benchEnvOf(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestTheBenchConfigRefusesWhatCannotBeRun(t *testing.T) {
	ok := map[string]string{
		"OPENARITY_LLM_BASE_URL": "http://gateway", "CODEBENCH_MODELS": "a, b", "CODEBENCH_OUT": "/tmp/x",
	}
	c, err := benchConfigFrom(benchEnvOf(ok))
	if err != nil || !slices.Equal(c.models, []string{"a", "b"}) || c.runs != 20 || c.parallel != 4 {
		t.Fatalf("a whole config: %+v, %v", c, err)
	}
	for name, change := range map[string]map[string]string{
		"no gateway":           {"OPENARITY_LLM_BASE_URL": ""},
		"nowhere to write":     {"CODEBENCH_OUT": ""},
		"no models":            {"CODEBENCH_MODELS": " , "},
		"one model, all tasks": {"CODEBENCH_MODELS": "a"},
		"no such task":         {"CODEBENCH_TASKS": "T9"},
		"runs not a number":    {"CODEBENCH_RUNS": "twenty"},
		"no runs":              {"CODEBENCH_RUNS": "0"},
		"parallel below one":   {"CODEBENCH_PARALLEL": "-1"},
	} {
		vars := map[string]string{}
		for k, v := range ok {
			vars[k] = v
		}
		for k, v := range change {
			vars[k] = v
		}
		if _, err := benchConfigFrom(benchEnvOf(vars)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	vars := map[string]string{"CODEBENCH_MODELS": "a", "CODEBENCH_TASKS": "T1,T6", "CODEBENCH_RUNS": "3"}
	for k, v := range ok {
		if _, set := vars[k]; !set {
			vars[k] = v
		}
	}
	if c, err := benchConfigFrom(benchEnvOf(vars)); err != nil || c.runs != 3 || !slices.Equal(c.tasks, []string{"T1", "T6"}) {
		t.Errorf("a trial with one model: %+v, %v", c, err)
	}
}

func TestBenchRunsResumeFromTheirFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.jsonl")
	if runs, err := readBenchRuns(path); err != nil || runs != nil {
		t.Fatalf("no file yet: %v, %v", runs, err)
	}
	var lines []string
	for _, r := range []benchRecord{
		{Model: "a", Task: "T1", Arm: "code/6", Run: 0, Err: "gateway 502"},
		{Model: "a", Task: "T1", Arm: "react/6", Run: 0, OK: true},
		{Model: "a", Task: "T1", Arm: "code/6", Run: 0, OK: true},
	} {
		b, _ := json.Marshal(r)
		lines = append(lines, string(b))
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := readBenchRuns(path)
	if err != nil || len(all) != 3 {
		t.Fatalf("read %d runs, %v", len(all), err)
	}
	latest := latestBenchRuns(all)
	if len(latest) != 2 || latest[1].Arm != "code/6" || !latest[1].OK {
		t.Errorf("latest runs = %+v, want the remade code run in place of the failed one", latest)
	}

	if err := os.WriteFile(path, []byte("not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readBenchRuns(path); err == nil {
		t.Error("a line that is not a run was read")
	}
}
