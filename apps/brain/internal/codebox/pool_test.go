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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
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
	c.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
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

func pidOf(p *Pool) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.kids[0].cmd.Process.Pid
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
	<-started
	began := time.Now()
	res, err := p.Run(t.Context(), cell(`/(a+)+$/.test("a".repeat(40) + "b")`, 200*time.Millisecond), echo)
	if err != nil || res.Status != agent.CellTimeout || !strings.Contains(res.Error.Message, "past its compute and was stopped") {
		t.Fatalf("got %+v, %v", res, err)
	}
	if took := time.Since(began); took > 200*time.Millisecond+hardGrace+time.Second {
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
	began := time.Now()
	res, err := p.Run(ctx, cell(`while (true) {}`, 30*time.Second), echo)
	if !errors.Is(err, context.DeadlineExceeded) || res.Status != agent.CellTimeout || time.Since(began) > time.Second {
		t.Fatalf("got %+v, %v after %s", res, err, time.Since(began))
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
	slow := hostFunc(func(context.Context, string, json.RawMessage) (string, error) {
		time.Sleep(300 * time.Millisecond)
		return "{}", nil
	})
	src := `for (let i = 0; i < 10; i++) await tools.slow({}); return "ok"`
	if res, err := p.Run(t.Context(), cell(src, 100*time.Millisecond), slow); err != nil || res.Status != agent.CellOK {
		t.Errorf("got %+v, %v", res, err)
	}
}

// A child with no room makes the next cell wait, and its run can give up.
func TestACellWaitsForRoom(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{CellsPerChild: 1})
	held, release := make(chan struct{}), make(chan struct{})
	go func() {
		_, _ = p.Run(t.Context(), cell(`await tools.slow({})`, time.Second), hostFunc(func(context.Context, string, json.RawMessage) (string, error) {
			close(held)
			<-release
			return "{}", nil
		}))
	}()
	<-held
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := p.Run(ctx, cell(`return 1`, time.Second), echo); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a cell with no room = %v", err)
	}
	close(release)
	if res, err := p.Run(t.Context(), cell(`return 1`, time.Second), echo); err != nil || res.Status != agent.CellOK {
		t.Errorf("once there was room = %+v, %v", res, err)
	}
}

func TestAChildHasNoEnvironment(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	p.mu.Lock()
	env := p.kids[0].cmd.Env
	p.mu.Unlock()
	if env == nil || len(env) != 0 {
		t.Errorf("the child's environment = %#v, want empty and not nil", env)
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

	_, err := New(Config{Path: "/nonexistent/brain", Children: 1, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err == nil || !strings.Contains(err.Error(), "could not start") {
		t.Errorf("err = %v", err)
	}
}

// How a child ended is what its cells are told, and memory is told apart.
func TestHowAChildDiedIsTold(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		script string
		why    string
		memory bool
		status agent.CellStatus
	}{
		"its watch":  {script: "exit 3", why: pastMemory, memory: true, status: agent.CellLimit},
		"the kernel": {script: "kill -KILL $$", why: "killed", memory: true, status: agent.CellLimit},
		"a signal":   {script: "kill -TERM $$", why: "signal terminated", status: agent.CellError},
		"an exit":    {script: "echo it broke >&2; echo goroutine 1 >&2; exit 5", why: "exit 5: it broke", status: agent.CellError},
		"the rlimit": {script: "echo 'fatal error: runtime: cannot allocate memory' >&2; exit 2", why: "the Go runtime ran out of memory", memory: true, status: agent.CellLimit},
		"its heap":   {script: "echo 'fatal error: runtime: out of memory' >&2; exit 2", why: "the Go runtime ran out of memory", memory: true, status: agent.CellLimit},
	} {
		cmd := exec.CommandContext(t.Context(), "sh", "-c", c.script)
		var stderr tailBuffer
		cmd.Stderr = &stderr
		_ = cmd.Run()
		why, memory := deathOf(cmd.ProcessState, stderr.String())
		if !strings.HasPrefix(why, c.why) || memory != c.memory {
			t.Errorf("%s: %q, memory %v", name, why, memory)
		}
		k := &child{why: why, memory: memory}
		if got := k.death(false, 256<<20); got.Status != c.status {
			t.Errorf("%s: a cell is told %+v", name, got)
		}
	}
	k := &child{why: "killed", memory: true, killedBy: "a script beside it ran past its compute"}
	if got := k.death(false, 256<<20); got.Error.Name != sandboxErrorName {
		t.Errorf("a neighbour of a runaway is told %+v", got.Error)
	}
	if got := k.death(true, 256<<20); got.Status != agent.CellTimeout {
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

	_, err := New(Config{Path: "/usr/bin/false", Children: 1, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err == nil || !strings.Contains(err.Error(), "stopped as it started") {
		t.Errorf("err = %v", err)
	}
}
