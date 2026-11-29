package codebox

import "syscall"

// protect, on a developer's Mac, is the watch alone, over the peak resident
// memory: macOS does not hold RLIMIT_DATA for mmap, and has no OOM score.
// Production is Linux.
func protect(memory int64) (<-chan struct{}, error) {
	return watch(memory, func() (int64, bool) {
		var ru syscall.Rusage
		if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) != nil {
			return 0, false
		}
		return ru.Maxrss, true // bytes on macOS
	}), nil
}

func sysProcAttr() *syscall.SysProcAttr { return nil }
