package silero

import (
	"math"
	"math/rand/v2"
	"testing"
)

// likeliest is how likely it is at most that somebody talks in some sound.
func likeliest(t *testing.T, seconds float64, sound func(at float64) float64) (most float32) {
	t.Helper()
	v, err := New()
	if err != nil {
		t.Fatal(err)
	}
	var b []float32
	for i := range int(seconds * 16000) {
		b = append(b, float32(max(-1, min(1, sound(float64(i)/16000)))))
	}
	for ; len(b) >= Window; b = b[Window:] {
		most = max(most, v.Hears(b))
	}
	return most
}

// voice is one that is made here, and says "ah, ee, oh": pulses of a throat, that a mouth makes
// louder where it resounds.
func voice(loud float64) func(at float64) float64 {
	vowels := [][3]float64{{730, 1090, 2440}, {270, 2290, 3010}, {570, 840, 2410}}
	return func(at float64) float64 {
		vowel, in := vowels[int(at/.3)%3], math.Mod(at, .3)/.3
		high, sum := 125+20*math.Sin(2*math.Pi*1.3*at), 0.
		for h := 1.; h*high < 4000; h++ {
			mouth := 0.
			for i, f := range vowel {
				wide := 60. + 40*float64(i)
				off := (h*high - f) / wide
				mouth += 1 / (1 + off*off) / float64(i+1)
			}
			sum += mouth / math.Sqrt(h) * math.Sin(2*math.Pi*h*high*at)
		}
		return loud * sum * math.Sin(math.Pi*in)
	}
}

// A voice is told from what else there is to hear in a room, however loud that is.
func TestAVoiceIsToldFromANoise(t *testing.T) {
	t.Parallel()
	some := rand.New(rand.NewPCG(7, 7)) //nolint:gosec // only a noise
	hiss := func(loud func(at float64) float64) func(float64) float64 {
		return func(at float64) float64 { return some.NormFloat64() * loud(at) }
	}
	for name, c := range map[string]struct {
		sound func(float64) float64
		voice bool
	}{
		"a voice":    {voice(.1), true},
		"a soft one": {voice(.02), true},
		"nothing":    {func(float64) float64 { return 0 }, false},
		"a room":     {hiss(func(float64) float64 { return .002 }), false},
		"a fan":      {hiss(func(float64) float64 { return .1 }), false},
		"typing":     {hiss(func(at float64) float64 { return .2 * math.Exp(-60*math.Mod(at, .14)) }), false},
		"coughs":     {hiss(func(at float64) float64 { return .3 * math.Exp(-12*math.Mod(at, 1)) }), false},
		"a hum":      {func(at float64) float64 { return .1*math.Sin(2*math.Pi*50*at) + .03*math.Sin(2*math.Pi*150*at) }, false},
		"a chord": {func(at float64) float64 {
			return .05 * (math.Sin(2*math.Pi*220*at) + math.Sin(2*math.Pi*277*at) + math.Sin(2*math.Pi*330*at))
		}, false},
		"far too loud": {func(at float64) float64 { return 50 * math.Sin(2*math.Pi*400*at) }, false},
	} {
		most := likeliest(t, 1, c.sound)
		t.Logf("%s: %.2f", name, most)
		if (most >= .5) != c.voice {
			t.Errorf("%s: %.2f likely, want a voice: %v", name, most, c.voice)
		}
	}
}
