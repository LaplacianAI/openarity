//go:build darwin

package sound

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func say(t *testing.T, on, what string) (from, to time.Time) {
	from = time.Now()
	args := []string{"-v", "Samantha"}
	if on != "" {
		args = append(args, "-a", on)
	}
	if out, err := exec.Command("/usr/bin/say", append(args, what)...).CombinedOutput(); err != nil {
		t.Logf("say: %v %s", err, out)
	}
	return from, time.Now()
}

func to(t *testing.T, kind, device string) {
	out, err := exec.Command("SwitchAudioSource", "-t", kind, "-s", device).CombinedOutput()
	t.Logf("%s %s: %s %v", kind, device, out, err)
	time.Sleep(3 * time.Second)
}

// What macOS leaves out: what this program plays, what another plays, and somebody who talks by the microphone alone.
func TestZZTry(t *testing.T) {
	if os.Getenv("DEVICE_TEST_MICROPHONE") == "" {
		t.Skip()
	}
	both := exec.Command("/tmp/both")
	if err := both.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = both.Process.Kill() }()
	time.Sleep(5 * time.Second)
	for _, out := range []string{"BlackHole 2ch", "BlackHole 16ch", "Both"} {
		to(t, "output", out)
		m := &Microphone{}
		began := time.Now()
		alone, gapA := listens(t, m, true)
		plain, gapP := listens(t, &Microphone{}, false)
		for !m.Alone() && time.Since(began) < 15*time.Second {
			time.Sleep(20 * time.Millisecond)
		}
		t.Logf("=== out %s: alone %v after %s", out, m.Alone(), time.Since(began))
		time.Sleep(2 * time.Second)
		from := time.Now()
		time.Sleep(2 * time.Second)
		t.Logf("silence: alone %.5f plain %.5f", alone(from, time.Now()), plain(from, time.Now()))
		from = time.Now()
		if err := (&Speaker{}).Play(t.Context(), Voice{}.Say(t.Context(), "Priya asks about Friday, and she waits until noon.", "en-US")); err != nil {
			t.Log(err)
		}
		t.Logf("its own voice: alone %.5f plain %.5f", alone(from, time.Now()), plain(from, time.Now()))
		time.Sleep(time.Second)
		f, u := say(t, "", "another program says something to the loudspeaker")
		t.Logf("another program: alone %.5f plain %.5f", alone(f, u), plain(f, u))
		time.Sleep(time.Second)
		f, u = say(t, "BlackHole 2ch", "somebody talks by the microphone alone, and it is heard")
		t.Logf("somebody at the microphone: alone %.5f plain %.5f", alone(f, u), plain(f, u))
		t.Logf("gaps: alone %s plain %s, still alone %v", gapA(), gapP(), m.Alone())
	}
	to(t, "output", "BlackHole 2ch")
}
