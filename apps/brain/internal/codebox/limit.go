package codebox

import "time"

// watchEvery is how often a child reads its memory. At this pace a child
// stopped within 9 MiB past a 256 MiB cap in the probe (2026-11-29); an
// allocation faster than that meets RLIMIT_DATA instead.
const watchEvery = 5 * time.Millisecond

// watch closes over once rss reads past limit.
func watch(limit int64, rss func() (int64, bool)) <-chan struct{} {
	over := make(chan struct{})
	go func() {
		t := time.NewTicker(watchEvery)
		defer t.Stop()
		for range t.C {
			if n, ok := rss(); ok && n > limit {
				close(over)
				return
			}
		}
	}()
	return over
}

// hardLimit is the kernel's stop above the watch's, for an allocation too
// large and quick for the watch to see: a quarter above.
func hardLimit(memory int64) int64 { return memory + memory/4 }
