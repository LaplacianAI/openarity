package codebox

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestABudgetCountsOnlyRunningTime(t *testing.T) {
	t.Parallel()

	var fired atomic.Bool
	b := newBudget(60*time.Millisecond, func() { fired.Store(true) })
	time.Sleep(30 * time.Millisecond)
	b.pause()
	time.Sleep(100 * time.Millisecond) // paused: not counted
	if fired.Load() {
		t.Fatal("it fired while paused")
	}
	b.resume()
	b.resume() // twice is once
	deadline := time.Now().Add(time.Second)
	for !fired.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !fired.Load() {
		t.Fatal("it never fired")
	}

	var after atomic.Bool
	s := newBudget(20*time.Millisecond, func() { after.Store(true) })
	s.stop()
	s.resume()
	time.Sleep(60 * time.Millisecond)
	if after.Load() {
		t.Error("a stopped budget fired")
	}
}
