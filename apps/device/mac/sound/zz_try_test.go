//go:build darwin

package sound

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

type meter struct {
	mu  sync.Mutex
	all []struct {
		at   time.Time
		loud float64
	}
}

func measures(t *testing.T, device, channels string) *meter {
	m := &meter{}
	c := exec.Command("/tmp/meter", device, channels)
	out, _ := c.StdoutPipe()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill() })
	go func() {
		for l := bufio.NewScanner(out); l.Scan(); {
			var at, loud float64
			if _, err := fmt.Sscan(l.Text(), &at, &loud); err == nil {
				m.mu.Lock()
				m.all = append(m.all, struct {
					at   time.Time
					loud float64
				}{time.UnixMilli(int64(at * 1000)), loud})
				m.mu.Unlock()
			}
		}
	}()
	return m
}

// profile is how loud it was, each half second from some time on, and when it began.
func (m *meter) profile(from, to time.Time) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out, first := "", time.Duration(-1)
	for at := from; at.Before(to); at = at.Add(500 * time.Millisecond) {
		most := 0.0
		for _, x := range m.all {
			if !x.at.Before(at) && x.at.Before(at.Add(500*time.Millisecond)) {
				most = max(most, x.loud)
				if x.loud > .002 && first < 0 {
					first = x.at.Sub(from)
				}
			}
		}
		out += fmt.Sprintf(" %.3f", most)
	}
	return fmt.Sprintf("begins after %s:%s", first.Round(10*time.Millisecond), out)
}

func to(t *testing.T, kind, device string) {
	out, err := exec.Command("SwitchAudioSource", "-t", kind, "-s", device).CombinedOutput()
	t.Logf("%s %s: %s %v", kind, device, out, err)
	time.Sleep(3 * time.Second)
}

func TestZZDuck(t *testing.T) {
	if os.Getenv("DEVICE_TEST_MICROPHONE") == "" {
		t.Skip()
	}
	at := map[string]*meter{"BlackHole 2ch": measures(t, "BlackHole 2ch", "2"), "BlackHole 16ch": measures(t, "BlackHole 16ch", "16")}
	time.Sleep(2 * time.Second)
	by := &Speaker{}
	says := func(what, out string) {
		from := time.Now()
		if err := by.Play(t.Context(), Voice{}.Say(t.Context(), "Priya asks about Friday, and she waits until noon for an answer.", "en-US")); err != nil {
			t.Log(err)
		}
		end := time.Now()
		time.Sleep(600 * time.Millisecond)
		t.Logf("%-46s %s", what, at[out].profile(from, end))
	}
	person := func() {
		_ = exec.Command("/usr/bin/say", "-v", "Daniel", "-a", "BlackHole 2ch", "somebody talks for a while at the microphone").Run()
	}
	volumes := func(when string) {
		out, _ := exec.Command("osascript", "-e", "get volume settings").CombinedOutput()
		t.Logf("%-46s %s", "volumes "+when, out)
	}
	out := "BlackHole 16ch"
	to(t, "output", out)
	for _, how := range []string{"none", "before", "after", "before after", "unit", "advanced"} {
		t.Setenv("ZZ_DUCK", how)
		ctx, over := context.WithCancel(t.Context())
		m := &Microphone{}
		sound, err := m.Listen(ctx)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for range sound {
			}
		}()
		m.LeaveOut()
		for began := time.Now(); !m.Alone() && time.Since(began) < 10*time.Second; {
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(500 * time.Millisecond)
		says(fmt.Sprintf("%s: it leaves it out (%v)", how, m.Alone()), out)
		person()
		says(how+": and somebody talked", out)
		from := time.Now()
		_ = exec.Command("/usr/bin/say", "-v", "Samantha", "another program says something for a while").Run()
		t.Logf("%-46s %s", how+": another program", at[out].profile(from, time.Now()))
		over()
		time.Sleep(2 * time.Second)
		says("no microphone after it", out)
	}
	_ = volumes
	to(t, "output", "BlackHole 2ch")
}
