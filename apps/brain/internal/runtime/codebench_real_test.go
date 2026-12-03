//go:build codebench

package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/codebox"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// benchRunTimeout is the longest one run may take before it is given up as
// not made: well past what twenty steps take on a slow model.
const benchRunTimeout = 15 * time.Minute

// TestCodeBench is the benchmark against a real model, run by hand with
// make bench-code; it spends real tokens. Every run is appended to
// runs.jsonl as it ends, so a benchmark stopped partway resumes where it
// was, making again only the runs that could not be made; report.md is
// written from the whole file at the end.
//
//	OPENARITY_LLM_BASE_URL  the gateway (required)
//	OPENARITY_LLM_API_KEY   its key
//	CODEBENCH_MODELS        models, comma separated; two at least
//	CODEBENCH_RUNS          runs of each task in each arm; 20
//	CODEBENCH_PARALLEL      runs at once; 4
//	CODEBENCH_TASKS         only these tasks, comma separated, for a trial
//	CODEBENCH_OUT           where runs.jsonl and report.md go (required)
//	CODEBENCH_DRY           set: say what would be run, and run nothing
func TestCodeBench(t *testing.T) {
	cfg, err := benchConfigFrom(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.out, "runs.jsonl")
	done, err := readBenchRuns(path)
	if err != nil {
		t.Fatal(err)
	}
	if r, other := benchOtherSuite(done); other {
		t.Fatalf("%s holds runs of another suite (%s, this is %s): the tasks, tools or data have changed since; "+
			"set bench_out= to a new folder", path, r.Suite, benchSuite())
	}
	jobs := benchPlan(cfg, done)
	t.Logf("suite %s: %d runs to make, %d already made, %d at a time; writing %s",
		benchSuite(), len(jobs), len(latestBenchRuns(done)), cfg.parallel, path)
	if cfg.dry {
		return
	}

	if err := os.MkdirAll(cfg.out, 0o750); err != nil {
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
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	var mu sync.Mutex
	made := 0
	queue := make(chan benchJob)
	var wg sync.WaitGroup
	for range cfg.parallel {
		wg.Go(func() {
			for j := range queue {
				ctx, cancel := context.WithTimeout(t.Context(), benchRunTimeout)
				r := env.benchRun(ctx, j.model, j.task, j.arm, j.run)
				cancel()
				line, err := json.Marshal(r)
				if err != nil {
					t.Errorf("a run that is not JSON: %v", err)
					continue
				}
				mu.Lock()
				_, werr := f.Write(append(line, '\n'))
				made++
				t.Logf("%d/%d %s %s %s run %d: ok %v, %d tokens %s%s", made, len(jobs), r.Model, r.Task, r.Arm, r.Run, r.OK, r.Total(), r.Failure, r.Err)
				mu.Unlock()
				if werr != nil {
					t.Errorf("writing %s: %v", path, werr)
				}
			}
		})
	}
	for _, j := range jobs {
		if t.Context().Err() != nil || t.Failed() {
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
	var report bytes.Buffer
	offer, err := writeBenchReport(&report, latestBenchRuns(all))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(cfg.out, "report.md")
	if err := os.WriteFile(out, report.Bytes(), 0o640); err != nil {
		t.Fatal(err)
	}
	t.Logf("report written to %s; code mode worth offering: %v", out, offer)
}
