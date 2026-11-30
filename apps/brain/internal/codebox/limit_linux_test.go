package codebox

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// A child is the kernel's first choice when memory runs out, and holds
// RLIMIT_DATA a quarter above its cap.
func TestAChildHoldsItsLinuxLimits(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{Memory: 256 << 20})
	pid := strconv.Itoa(pidOf(p))
	adj, err := os.ReadFile("/proc/" + pid + "/oom_score_adj")
	if err != nil || strings.TrimSpace(string(adj)) != "1000" {
		t.Errorf("oom_score_adj = %q, %v", adj, err)
	}
	if raceBuild {
		return // -race cannot run under RLIMIT_DATA
	}
	limits, err := os.ReadFile("/proc/" + pid + "/limits")
	if err != nil {
		t.Fatal(err)
	}
	want := strconv.FormatInt(hardLimit(256<<20), 10)
	for line := range strings.SplitSeq(string(limits), "\n") {
		if strings.HasPrefix(line, "Max data size") {
			if f := strings.Fields(line); len(f) < 5 || f[3] != want || f[4] != want {
				t.Errorf("%q, want %s", line, want)
			}
			return
		}
	}
	t.Error("no data size limit")
}

// What the kernel says the child was started with is its zone and nothing
// of the brain's.
func TestAChildsEnvironmentIsEmptyToTheKernel(t *testing.T) {
	t.Parallel()

	p := newPool(t, Config{})
	env, err := os.ReadFile("/proc/" + strconv.Itoa(pidOf(p)) + "/environ")
	if err != nil || string(env) != "TZ=UTC\x00" {
		t.Errorf("environ = %q, %v", env, err)
	}
}

// One allocation too large and too quick for the watch meets RLIMIT_DATA,
// and is told as memory.
func TestOneHugeAllocationIsAMemoryLimit(t *testing.T) {
	t.Parallel()
	if raceBuild {
		t.Skip("-race runs without RLIMIT_DATA")
	}

	p := newPool(t, Config{Memory: 256 << 20})
	res, err := p.Run(t.Context(), cell(`return "x".repeat(1 << 30).length`, 30*time.Second), echo)
	if err != nil || res.Status != agent.CellLimit {
		t.Errorf("got %s %+v, %v", res.Status, res.Error, err)
	}
}
