package codebox

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// protect holds the child to memory: the kernel's OOM killer picks it
// before the brain, RLIMIT_DATA refuses an allocation past the hard limit,
// and the watch reads its resident memory. RLIMIT_AS cannot be used: the Go
// runtime reserves address space at start and dies under it.
func protect(memory int64) (<-chan struct{}, error) {
	if err := os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0); err != nil {
		return nil, fmt.Errorf("the OOM killer could not be told to take this process first: %w", err)
	}
	hard := uint64(hardLimit(memory)) //nolint:gosec // memory is at least minMemory
	if !raceBuild {
		if err := syscall.Setrlimit(syscall.RLIMIT_DATA, &syscall.Rlimit{Cur: hard, Max: hard}); err != nil {
			return nil, fmt.Errorf("RLIMIT_DATA could not be set: %w", err)
		}
	}
	page := int64(os.Getpagesize())
	return watch(memory, func() (int64, bool) {
		b, err := os.ReadFile("/proc/self/statm")
		if err != nil {
			return 0, false
		}
		f := strings.Fields(string(b))
		if len(f) < 2 {
			return 0, false
		}
		n, err := strconv.ParseInt(f[1], 10, 64)
		return n * page, err == nil
	}), nil
}

// sysProcAttr kills a child with the brain, should the brain be killed
// outright and never close its stdin.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
