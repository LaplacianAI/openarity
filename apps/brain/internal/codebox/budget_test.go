package codebox

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// A budget counts only the time it runs: paused, the clock does not count
// against it. In a bubble, so the times are exact and nothing sleeps.
func TestABudgetCountsOnlyRunningTime(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var fired atomic.Int32
		b := newBudget(60*time.Millisecond, func() { fired.Add(1) })
		time.Sleep(30 * time.Millisecond)
		b.pause()
		time.Sleep(time.Hour) // paused: none of it counts
		synctest.Wait()
		if fired.Load() != 0 {
			t.Fatal("it fired while paused")
		}
		b.resume()
		b.resume() // twice is once
		time.Sleep(29 * time.Millisecond)
		synctest.Wait()
		if fired.Load() != 0 {
			t.Fatal("it fired before its time ran out")
		}
		time.Sleep(2 * time.Millisecond)
		synctest.Wait()
		if fired.Load() != 1 {
			t.Fatalf("fired %d times once its 60ms ran, want 1", fired.Load())
		}
		b.pause()
		b.resume()
		time.Sleep(time.Hour)
		synctest.Wait()
		if fired.Load() != 1 {
			t.Errorf("a spent budget fired again: %d", fired.Load())
		}
	})
}

func TestAStoppedBudgetNeverFires(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var fired atomic.Bool
		s := newBudget(20*time.Millisecond, func() { fired.Store(true) })
		time.Sleep(10 * time.Millisecond)
		s.stop()
		s.resume()
		time.Sleep(time.Hour)
		synctest.Wait()
		if fired.Load() {
			t.Error("a stopped budget fired")
		}
	})
}
