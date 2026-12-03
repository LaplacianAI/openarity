//go:build codebench

package runtime

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/codebox"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// TestCodeBench is the benchmark against a real model, run by hand with
// make bench-code; it spends real tokens. Every run is appended to
// runs.jsonl as it ends, so a benchmark stopped partway resumes where it
// was, rerunning only runs that failed to run; report.md is written from
// the whole file at the end.
//
//	OPENARITY_LLM_BASE_URL  the gateway (required)
//	OPENARITY_LLM_API_KEY   its key
//	CODEBENCH_MODELS        models, comma separated; two at least
//	CODEBENCH_RUNS          runs of each task in each arm; 20
//	CODEBENCH_PARALLEL      runs at once; 4
//	CODEBENCH_TASKS         only these tasks, comma separated, for a trial
//	CODEBENCH_OUT           where runs.jsonl and report.md go (required)
func TestCodeBench(t *testing.T) {
	cfg, err := benchConfigFrom(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfg.out, 0o750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.out, "runs.jsonl")
	done, err := readBenchRuns(path)
	if err != nil {
		t.Fatal(err)
	}

	pool, err := codebox.New(codebox.Config{Path: os.Args[0], Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("the code sandbox: %v", err)
	}
	defer func() { _ = pool.Close() }()
	env, err := newBenchEnv(agent.Endpoint{BaseURL: cfg.baseURL, APIKey: cfg.apiKey}, pool)
	if err != nil {
		t.Fatal(err)
	}

	type job struct {
		model string
		task  benchTask
		arm   benchArm
		run   int
	}
	finished := map[string]bool{}
	for _, r := range done {
		if r.Err == "" {
			finished[benchRunKey(r.Model, r.Task, r.Arm, r.Run)] = true
		}
	}
	// Run by run, so a benchmark stopped early has every cell alike.
	var jobs []job
	for run := range cfg.runs {
		for _, model := range cfg.models {
			for _, task := range benchTasks() {
				if len(cfg.tasks) > 0 && !slices.Contains(cfg.tasks, task.ID) {
					continue
				}
				for _, arm := range benchArms() {
					if !finished[benchRunKey(model, task.ID, arm.String(), run)] {
						jobs = append(jobs, job{model, task, arm, run})
					}
				}
			}
		}
	}
	t.Logf("%d runs to make, %d already made; writing %s", len(jobs), len(finished), path)

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	var mu sync.Mutex
	made := 0
	queue := make(chan job)
	var wg sync.WaitGroup
	for range cfg.parallel {
		wg.Go(func() {
			for j := range queue {
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
				r := env.benchRun(ctx, j.model, j.task, j.arm, j.run)
				cancel()
				line, _ := json.Marshal(r)
				mu.Lock()
				_, werr := f.Write(append(line, '\n'))
				made++
				t.Logf("%d/%d %s %s %s run %d: ok %v, %d tokens %s", made, len(jobs), r.Model, r.Task, r.Arm, r.Run, r.OK, r.Total(), r.Err)
				mu.Unlock()
				if werr != nil {
					t.Errorf("writing %s: %v", path, werr)
				}
			}
		})
	}
	for _, j := range jobs {
		if t.Context().Err() != nil {
			break
		}
		queue <- j
	}
	close(queue)
	wg.Wait()

	all, err := readBenchRuns(path)
	if err != nil {
		t.Fatal(err)
	}
	report, err := os.Create(filepath.Join(cfg.out, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = report.Close() }()
	offer := writeBenchReport(report, latestBenchRuns(all))
	t.Logf("report written to %s; code mode worth offering: %v", report.Name(), offer)
}
