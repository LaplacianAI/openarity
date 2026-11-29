package codebox

import "os"

func available() int64 {
	cg, _ := os.ReadFile("/sys/fs/cgroup/memory.max")
	mi, _ := os.ReadFile("/proc/meminfo")
	return limitOf(cg, mi)
}
