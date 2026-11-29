package codebox

import (
	"errors"
	"io"
	"log/slog"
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
	if _, err := size(c, 639*mib); !errors.Is(err, ErrTooSmall) {
		t.Errorf("too small = %v, want ErrTooSmall", err)
	}
}

func TestWhatAWorkerMayUse(t *testing.T) {
	t.Parallel()

	meminfo := []byte("MemFree:  100 kB\nMemTotal:       16384000 kB\n")
	for name, tc := range map[string]struct {
		cgroup, meminfo []byte
		want            int64
	}{
		"cgroup":       {cgroup: []byte("1073741824\n"), meminfo: meminfo, want: 1 << 30},
		"cgroup max":   {cgroup: []byte("max\n"), meminfo: meminfo, want: 16384000 << 10},
		"no cgroup":    {meminfo: meminfo, want: 16384000 << 10},
		"nothing":      {want: 0},
		"broken total": {meminfo: []byte("MemTotal: lots\n"), want: 0},
	} {
		if got := limitOf(tc.cgroup, tc.meminfo); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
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
		"children": {Config{Children: maxChildren + 1, Logger: log}, "so 4 fit"},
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
