package codebox

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
)

// The pool's defaults, and the least a child may be given: 256 MiB a child
// held the probe's attacks with room, and 4 children of 32 cells served 128
// cells at once in about 100 MiB (2026-11-29).
const (
	defaultMemory        = 256 << 20
	defaultCellsPerChild = 32
	maxChildren          = 4
	minMemory            = 64 << 20
)

// poolShare is the part of the worker's memory the pool may hold: the rest
// is the brain's, its runs' and their model streams'.
const poolShare = 2

// Config sizes a pool. Its zero values are the defaults above.
type Config struct {
	Memory        int64  // the most one child holds, in bytes; 0 is 256 MiB
	Children      int    // 0 is as many as fit, at most 4
	CellsPerChild int    // the most cells a child runs at once; 0 is 32
	Path          string // the binary started as a child; "" is this one
	Logger        *slog.Logger
}

// ErrTooSmall is a worker with too little memory for one child: it offers no
// code mode.
var ErrTooSmall = errors.New("this worker has too little memory for code mode")

// ErrUnknownMemory is a worker whose memory limit could not be read, so the
// pool cannot be sized: like ErrTooSmall, it offers no code mode.
var ErrUnknownMemory = errors.New("what this worker may use could not be read")

// withDefaults is c with its zeros filled, and refused where it cannot work.
func (c Config) withDefaults() (Config, error) {
	if c.Memory == 0 {
		c.Memory = defaultMemory
	}
	if c.CellsPerChild == 0 {
		c.CellsPerChild = defaultCellsPerChild
	}
	switch {
	case c.Logger == nil:
		panic("codebox: a pool needs a logger")
	case c.Memory < minMemory:
		return c, fmt.Errorf("a child's memory is %d MiB; it needs %d MiB at least", c.Memory>>20, minMemory>>20)
	case c.CellsPerChild < 0:
		return c, fmt.Errorf("a child runs at least one cell at once, not %d", c.CellsPerChild)
	case c.Children < 0:
		return c, fmt.Errorf("a pool has 1 to %d children, not %d", maxChildren, c.Children)
	}
	if c.Path == "" {
		self, err := os.Executable()
		if err != nil {
			return c, fmt.Errorf("the brain's own binary could not be found: %w", err)
		}
		c.Path = self
	}
	return c, nil
}

// size is how many children the pool may start: each at its hard limit,
// all of them within the share of what the worker may use.
func size(c Config, available int64) (int, error) {
	each := hardLimit(c.Memory)
	if available <= 0 {
		return 0, ErrUnknownMemory
	}
	fit := int(min(available/poolShare/each, maxChildren))
	switch {
	case fit < 1:
		return 0, fmt.Errorf("%w: it may use %d MiB, and one %d MiB child needs %d MiB",
			ErrTooSmall, available>>20, c.Memory>>20, each*poolShare>>20)
	case c.Children == 0:
		return fit, nil
	case c.Children > fit:
		return 0, fmt.Errorf("%d children of %d MiB need %d MiB; this worker may use %d MiB, so %d fit",
			c.Children, c.Memory>>20, int64(c.Children)*each*poolShare>>20, available>>20, fit)
	}
	return c.Children, nil
}

// limitOf is what a worker may use: the tightest of the cgroup limits that
// hold it and the machine's memory. A limit reading "max", or v1's
// unlimited, is no limit.
func limitOf(cgroupLimits [][]byte, meminfo []byte) int64 {
	limit := memTotal(meminfo)
	for _, b := range cgroupLimits {
		if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && v > 0 && (limit == 0 || v < limit) {
			limit = v
		}
	}
	return limit
}

func memTotal(meminfo []byte) int64 {
	for line := range strings.SplitSeq(string(meminfo), "\n") {
		if rest, ok := strings.CutPrefix(line, "MemTotal:"); ok {
			f := strings.Fields(rest)
			if len(f) > 0 {
				if kib, err := strconv.ParseInt(f[0], 10, 64); err == nil {
					return kib << 10
				}
			}
		}
	}
	return 0
}

// cgroupLimitFiles are the files that may limit this process's memory, read
// from /proc/self/cgroup: its own cgroup's and every ancestor's, in v2
// (memory.max) and in v1 (memory.limit_in_bytes), since a limit on a parent
// holds its children.
func cgroupLimitFiles(selfCgroup []byte) []string {
	var files []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(selfCgroup)), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		var root, file string
		switch {
		case parts[0] == "0" && parts[1] == "":
			root, file = "/sys/fs/cgroup", "memory.max"
		case slices.Contains(strings.Split(parts[1], ","), "memory"):
			root, file = "/sys/fs/cgroup/memory", "memory.limit_in_bytes"
		default:
			continue
		}
		dir := path.Clean("/" + parts[2])
		for {
			files = append(files, path.Join(root, dir, file))
			if dir == "/" {
				break
			}
			dir = path.Dir(dir)
		}
	}
	return files
}
