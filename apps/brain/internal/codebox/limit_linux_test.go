package codebox

import (
	"os"
	"strconv"
	"strings"
	"testing"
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
