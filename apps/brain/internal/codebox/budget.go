package codebox

import (
	"sync"
	"time"
)

// budget is a script's own time: it runs only while the script does and is
// paused while the script waits on a call, so a slow tool never counts as a
// runaway script. fire is called once, when it runs out.
type budget struct {
	mu      sync.Mutex
	left    time.Duration
	started time.Time
	timer   *time.Timer
	fire    func()
	done    bool
}

func newBudget(d time.Duration, fire func()) *budget {
	b := &budget{left: d, fire: fire}
	b.resume()
	return b
}

func (b *budget) pause() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.timer != nil && b.timer.Stop() {
		b.left -= time.Since(b.started)
	}
	b.timer = nil
}

func (b *budget) resume() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done || b.timer != nil {
		return
	}
	b.started = time.Now()
	b.timer = time.AfterFunc(max(b.left, 0), func() {
		b.mu.Lock()
		if b.done {
			b.mu.Unlock()
			return
		}
		b.done = true
		b.mu.Unlock()
		b.fire()
	})
}

func (b *budget) stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.done = true
	if b.timer != nil {
		b.timer.Stop()
	}
}
