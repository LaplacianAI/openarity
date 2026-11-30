package codebox

import "os"

func available() int64 {
	self, _ := os.ReadFile("/proc/self/cgroup")
	var limits [][]byte
	for _, f := range cgroupLimitFiles(self) {
		if b, err := os.ReadFile(f); err == nil { //nolint:gosec // a path under /sys/fs/cgroup, from the kernel's own /proc/self/cgroup
			limits = append(limits, b)
		}
	}
	mi, _ := os.ReadFile("/proc/meminfo")
	return limitOf(limits, mi)
}
