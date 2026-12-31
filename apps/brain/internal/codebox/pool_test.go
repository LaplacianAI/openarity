package codebox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/patterns"
)

// TestMain makes the test binary a child when it is started as one, as the
// brain's main does.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == Role {
		os.Exit(Main(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func newPool(t *testing.T, c Config) *Pool {
	t.Helper()
	c.Path = os.Args[0]
	c.Logger = discardLogger()
	if c.Children == 0 {
		c.Children = 1
	}
	p, err := New(c)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

// hostFunc is a CodeHost from a function.
type hostFunc func(ctx context.Context, name string, args json.RawMessage) (string, error)

func (f hostFunc) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	return f(ctx, name, args)
}

var echo = hostFunc(func(_ context.Context, name string, args json.RawMessage) (string, error) {
	if name == "fail" {
		return "", errors.New("no such repo")
	}
	return string(args), nil
})

func cell(src string, compute time.Duration) agent.Cell {
	return agent.Cell{ID: "call_0", Source: src, Prelude: testPrelude, Start: time.UnixMilli(1795800000000), Seed: 1, Compute: compute}
}

// discardLogger is a logger that writes nowhere.
func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// childOf is the pool's first child, as it is now.
func childOf(p *Pool) *child {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.slots[0].k
}

// waitForFile is the file's text once it says enough, or what it says after
// ten seconds.
func waitForFile(path string, enough func(string) bool) string {
	var text string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		b, _ := os.ReadFile(path)
		if text = string(b); enough(text) {
			break
		}
	}
	return text
}

func pidOf(p *Pool) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.slots[0].k.cmd.Process.Pid
}

// Many cells at once in one child each get their own calls' results back.
func TestCellsInOneChildGetTheirOwnResults(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			res, err := p.Run(t.Context(), cell(fmt.Sprintf(`let s = 0; for (let j = 0; j < 5; j++) s += (await tools.echo({n: %d})).n; return s`, i), time.Second), echo)
			if err != nil || res.Status != agent.CellOK || string(res.Value) != fmt.Sprint(5*i) {
				t.Errorf("cell %d: %+v, %v", i, res, err)
			}
		})
	}
	wg.Wait()
}

func TestABusyLoopEndsAndTheChildLives(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	pid := pidOf(p)
	res, err := p.Run(t.Context(), cell(`while (true) {}`, 200*time.Millisecond), echo)
	if err != nil || res.Status != agent.CellTimeout {
		t.Fatalf("got %+v, %v", res, err)
	}
	if res, _ := p.Run(t.Context(), cell(`return 1`, time.Second), echo); res.Status != agent.CellOK || pidOf(p) != pid {
		t.Errorf("the next cell = %+v, the child %d then %d", res, pid, pidOf(p))
	}
}

// A regular expression the interrupt cannot reach has its child killed:
// the script is timed out, its neighbour told it did nothing wrong, and
// the next cell gets a new child.
func TestARunawayRegexKillsItsChildAlone(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	pid := pidOf(p)
	neighbour := make(chan agent.CellResult, 1)
	started := make(chan struct{})
	go func() {
		res, _ := p.Run(t.Context(), cell(`await tools.echo({}); while (true) {}`, 30*time.Second), hostFunc(func(context.Context, string, json.RawMessage) (string, error) {
			close(started)
			return "{}", nil
		}))
		neighbour <- res
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the neighbour never made its call")
	}
	began := time.Now()
	res, err := p.Run(t.Context(), cell(`/(a+)+$/.test("a".repeat(40) + "b")`, 200*time.Millisecond), echo)
	if err != nil || res.Status != agent.CellTimeout || !strings.Contains(res.Error.Message, "past its compute and was stopped") {
		t.Fatalf("got %+v, %v", res, err)
	}
	if took := time.Since(began); took > hardGrace+10*time.Second { // the pid check below proves the kill
		t.Errorf("killed after %s", took)
	}
	if n := <-neighbour; n.Status != agent.CellError || n.Error.Name != sandboxErrorName || !strings.Contains(n.Error.Message, "did nothing wrong") {
		t.Errorf("the neighbour = %+v", n.Error)
	}
	if res, _ := p.Run(t.Context(), cell(`return 2`, time.Second), echo); res.Status != agent.CellOK || pidOf(p) == pid {
		t.Errorf("the next cell = %+v in child %d (was %d)", res, pidOf(p), pid)
	}
}

func TestAScriptPastItsMemoryEndsWithItsChild(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{Memory: 256 << 20})
	res, err := p.Run(t.Context(), cell(`let a = []; for (;;) a.push({i: a.length, s: "x" + a.length})`, 60*time.Second), echo)
	if err != nil || res.Status != agent.CellLimit || !strings.Contains(res.Error.Message, "256 MiB") {
		t.Fatalf("got %s %+v, %v", res.Status, res.Error, err)
	}
	if res, _ := p.Run(t.Context(), cell(`return 3`, time.Second), echo); res.Status != agent.CellOK {
		t.Errorf("the next cell = %+v", res)
	}
}

// A run that ends mid-script stops the script, and the child goes on.
func TestACancelledRunStopsItsScript(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	pid := pidOf(p)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	res, err := p.Run(ctx, cell(`while (true) {}`, 30*time.Second), echo)
	if !errors.Is(err, context.DeadlineExceeded) || res.Status != agent.CellTimeout {
		t.Fatalf("got %+v, %v", res, err)
	}
	if res, _ := p.Run(t.Context(), cell(`return 4`, time.Second), echo); res.Status != agent.CellOK || pidOf(p) != pid {
		t.Errorf("the next cell = %+v, the child %d then %d", res, pid, pidOf(p))
	}
}

// A script that ignores its stop has its child killed after the grace.
func TestAScriptThatWillNotStopHasItsChildKilled(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	pid := pidOf(p)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	res, err := p.Run(ctx, cell(`/(a+)+$/.test("a".repeat(40) + "b")`, 30*time.Second), echo)
	if !errors.Is(err, context.DeadlineExceeded) || res.Status != agent.CellTimeout {
		t.Fatalf("got %+v, %v", res, err)
	}
	if res, _ := p.Run(t.Context(), cell(`return 5`, time.Second), echo); res.Status != agent.CellOK || pidOf(p) == pid {
		t.Errorf("the next cell = %+v", res)
	}
}

// A slow tool does not count against the script's compute, here or in the
// brain's hard stop.
func TestASlowToolIsNotTheScriptsTime(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	// Each call takes longer than the script's compute and the brain's
	// grace together; the script's own time is a fraction of either.
	slow := hostFunc(func(context.Context, string, json.RawMessage) (string, error) {
		time.Sleep(time.Second + hardGrace)
		return "{}", nil
	})
	src := `for (let i = 0; i < 2; i++) await tools.slow({}); return "ok"`
	if res, err := p.Run(t.Context(), cell(src, time.Second), slow); err != nil || res.Status != agent.CellOK {
		t.Errorf("got %+v, %v", res, err)
	}
}

// A child with no room makes the next cell wait, and its run can give up.
func TestACellWaitsForRoom(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{CellsPerChild: 1})
	held, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		_, err := p.Run(t.Context(), cell(`await tools.slow({})`, time.Second), hostFunc(func(context.Context, string, json.RawMessage) (string, error) {
			close(held)
			<-release
			return "{}", nil
		}))
		first <- err
	}()
	select {
	case <-held:
	case err := <-first:
		t.Fatalf("the first cell ended before its call: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the first cell never called")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := p.Run(ctx, cell(`return 1`, time.Second), echo); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a cell with no room = %v", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Errorf("the first cell: %v", err)
	}
	if res, err := p.Run(t.Context(), cell(`return 1`, time.Second), echo); err != nil || res.Status != agent.CellOK {
		t.Errorf("once there was room = %+v, %v", res, err)
	}
}

func TestAChildHasOnlyItsZoneInItsEnvironment(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	p.mu.Lock()
	env := p.slots[0].k.cmd.Env
	p.mu.Unlock()
	if !slices.Equal(env, []string{"TZ=UTC"}) {
		t.Errorf("the child's environment = %#v, want only its zone", env)
	}
}

func TestAClosedPoolRunsNothing(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	_ = p.Close()
	if _, err := p.Run(t.Context(), cell(`return 1`, time.Second), echo); !errors.Is(err, ErrClosed) {
		t.Errorf("err = %v", err)
	}
}

func TestAChildThatCannotStartIsRefused(t *testing.T) {
	t.Parallel()

	_, err := New(Config{Path: "/nonexistent/brain", Children: 1, Logger: discardLogger()})
	if err == nil || !strings.Contains(err.Error(), "could not start") {
		t.Errorf("err = %v", err)
	}
}

// How a child ended is what its cells are told, and memory is told apart.
func TestHowAChildDiedIsTold(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, script, why string
		memory            bool
		status            agent.CellStatus
	}{
		{"its watch", "exit 3", "stopped itself", true, agent.CellLimit},
		{"the kernel", "kill -KILL $$", "was killed by the system", true, agent.CellLimit},
		{"a signal", "kill -TERM $$", "signal terminated", false, agent.CellError},
		{"an exit", "echo it broke >&2; echo goroutine 1 >&2; exit 5", "exit 5: it broke", false, agent.CellError},
		{"the rlimit", "echo 'fatal error: runtime: cannot allocate memory' >&2; exit 2", "was refused memory", true, agent.CellLimit},
		{"its heap", "echo 'fatal error: runtime: out of memory' >&2; exit 2", "was refused memory", true, agent.CellLimit},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.CommandContext(t.Context(), "sh", "-c", c.script)
			var stderr tailBuffer
			cmd.Stderr = &stderr
			_ = cmd.Run()
			why, memory := deathOf(cmd.ProcessState, stderr.String())
			if !strings.HasPrefix(why, c.why) || memory != c.memory {
				t.Errorf("%q, memory %v", why, memory)
			}
			k := &child{why: why, ofMemory: memory, memory: 256 << 20}
			if got := k.death(false); got.Status != c.status || (memory && !strings.Contains(got.Error.Message, "256 MiB")) {
				t.Errorf("a cell is told %s %+v", got.Status, got.Error)
			}
		})
	}
	k := &child{why: "killed", ofMemory: true, killedBy: "a script beside it ran past its compute"}
	if got := k.death(false); got.Error.Name != sandboxErrorName {
		t.Errorf("a neighbour of a runaway is told %+v", got.Error)
	}
	if got := k.death(true); got.Status != agent.CellTimeout {
		t.Errorf("the runaway itself is told %+v", got)
	}
}

func TestTheChildsLastWordsAreKept(t *testing.T) {
	t.Parallel()

	var b tailBuffer
	_, _ = b.Write([]byte("fatal error: out of memory\n"))
	_, _ = b.Write([]byte(strings.Repeat("a", 10<<10)))
	_, _ = b.Write([]byte("the end"))
	if s := b.String(); len(s) != stderrHead+stderrTail || !strings.HasPrefix(s, "fatal error") || !strings.HasSuffix(s, "the end") {
		t.Errorf("%d bytes kept", len(s))
	}
	if firstLine("  boom\nmore") != "boom" || len(firstLine(strings.Repeat("x", 300))) != 200 {
		t.Error("firstLine keeps the first line, clipped")
	}
}

// A child that dies as it starts refuses the pool, with what it said.
func TestAChildThatDiesAtStartIsRefused(t *testing.T) {
	t.Parallel()

	_, err := New(Config{Path: "/usr/bin/false", Children: 1, Logger: discardLogger()})
	if err == nil || !strings.Contains(err.Error(), "stopped as it started") {
		t.Errorf("err = %v", err)
	}
}

// A script cannot flood the wire: a name past its limit is refused in the
// child, and a result too large to send is that cell's error alone.
func TestAScriptCannotFloodTheWire(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	pid := pidOf(p)
	res, err := p.Run(t.Context(), cell(`try { __call("x".repeat(9 << 20), {}) } catch (e) {}; return __call("x".repeat(300), {}).error`, 30*time.Second), echo)
	if err != nil || !strings.Contains(string(res.Value), "a name is 256 at most") {
		t.Errorf("a long name = %+v, %v", res, err)
	}
	flood := hostFunc(func(context.Context, string, json.RawMessage) (string, error) {
		return strings.Repeat("\x00", 2<<20), nil // 12 MiB once escaped
	})
	res, err = p.Run(t.Context(), cell(`try { await tools.echo({}) } catch (e) { return e.message }`, 30*time.Second), flood)
	if err != nil || !strings.Contains(string(res.Value), "too large to send to the script") {
		t.Errorf("a flood of a result = %+v, %v", res, err)
	}
	if pidOf(p) != pid {
		t.Error("the child was lost to a script's flood")
	}
}

// One cell's globals are not the next one's, though they share a child.
func TestCellsShareNothing(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	if _, err := p.Run(t.Context(), cell(`globalThis.secret = "a"; Object.prototype.leak = 1; return 1`, time.Second), echo); err != nil {
		t.Fatal(err)
	}
	res, err := p.Run(t.Context(), cell(`return [typeof secret, ({}).leak === undefined]`, time.Second), echo)
	if err != nil || string(res.Value) != `["undefined",true]` {
		t.Errorf("the next cell saw %s, %v", res.Value, err)
	}
}

// A run that ends while its script waits on a call stops the script.
func TestACancelMidCallStopsTheScript(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	ctx, cancel := context.WithCancel(t.Context())
	blocked := hostFunc(func(ctx context.Context, _ string, _ json.RawMessage) (string, error) {
		cancel()
		<-ctx.Done()
		return "", ctx.Err()
	})
	res, err := p.Run(ctx, cell(`await tools.echo({}); while (true) {}`, 30*time.Second), blocked)
	if !errors.Is(err, context.Canceled) || res.Status != agent.CellTimeout {
		t.Errorf("got %+v, %v", res, err)
	}
}

// A child killed from outside the brain is told as memory: the kernel's
// OOM killer takes a child first.
func TestAKillFromOutsideIsToldAsMemory(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	var once sync.Once
	killer := hostFunc(func(context.Context, string, json.RawMessage) (string, error) {
		once.Do(func() { _ = syscall.Kill(pidOf(p), syscall.SIGKILL) })
		return "{}", nil
	})
	res, err := p.Run(t.Context(), cell(`await tools.echo({}); while (true) {}`, 30*time.Second), killer)
	if err != nil || res.Status != agent.CellLimit || !strings.Contains(res.Error.Message, "killed by the system") {
		t.Errorf("got %s %+v, %v", res.Status, res.Error, err)
	}
}

// A child that will not start again is said so, not waited on forever, and
// no start is tried twice at once.
func TestAChildThatWillNotRestartIsSaidSo(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	p.mu.Lock()
	p.c.Path = "/nonexistent/brain"
	k := p.slots[0].k
	p.mu.Unlock()
	k.kill("")
	<-k.exited
	_, err := p.Run(t.Context(), cell(`return 1`, time.Second), echo)
	if err == nil || !strings.Contains(err.Error(), "could not start") {
		t.Errorf("err = %v", err)
	}
}

func TestACellAskingTooMuchIsRefused(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	if _, err := p.Run(t.Context(), cell(`return 1`, 0), echo); err == nil {
		t.Error("a cell with no compute ran")
	}
	c := cell(`return 1`, time.Second)
	c.Memory = p.Memory() + 1
	if _, err := p.Run(t.Context(), c, echo); err == nil || !strings.Contains(err.Error(), "a child holds 256 MiB") {
		t.Errorf("a cell asking for more memory = %v", err)
	}
}

// fakeChild is a child written in shell, to say what a real one never would.
//
// The script is written beside it and copied into place by cp. A file this
// process writes is open for writing for a moment, and a parallel test that
// forks then hands that descriptor to its child until the child execs; run
// meanwhile, the script fails with "text file busy" (golang/go#22315). Only
// cp ever opens the copy for writing, and cp has exited before it is run.
func fakeChild(t *testing.T, script string) *Pool {
	t.Helper()
	dir := t.TempDir()
	src, path := dir+"/script", dir+"/child"
	if err := os.WriteFile(src, []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "cp", src, path).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v: %s", err, out)
	}
	p, err := New(Config{Path: path, Children: 1, Logger: discardLogger()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

// A cell whose done came just before its child ended has its done: twice
// ready is once, and the end of the process is not the cell's.
func TestADoneBeforeTheChildEndsIsTheCellsEnd(t *testing.T) {
	t.Parallel()

	for range 20 {
		p := fakeChild(t, `echo '{"k":"ready"}'; echo '{"k":"ready"}'; read line; echo '{"k":"done","i":1,"st":"ok","v":7}'; exit 0`)
		res, err := p.Run(t.Context(), cell(`return 7`, time.Second), echo)
		if err != nil || res.Status != agent.CellOK || string(res.Value) != "7" {
			t.Fatalf("got %s %+v, %v", res.Status, res.Error, err)
		}
	}
}

// A child that writes what is not a message has broken the wire: it goes,
// and its cells are told so, not that it ran out of memory.
func TestAChildThatBreaksTheWireIsDropped(t *testing.T) {
	t.Parallel()

	// The sleep left in the background holds the child's pipes: the brain
	// does not wait on it.
	p := fakeChild(t, `echo '{"k":"ready"}'; read line; sleep 30 & echo 'not a message'; exec sleep 30`)
	began := time.Now()
	res, err := p.Run(t.Context(), cell(`return 1`, time.Second), echo)
	if err != nil || res.Error == nil || res.Error.Name != sandboxErrorName || !strings.Contains(res.Error.Message, wireReason) {
		t.Errorf("got %s %+v, %v", res.Status, res.Error, err)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("the brain waited %s on what the child left behind", took)
	}
}

// turns is a model that answers with the next turn each time it is asked.
type turns struct {
	mu   sync.Mutex
	next []agent.Message
	seen []agent.Request
}

func (m *turns) Complete(_ context.Context, req agent.Request) (agent.Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seen = append(m.seen, req)
	if len(m.next) == 0 {
		return agent.Response{}, errors.New("no more turns")
	}
	t := m.next[0]
	m.next = m.next[1:]
	return agent.Response{Message: t, Finish: agent.FinishStop}, nil
}

func (m *turns) Stream(context.Context, agent.Request) (agent.Stream, error) {
	return nil, errors.New("this model does not stream")
}

func script(id, source string) agent.Message {
	args, _ := json.Marshal(map[string]string{"source": source})
	return agent.Message{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{{ID: id, Name: agent.RunCodeToolName, Arguments: args}}}
}

// runScripts runs scripts through a runner with code mode on and the pool,
// then ends; it returns each run_code result the model read and the events.
func runScripts(t *testing.T, tools []agent.Tool, sources ...string) ([]map[string]any, []agent.Event) {
	t.Helper()
	p := newPool(t, Config{})
	model := &turns{}
	for i, s := range sources {
		model.next = append(model.next, script("call_"+string(rune('a'+i)), s))
	}
	model.next = append(model.next, agent.Message{Role: agent.RoleAssistant, Content: []agent.Content{{Type: agent.ContentText, Text: "done"}}})
	r, err := agent.New(func(agent.Endpoint) (agent.ModelClient, error) { return model, nil }, patterns.ReAct())
	if err != nil {
		t.Fatal(err)
	}
	limits := agent.CodeLimits{
		Wall: 30 * time.Second, Compute: 5 * time.Second, Memory: p.Memory(),
		Source: 32 << 10, Output: 16 << 10, Bridge: 1 << 20, CallsPerCell: 50, CallsPerRun: 500,
	}
	spec := agent.Spec{Model: agent.ModelRef{Name: "m"}, Pattern: agent.PatternReAct, MaxSteps: 10, Tools: tools, Code: &agent.CodeMode{Limits: limits}}
	events := make(chan agent.Event, 1024)
	msgs := []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: "go"}}}}
	res, err := r.WithCode(p).Run(t.Context(), spec, msgs, agent.Endpoint{BaseURL: "http://model"}, events)
	close(events)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var out []map[string]any
	for _, m := range res.Messages {
		if m.Role == agent.RoleTool {
			var v map[string]any
			if err := json.Unmarshal([]byte(m.Text()), &v); err != nil {
				t.Fatalf("a run_code result is not JSON: %q", m.Text())
			}
			out = append(out, v)
		}
	}
	var evs []agent.Event
	for e := range events {
		evs = append(evs, e)
	}
	return out, evs
}

func TestARunCallsItsToolsFromAScript(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var sent []string
	tools := []agent.Tool{
		{
			Name: "issues", Description: "Lists a repo's open issues.", Schema: json.RawMessage(`{"type":"object","properties":{"repo":{"type":"string"}}}`),
			Invoke: func(context.Context, json.RawMessage) (string, error) {
				return `[{"n":1,"title":"crash"},{"n":2,"title":"typo"},{"n":3,"title":"crash again"}]`, nil
			},
		},
		{
			Name: "label", Description: "Labels an issue.", Schema: json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}}}`),
			Invoke: func(_ context.Context, args json.RawMessage) (string, error) {
				mu.Lock()
				defer mu.Unlock()
				sent = append(sent, string(args))
				return "ok", nil
			},
		},
	}
	results, events := runScripts(t, tools, `
const open = await tools.issues({repo: "a/b"});
const crashes = open.filter(i => i.title.includes("crash"));
for (const i of crashes) await tools.label({n: i.n, label: "bug"});
console.log("labelled", crashes.length);
return crashes.map(i => i.n);`)

	value, _ := results[0]["value"].([]any)
	if len(results) != 1 || results[0]["status"] != "ok" || !slices.Equal(value, []any{1.0, 3.0}) || results[0]["logs"] != "labelled 2\n" {
		t.Fatalf("the cell = %v", results)
	}
	if !slices.Equal(sent, []string{`{"n":1,"label":"bug"}`, `{"n":3,"label":"bug"}`}) {
		t.Errorf("labels sent = %v", sent)
	}
	var nested []string
	for _, e := range events {
		if c, ok := e.(agent.ToolCallEvent); ok && c.ParentID == "call_a" {
			nested = append(nested, c.ID+" "+c.Name)
		}
	}
	if !slices.Equal(nested, []string{"call_a#1 issues", "call_a#2 label", "call_a#3 label"}) {
		t.Errorf("nested calls = %v", nested)
	}
}

// What a script sees is JavaScript's own and the SDK's guest API, nothing
// of the brain's.
func TestAScriptSeesOnlyTheBridge(t *testing.T) {
	t.Parallel()

	results, _ := runScripts(t, nil, `return Object.getOwnPropertyNames(globalThis).sort()`)
	got, _ := results[0]["value"].([]any)
	var names []string
	for _, n := range got {
		s, _ := n.(string)
		names = append(names, s)
	}
	ours := []string{"__call", "console", "print"}
	builtins := strings.Split("AggregateError,Array,ArrayBuffer,BigInt,BigInt64Array,BigUint64Array,Boolean,DataView,Date,Error,EvalError,Float16Array,Float32Array,Float64Array,Function,GoError,Infinity,Int16Array,Int32Array,Int8Array,Iterator,JSON,Map,Math,NaN,Number,Object,Promise,Proxy,RangeError,ReferenceError,Reflect,RegExp,Set,String,Symbol,SyntaxError,TypeError,URIError,Uint16Array,Uint32Array,Uint8Array,Uint8ClampedArray,WeakMap,WeakSet,decodeURI,decodeURIComponent,encodeURI,encodeURIComponent,escape,eval,globalThis,isFinite,isNaN,parseFloat,parseInt,undefined,unescape", ",")
	want := append(slices.Clone(builtins), ours...)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("globalThis has %v\nwant %v", names, want)
	}
}

// A done that came just before its child went is the cell's end, not the
// child's death.
func TestADoneReadBeforeTheExitWins(t *testing.T) {
	t.Parallel()

	inbox := make(chan message, inboxSize)
	inbox <- message{Kind: kindDone, Status: agent.CellOK, Value: json.RawMessage("7")}
	k := &child{why: "exit 0: ", exited: make(chan struct{})}
	if got := k.ended(inbox, false); got.Status != agent.CellOK || string(got.Value) != "7" {
		t.Errorf("got %+v", got)
	}
	if got := k.ended(inbox, false); got.Status != agent.CellError {
		t.Errorf("with no done, got %+v", got)
	}
}

// A child that sends a cell more than it can have unread has broken the
// wire, and goes.
func TestAChildThatFloodsACellIsDropped(t *testing.T) {
	t.Parallel()

	call := `{"k":"call","i":1,"t":"echo","a":{}}`
	p := fakeChild(t, `echo '{"k":"ready"}'; read line; for i in 1 2 3 4 5 6; do echo '`+call+`'; done; exec sleep 30`)
	k := childOf(p)
	slow := hostFunc(func(ctx context.Context, _ string, _ json.RawMessage) (string, error) {
		select { // held until the reader meets the full inbox and kills the child
		case <-k.exited:
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
		}
		return "{}", nil
	})
	res, err := p.Run(t.Context(), cell(`return 1`, 30*time.Second), slow)
	if err != nil || res.Error == nil || !strings.Contains(res.Error.Message, wireReason) {
		t.Errorf("got %s %+v, %v", res.Status, res.Error, err)
	}
}

// A child that stops reading is killed once a write to it stalls, rather
// than holding the cell forever.
func TestAChildThatStopsReadingIsKilled(t *testing.T) {
	t.Parallel()

	p := fakeChild(t, `echo '{"k":"ready"}'; exec sleep 60`)
	began := time.Now()
	res, err := p.Run(t.Context(), cell(strings.Repeat("// fill the pipe\n", 1<<16), 30*time.Second), echo)
	if err != nil || res.Error == nil || !strings.Contains(res.Error.Message, "stopped reading") {
		t.Errorf("got %s %+v, %v", res.Status, res.Error, err)
	}
	if took := time.Since(began); took > writeWithin+5*time.Second {
		t.Errorf("held %s", took)
	}
}

// Once the run is over, a call's result is not sent: the stop is.
func TestACancelledRunSendsTheStopNotTheResult(t *testing.T) {
	t.Parallel()

	got := t.TempDir() + "/got"
	p := fakeChild(t, `echo '{"k":"ready"}'; read line; echo '{"k":"call","i":1,"t":"echo","a":{}}'; read next; echo "$next" > `+got+`; exec sleep 30`)
	ctx, cancel := context.WithCancel(t.Context())
	cancelling := hostFunc(func(context.Context, string, json.RawMessage) (string, error) {
		cancel()
		return "a result", nil
	})
	_, _ = p.Run(ctx, cell(`return 1`, 30*time.Second), cancelling)
	if b := waitForFile(got, func(s string) bool { return s != "" }); !strings.Contains(b, `"k":"stop"`) {
		t.Errorf("after the cancel the child was sent %s", b)
	}
}

// A dead child is replaced once, however many cells wait for it.
func TestADeadChildIsReplacedOnce(t *testing.T) {
	t.Parallel()

	starts := t.TempDir() + "/starts"
	p := fakeChild(t, `echo started >> `+starts+`; echo '{"k":"ready"}'; exec cat > /dev/null`)
	k := childOf(p)
	k.kill("")
	<-k.exited
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			_, _ = p.Run(ctx, cell(`return 1`, time.Second), echo) // the fake never answers
		})
	}
	wg.Wait()
	waitForFile(starts, func(s string) bool { return strings.Count(s, "started") >= 2 })
	_ = p.Close() // no start is left in flight to count
	b, _ := os.ReadFile(starts)
	if n := strings.Count(string(b), "started"); n != 2 {
		t.Errorf("%d children started, want the first and one replacement", n)
	}
}

// A child that finishes starting after the pool closed is not left running.
func TestAStartAfterCloseIsKilled(t *testing.T) {
	t.Parallel()

	pids := t.TempDir() + "/pids"
	p := fakeChild(t, `echo $$ >> `+pids+`; [ -e `+pids+`.first ] && sleep 30 >/dev/null 2>&1 </dev/null; touch `+pids+`.first; echo '{"k":"ready"}'; exec cat > /dev/null`)
	k := childOf(p)
	k.kill("")
	<-k.exited
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, _ = p.Run(ctx, cell(`return 1`, time.Second), echo) // starts the slow replacement
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if b, _ := os.ReadFile(pids); len(strings.Fields(string(b))) == 2 {
			break
		}
	}
	began := time.Now()
	_ = p.Close()
	if took := time.Since(began); took >= time.Second {
		t.Errorf("Close waited %s for a start it could end", took)
	}
	b, _ := os.ReadFile(pids)
	lines := strings.Fields(string(b))
	if len(lines) != 2 {
		t.Fatalf("pids = %q", b)
	}
	pid, _ := strconv.Atoi(lines[1])
	if err := syscall.Kill(pid, 0); err == nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Error("the replacement outlived the pool")
	}
}

// Close wakes a cell waiting for room, which then finds the pool closed.
func TestACloseWakesACellWaitingForRoom(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{CellsPerChild: 1})
	held, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	go func() {
		_, _ = p.Run(t.Context(), cell(`await tools.slow({})`, time.Second), hostFunc(func(context.Context, string, json.RawMessage) (string, error) {
			close(held)
			<-release
			return "{}", nil
		}))
	}()
	<-held
	waiting := make(chan error, 1)
	go func() {
		_, err := p.Run(t.Context(), cell(`return 1`, time.Second), echo) // no deadline of its own
		waiting <- err
	}()
	time.Sleep(50 * time.Millisecond) // it is waiting for room
	go func() { _ = p.Close() }()
	select {
	case err := <-waiting:
		if !errors.Is(err, ErrClosed) {
			t.Errorf("err = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close left the waiting cell waiting")
	}
}

// Close does not wait out the backoff after a child would not start.
func TestACloseEndsABackoff(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	p.mu.Lock()
	p.c.Path = "/nonexistent/brain"
	k := p.slots[0].k
	p.mu.Unlock()
	k.kill("")
	<-k.exited
	_, _ = p.Run(t.Context(), cell(`return 1`, time.Second), echo) // the start fails, the backoff begins
	began := time.Now()
	_ = p.Close()
	if took := time.Since(began); took >= respawnBackoff/2 {
		t.Errorf("Close waited %s of the backoff", took)
	}
}

// endedCmd is a process that has ended, which a child's kill can reach.
func endedCmd(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

// A child that already died keeps the reason it died for, whatever kills it
// after.
func TestAKillAfterDeathKeepsTheReason(t *testing.T) {
	t.Parallel()

	k := &child{cmd: endedCmd(t), dead: true, why: "stopped itself", ofMemory: true, memory: 256 << 20}
	k.kill("the process running it stopped reading")
	if got := k.death(false); got.Status != agent.CellLimit {
		t.Errorf("got %s %+v", got.Status, got.Error)
	}
}

// brokenPipe is a child's input that no write reaches: each fails with err,
// and says that it was made.
type brokenPipe struct {
	err   error
	wrote chan struct{}
}

func (p brokenPipe) Write([]byte) (int, error) {
	close(p.wrote)
	return 0, p.err
}
func (brokenPipe) Close() error { return nil }

// A child killed for its memory while a result is sent to it is told as
// memory, though the write finds it gone before its end is read.
func TestAWriteToADyingChildLeavesTheReasonToItsDeath(t *testing.T) {
	t.Parallel()

	pipe := brokenPipe{err: syscall.EPIPE, wrote: make(chan struct{})}
	k := &child{cmd: endedCmd(t), in: pipe, exited: make(chan struct{}), memory: 256 << 20}
	sent := make(chan error, 1)
	go func() { sent <- k.send(message{Kind: kindResult, Cell: 1}) }()
	<-pipe.wrote
	select {
	case err := <-sent:
		t.Fatalf("the write ended before how the child died was known: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	k.mu.Lock()
	k.dead, k.why, k.ofMemory = true, "was killed by the system, most likely", true
	k.mu.Unlock()
	close(k.exited)
	select {
	case err := <-sent:
		if !errors.Is(err, syscall.EPIPE) {
			t.Errorf("the write failed with %v", err)
		}
	case <-time.After(writeWithin / 2):
		t.Error("the write waited on after the child's end was known")
	}
	if got := k.death(false); got.Status != agent.CellLimit {
		t.Errorf("got %s %+v", got.Status, got.Error)
	}
}

// A child killed for its memory is told as that whatever it was doing: a
// result on its way to it, or a line of its own half written.
func TestAChildKilledMidMessageIsToldAsMemory(t *testing.T) {
	t.Parallel()

	for name, script := range map[string]string{
		"a result is sent to it": `echo '{"k":"ready"}'; read line; exec 0<&-; echo '{"k":"call","i":1,"t":"echo","a":{}}'; sleep 0.3; kill -KILL $$`,
		"it writes a line":       `echo '{"k":"ready"}'; read line; printf '{"k":"done","i":1,"st"'; kill -KILL $$`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res, err := fakeChild(t, script).Run(t.Context(), cell(`return 1`, 30*time.Second), echo)
			if err != nil || res.Status != agent.CellLimit || !strings.Contains(res.Error.Message, "killed by the system") {
				t.Errorf("got %s %+v, %v", res.Status, res.Error, err)
			}
		})
	}
}

// A write whose time ran out has waited already: the child is killed at once.
func TestAWriteOutOfTimeWaitsNoLonger(t *testing.T) {
	t.Parallel()

	k := &child{cmd: endedCmd(t), in: brokenPipe{err: os.ErrDeadlineExceeded, wrote: make(chan struct{})}, exited: make(chan struct{})}
	began := time.Now()
	if err := k.send(message{Kind: kindResult, Cell: 1}); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
	if took := time.Since(began); took > writeWithin/2 {
		t.Errorf("waited %s more", took)
	}
	if got := k.death(false); !strings.Contains(got.Error.Message, readingReason) {
		t.Errorf("got %s %+v", got.Status, got.Error)
	}
}

// A child that closes its input and lives on is killed, and not told as one
// that ran out of memory.
func TestAChildThatClosesItsInputIsKilled(t *testing.T) {
	t.Parallel()

	p := fakeChild(t, `exec 0<&-; echo '{"k":"ready"}'; exec sleep 60`)
	began := time.Now()
	res, err := p.Run(t.Context(), cell(`return 1`, 30*time.Second), echo)
	if err != nil || res.Error == nil || !strings.Contains(res.Error.Message, readingReason) {
		t.Errorf("got %s %+v, %v", res.Status, res.Error, err)
	}
	if took := time.Since(began); took > writeWithin+5*time.Second {
		t.Errorf("held %s", took)
	}
}

// A done behind a call still in the inbox is the cell's end.
func TestADoneBehindACallIsFound(t *testing.T) {
	t.Parallel()

	inbox := make(chan message, inboxSize)
	inbox <- message{Kind: kindCall}
	inbox <- message{Kind: kindDone, Status: agent.CellOK}
	if got := (&child{}).ended(inbox, false); got.Status != agent.CellOK {
		t.Errorf("got %+v", got)
	}
}

// A child that sends a cell what only the brain sends has broken the wire.
func TestAChildSendingTheBrainsWordsIsDropped(t *testing.T) {
	t.Parallel()

	p := fakeChild(t, `echo '{"k":"ready"}'; read line; echo '{"k":"result","i":1,"ok":true}'; exec sleep 30`)
	res, err := p.Run(t.Context(), cell(`return 1`, 30*time.Second), echo)
	if err != nil || res.Error == nil || !strings.Contains(res.Error.Message, wireReason) {
		t.Errorf("got %s %+v, %v", res.Status, res.Error, err)
	}
}
