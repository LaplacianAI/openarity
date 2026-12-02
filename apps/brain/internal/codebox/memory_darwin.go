package codebox

import "golang.org/x/sys/unix"

func available() int64 {
	n, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return int64(n) //nolint:gosec // a machine's memory fits
}
