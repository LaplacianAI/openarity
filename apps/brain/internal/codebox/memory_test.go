package codebox

import (
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
)

const mib = 1 << 20

func TestThePoolFitsHalfTheWorker(t *testing.T) {
	t.Parallel()

	c := Config{Memory: 256 * mib}
	for name, tc := range map[string]struct {
		children  int
		available int64
		want      int
		err       string
	}{
		"640 fits one":      {available: 640 * mib, want: 1},
		"639 fits none":     {available: 639 * mib, err: "one 256 MiB child needs 640 MiB"},
		"lots fits four":    {available: 64 << 30, want: maxChildren},
		"three asked, fit":  {children: 3, available: 2048 * mib, want: 3},
		"four asked, 2 fit": {children: 4, available: 1300 * mib, err: "4 children of 256 MiB need 2560 MiB; this worker may use 1300 MiB, so 2 fit"},
		"unknown memory":    {available: 0, err: "could not be read"},
	} {
		c := c
		c.Children = tc.children
		got, err := size(c, tc.available)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: err = %v", name, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%s: %d, %v; want %d", name, got, err, tc.want)
		}
	}
	if _, err := size(c, 0); !errors.Is(err, ErrUnknownMemory) {
		t.Errorf("unknown memory = %v, want ErrUnknownMemory", err)
	}
	if _, err := size(c, 639*mib); !errors.Is(err, ErrTooSmall) {
		t.Errorf("too small = %v, want ErrTooSmall", err)
	}
}

func TestWhatAWorkerMayUse(t *testing.T) {
	t.Parallel()

	meminfo := []byte("MemFree:  100 kB\nMemTotal:       16384000 kB\n")
	total := int64(16384000) << 10
	for _, tc := range []struct {
		name    string
		cgroups [][]byte
		meminfo []byte
		want    int64
	}{
		{"cgroup", [][]byte{[]byte("1073741824\n")}, meminfo, 1 << 30},
		{"cgroup max", [][]byte{[]byte("max\n")}, meminfo, total},
		{"v1 unlimited", [][]byte{[]byte("9223372036854771712\n")}, meminfo, total},
		{"the tightest", [][]byte{[]byte("max"), []byte("2147483648"), []byte("1073741824")}, meminfo, 1 << 30},
		{"no cgroup", nil, meminfo, total},
		{"only a cgroup", [][]byte{[]byte("1073741824")}, nil, 1 << 30},
		{"nothing", nil, nil, 0},
		{"broken total", nil, []byte("MemTotal: lots\n"), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := limitOf(tc.cgroups, tc.meminfo); got != tc.want {
				t.Errorf("%d, want %d", got, tc.want)
			}
		})
	}
}

// Every cgroup that holds the process may limit it: its own and each
// ancestor's, in v2 and in v1.
func TestTheCgroupsThatHoldAWorker(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, self string
		want       []string
	}{
		{"v2 in a container", "0::/\n", []string{"/sys/fs/cgroup/memory.max"}},
		{"v2 nested", "0::/kubepods/pod1/c2\n", []string{
			"/sys/fs/cgroup/kubepods/pod1/c2/memory.max", "/sys/fs/cgroup/kubepods/pod1/memory.max",
			"/sys/fs/cgroup/kubepods/memory.max", "/sys/fs/cgroup/memory.max",
		}},
		{"v1", "12:cpu,cpuacct:/a\n4:memory:/docker/x\n", []string{
			"/sys/fs/cgroup/memory/docker/x/memory.limit_in_bytes", "/sys/fs/cgroup/memory/docker/memory.limit_in_bytes",
			"/sys/fs/cgroup/memory/memory.limit_in_bytes",
		}},
		{"nothing", "", nil},
		{"junk", "nonsense\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := cgroupLimitFiles([]byte(tc.self)); !slices.Equal(got, tc.want) {
				t.Errorf("%v\nwant %v", got, tc.want)
			}
		})
	}
}

func TestAConfigThatCannotWorkIsRefused(t *testing.T) {
	t.Parallel()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for name, c := range map[string]struct {
		config Config
		says   string
	}{
		"memory":   {Config{Memory: 63 * mib, Logger: log}, "it needs 64 MiB at least"},
		"cells":    {Config{CellsPerChild: -1, Logger: log}, "at least one cell"},
		"children": {Config{Children: maxChildren + 1, Logger: log}, "5 children of 256 MiB need 3200 MiB"},
		"negative": {Config{Children: -1, Logger: log}, "1 to 4 children"},
	} {
		if _, err := New(c.config); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	got, err := Config{Logger: log, Path: "x"}.withDefaults()
	if err != nil || got.Memory != 256*mib || got.CellsPerChild != 32 || got.Path != "x" {
		t.Errorf("defaults = %+v, %v", got, err)
	}
	defer func() {
		if recover() == nil {
			t.Error("a pool with no logger did not panic")
		}
	}()
	_, _ = Config{}.withDefaults()
}
