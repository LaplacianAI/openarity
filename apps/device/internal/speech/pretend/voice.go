// Package pretend is a voice, and an ear that knows it, for tests of how people are heard.
package pretend

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

const (
	rate   = 16000    // speech.Rate
	second = 2 * rate // bytes

	// Takes is how long each word takes.
	Takes = 260 * time.Millisecond
	// Hum is how loud a voice is, and Hush an empty room.
	Hum  = 2000
	Hush = 30
)

// Voice says things. Each word is a hum of its own, by which the ear here knows it again:
// so it hears what is in the sound that it is given, and nothing else.
type Voice struct {
	mu   sync.Mutex
	know []string // words, by their hum
}

// Sound is some that is so loud.
func Sound(d time.Duration, high int) []byte {
	b := make([]byte, 0, int(d*second/time.Second))
	for i := range int(d * rate / time.Second) {
		v := high
		if i%2 == 1 {
			v = -high
		}
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(v))) //nolint:gosec // it is one, by its bits
	}
	return b
}

// Says is the sound of a script: what they say, a word right after the other, and "|300"
// for 300 ms of silence.
func (v *Voice) Says(script string) (sound []byte) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, w := range strings.Fields(script) {
		var ms int
		if _, err := fmt.Sscanf(w, "|%d", &ms); err == nil {
			sound = append(sound, Sound(time.Duration(ms)*time.Millisecond, Hush)...)
			continue
		}
		v.know = append(v.know, w)
		sound = append(sound, Sound(Takes, Hum+len(v.know))...)
	}
	return sound
}

// Hears is the words in some sound. One that is not all there is heard as something else,
// and each time as something new.
func (v *Voice) Hears(sound []byte) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []string
	was, n := 0, 0
	end := func() {
		switch there := time.Duration(n) * time.Second / rate; {
		case was <= Hum || was-Hum > len(v.know) || there < Takes/5:
		case there < Takes*9/10:
			out = append(out, fmt.Sprintf("?%d", n))
		default:
			out = append(out, v.know[was-Hum-1])
		}
	}
	for i := 0; i+1 < len(sound); i += 2 {
		h := int(math.Abs(float64(int16(binary.LittleEndian.Uint16(sound[i:]))))) //nolint:gosec // it is one, by its bits
		if h != was {
			end()
			was, n = h, 0
		}
		n++
	}
	end()
	return strings.Join(out, " ")
}
