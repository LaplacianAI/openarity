package speech

import (
	"encoding/binary"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech/silero"
)

// Tells tells of some sound, frame after frame, whether somebody talks in it by now.
type Tells func(frame []byte) bool

const (
	// likely is from when on it is a voice, two times with none in between that is unlikely, which is
	// when it is over. Of 39
	// noises, tones and hums none came to .25, and in 288 lines, some as soft as a whisper, a voice
	// was known after 35 ms in half of them, and after 234 in all.
	likely   = .5
	unlikely = .35
)

// Voices listens to a sound that begins now (Hearing.Voices). There is none where the model cannot
// be read, and then it goes by how loud it is.
func Voices() Tells {
	by, err := silero.New()
	if err != nil {
		return nil
	}
	return tells(by.Hears)
}

func tells(hears func([]float32) float32) Tells {
	var samples []float32
	twice, talks := 0, false
	return func(f []byte) bool {
		for i := 0; i+1 < len(f); i += 2 {
			samples = append(samples, float32(int16(binary.LittleEndian.Uint16(f[i:])))/(1<<15)) //nolint:gosec // it is one, by its bits
		}
		for ; len(samples) >= silero.Window; samples = samples[silero.Window:] {
			switch is := hears(samples); {
			case is >= likely:
				twice++
				talks = talks || twice >= 2
			case is < unlikely:
				twice, talks = 0, false
			}
		}
		return talks
	}
}
