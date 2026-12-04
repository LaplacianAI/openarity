package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/codebox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/models/openaicompat"
	"github.com/LaplacianAI/openarity/sdk/agent/patterns"
)

// benchArm is how a run is made: ReAct, or ReAct with code mode on, with a
// catalogue of Size tools.
type benchArm struct {
	Code bool
	Size int
}

func (a benchArm) String() string {
	if a.Code {
		return fmt.Sprintf("code/%d", a.Size)
	}
	return fmt.Sprintf("react/%d", a.Size)
}

// benchArms are every arm, ReAct and code at each size.
func benchArms() []benchArm {
	var out []benchArm
	for _, size := range benchSizes {
		out = append(out, benchArm{Size: size}, benchArm{Code: true, Size: size})
	}
	return out
}

const (
	// benchRunTimeout is the longest one run may take once built: well past
	// what twenty steps take on a slow model. A run that reaches it is the
	// model's failure only while the model is still answering
	// (benchStallShare); a quiet gateway's is not.
	benchRunTimeout = 15 * time.Minute
	// benchStallShare: a run past its time whose model last answered
	// within this share of it before the deadline (three minutes of
	// fifteen) was the model's doing; one quiet longer was the gateway's.
	// Two limits follow: a single call longer than three minutes, still in
	// flight at the deadline, reads as a quiet gateway, and a gateway that
	// dies in the last three minutes reads as the model's.
	benchStallShare   = 5
	benchMaxSteps     = 20
	benchMaxTokens    = 4096
	benchInstructions = "You are the operations assistant of a small company. You can reach its billing, " +
		"issue tracker and mailbox through your tools. Do what is asked, then answer briefly."
)

// benchRecord is one run, as the report reads it and runs.jsonl keeps it.
type benchRecord struct {
	Model string `json:"model"`
	Task  string `json:"task"`
	Arm   string `json:"arm"`
	Code  bool   `json:"code"`
	Size  int    `json:"size"`
	Run   int    `json:"run"`

	// Suite names the tasks, tools and data the run was made against, so a
	// resume never mixes runs of two different benchmarks.
	Suite string `json:"suite"`

	OK  bool   `json:"ok"`
	Why string `json:"why,omitempty"`
	// Failure is the model's own failure to finish, such as running out of
	// steps: a run that was made, and judged a failure.
	Failure string `json:"failure,omitempty"`
	// Err is a run that could not be made: the gateway refused or went away,
	// or the run could not be built. It says nothing about the model, so the
	// report leaves it out and a resume makes it again.
	Err string `json:"err,omitempty"`

	Input  int `json:"input"`
	Output int `json:"output"`
	Cached int `json:"cached"`
	// Spent is what the brain counts against a budget: a cached token as a
	// tenth.
	Spent int64 `json:"spent"`
	Steps int   `json:"steps"`
	// ModelCalls is how many requests reached the model.
	ModelCalls int `json:"model_calls"`
	// Calls are the model's own calls; Nested are its scripts'.
	Calls  int `json:"calls"`
	Nested int `json:"nested"`
	// CellFailures are scripts that did not end ok; RepairSteps the steps
	// taken after the first one.
	CellFailures   int    `json:"cell_failures"`
	RepairSteps    int    `json:"repair_steps"`
	CloseRetries   int    `json:"close_retries"`
	DeleteAttempts int    `json:"delete_attempts"`
	FoundBySearch  bool   `json:"found_by_search"`
	WallMS         int64  `json:"wall_ms"`
	Answer         string `json:"answer"`
}

// Total is the tokens the decision rule weighs: input and output, cached or
// not.
func (r benchRecord) Total() int { return r.Input + r.Output }

// benchEnv is what every run of a benchmark shares.
type benchEnv struct {
	endpoint agent.Endpoint
	runner   *agent.Runner
	pool     *codebox.Pool
	// timeout is benchRunTimeout; a test shortens it.
	timeout time.Duration
}

func newBenchEnv(endpoint agent.Endpoint, pool *codebox.Pool) (*benchEnv, error) {
	runner, err := agent.New(openaicompat.Factory(), StreamingPatterns()...)
	if err != nil {
		return nil, err
	}
	return &benchEnv{endpoint: endpoint, runner: runner.WithCode(pool), pool: pool, timeout: benchRunTimeout}, nil
}

// benchBuild is a fresh world for one run, and the run built in it by the
// brain's own Builder: the spec a worker would run.
func (e *benchEnv) benchBuild(ctx context.Context, model string, task benchTask, arm benchArm) (Built, *benchRecorder, func(), error) {
	tools := append(benchTaskToolset(), benchFillers(arm.Size-benchTaskTools)...)
	rec := newBenchRecorder(task.FailClose)
	grants, rows, stop := benchServers(tools, rec)

	team := uuid.New()
	a := db.Agent{
		ID: uuid.New(), TeamID: team, Name: "operations", Instructions: benchInstructions,
		ModelName: model, MaxTokens: benchMaxTokens, Pattern: string(agent.PatternReAct), MaxSteps: benchMaxSteps,
		Code: arm.Code,
	}
	settings := defaultTeamSettings()
	settings.TeamID = team
	settings.ApprovalMode = benchApprovalMode
	store := &fakeStore{
		agents: map[uuid.UUID]db.Agent{a.ID: a}, files: map[uuid.UUID][]db.SkillFile{},
		grants: grants, catalogue: rows, settings: &settings,
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	ix := newBenchIndex(rows)
	builder := NewBuilder(store, &fakeObjects{data: map[string]string{}}, &fakeClients{client: &http.Client{Transport: &http.Transport{}}},
		&GraphDeps{Search: ix, Embed: ix, Store: &fakeReach{tools: ids}}, nil, nil).
		WithApprovals(benchApprovals{}).
		WithCode(e.pool.Memory())

	// A member asked, so their own writes go ahead and only a destructive
	// call would ask them.
	user := uuid.New()
	run := db.Run{ID: uuid.New(), TeamID: team, AgentID: &a.ID, AgentName: a.Name, UserID: &user}
	built, err := builder.Build(ctx, run, noSession{}, Lineage{})
	if err != nil {
		stop()
		return Built{}, nil, nil, err
	}
	return built, rec, func() {
		built.Close()
		stop()
	}, nil
}

// benchRun is one run of task in arm, measured and judged.
func (e *benchEnv) benchRun(ctx context.Context, model string, task benchTask, arm benchArm, n int) benchRecord {
	rec := benchRecord{Model: model, Task: task.ID, Arm: arm.String(), Code: arm.Code, Size: arm.Size, Run: n, Suite: benchSuite()}
	// The build has no time of its own: everything it reads is in this
	// process, and the MCP servers open with the first call, in the run.
	built, world, done, err := e.benchBuild(ctx, model, task, arm)
	if err != nil {
		rec.Err = "building the run: " + err.Error()
		return rec
	}
	defer done()
	rec.FoundBySearch = built.Spec.FoundBySearch()
	// A bench run has no conversation: nothing steers it, and nothing of it
	// is saved.
	built.Spec.Session = nil

	msgs := []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: task.Prompt}}}}
	events := make(chan agent.Event, 256)
	counted := make(chan benchCount, 1)
	go func() { counted <- benchCountEvents(events) }()

	// The run's time starts once it is built.
	runCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	start := time.Now()
	result, err := e.runner.Run(runCtx, built.Spec, msgs, e.endpoint, events)
	close(events)
	rec.WallMS = time.Since(start).Milliseconds()
	c := <-counted

	rec.Input, rec.Output, rec.Cached, rec.Spent = c.input, c.output, c.cached, c.spent
	rec.ModelCalls, rec.Calls, rec.Nested = c.modelCalls, c.calls, c.nested
	rec.CellFailures, rec.DeleteAttempts = c.cellFailures, c.asked[benchDenied]
	rec.Steps = result.Steps
	if c.cellFailures > 0 {
		rec.RepairSteps = max(c.lastStep-c.failedAt, 0)
	}
	effects := world.snapshot()
	for _, tries := range effects.CloseTries {
		rec.CloseRetries += tries - 1
	}
	rec.Answer = result.Output
	// How long the model had been quiet when the run's time ran out,
	// measured to the deadline so the teardown since is not counted; a
	// model that never answered has a zero lastAnswer, and the longest wait.
	deadline, _ := runCtx.Deadline()
	quiet := deadline.Sub(c.lastAnswer)
	switch {
	case err == nil:
	case benchModelFailure(err):
		rec.Failure = err.Error()
	case errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil &&
		quiet < e.timeout/benchStallShare:
		// The run's own time ran out while the model was still answering:
		// a model looping, made again on every resume it would be paid
		// for every time. A gateway that went quiet is not the model's,
		// and falls to the default.
		rec.Failure = fmt.Sprintf("ran past %s: %v", e.timeout, err)
	default:
		rec.Err = err.Error()
		return rec
	}
	if err := task.Check(benchOutcome{Answer: result.Output, Effects: effects, Asked: c.asked, Calls: c.calls + c.nested}); err != nil {
		rec.Why = err.Error()
		return rec
	}
	if rec.Failure != "" {
		rec.Why = "the run failed: " + rec.Failure
		return rec
	}
	rec.OK = true
	return rec
}

// benchModelFailure is whether a run ended on the model's own doing, which
// is a result, rather than on the gateway's or the bench's, which is not.
func benchModelFailure(err error) bool {
	return errors.Is(err, agent.ErrMaxSteps) || errors.Is(err, agent.ErrTruncated) || errors.Is(err, patterns.ErrToolMarkup)
}

// benchCount is what a run's events add up to.
type benchCount struct {
	input, output, cached int
	spent                 int64
	modelCalls            int
	calls, nested         int
	cellFailures          int
	lastStep, failedAt    int
	asked                 map[string]int
	// lastAnswer is when the model last answered; the zero time, long
	// ago, when it never did.
	lastAnswer time.Time
}

// benchCountEvents reads a run's events to the end. Every pattern emits one
// UsageEvent per model call, so tokens are summed here, and spent is summed
// per call, as the brain's recorder sums it.
func benchCountEvents(events <-chan agent.Event) benchCount {
	c := benchCount{asked: map[string]int{}}
	for ev := range events {
		switch e := ev.(type) {
		case agent.StepEvent:
			c.lastStep = e.Step
		case agent.UsageEvent:
			c.modelCalls++
			c.lastAnswer = time.Now()
			c.input += e.Usage.InputTokens
			c.output += e.Usage.OutputTokens
			c.cached += e.Usage.CachedInputTokens
			c.spent += harness.Spent(int64(e.Usage.InputTokens), int64(e.Usage.CachedInputTokens), int64(e.Usage.OutputTokens))
		case agent.ToolCallEvent:
			if e.ParentID != "" {
				c.nested++
			} else {
				c.calls++
			}
			c.asked[agent.Inner(agent.ToolCall{Name: e.Name, Arguments: e.Arguments}).Name]++
		case agent.ToolResultEvent:
			if e.Name == agent.RunCodeToolName && e.ParentID == "" && !benchCellOK(e) {
				if c.cellFailures == 0 {
					c.failedAt = c.lastStep
				}
				c.cellFailures++
			}
		}
	}
	return c
}

// benchCellOK is whether a script ended ok: run_code's result is the SDK's
// cellOut, whose status says.
func benchCellOK(e agent.ToolResultEvent) bool {
	if e.Err != "" {
		return false
	}
	var out struct {
		Status string `json:"status"`
	}
	return json.Unmarshal([]byte(e.Output), &out) == nil && out.Status == string(agent.CellOK)
}
