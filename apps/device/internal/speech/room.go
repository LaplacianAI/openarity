package speech

import (
	"encoding/binary"
	"math"
	"slices"
	"time"
)

const (
	second = 2 * Rate    // bytes of sound
	frame  = second / 50 // 20 ms of it, by which it is looked at
)

// lasts is how long some bytes of sound last.
func lasts(n int) time.Duration { return time.Duration(n) * time.Second / second }

// loudness is how loud some sound is, from 0 to 1.
func loudness(sound []byte) float64 {
	var sum float64
	for i := 0; i+1 < len(sound); i += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(sound[i:]))) / (1 << 15) //nolint:gosec // it is one, by its bits
		sum += v * v
	}
	return math.Sqrt(sum / float64(max(1, len(sound)/2)))
}

// room is where they are, while nobody talks. It is as loud as its quieter moments of late,
// so a fan or a train is only what is behind them, however loud it is.
type room struct {
	lately []float64 // each frame of the last two seconds
	floor  float64   // how loud it is with nobody talking
	loud   int       // how many frames somebody talked, less those since
}

const (
	lately = 2 * 50 // frames
	// A voice is so many times louder than the room, at least so loud, and there for so
	// many frames: a key that is pressed is over sooner. Some talk softly, or sit far from
	// a laptop. A noise that is taken for a voice has no words, and nothing comes of it.
	aboveRoom = 3
	besides   = 1.3 // the same where a model tells voices (Hearing.Voices): then this only wakes it
	voice     = .004
	begins    = 4
	// loudest is the most of them that count: a noise that went on for long is over as soon as
	// another one.
	loudest = 25
)

// quiet is how loud the quieter of some frames are: one of five is quieter still.
func quiet(frames []float64) float64 { return slices.Sorted(slices.Values(frames))[len(frames)/5] }

// spread is between what some frames are, but for one of twenty at each end.
func spread(frames []float64) (low, high float64) {
	all := slices.Sorted(slices.Values(frames))
	return all[len(all)/20], all[len(all)-1-len(all)/20]
}

// hears is whether somebody began to talk with this frame: that is so many times louder than the room.
func (r *room) hears(f []byte, above float64) bool {
	v := loudness(f)
	if r.lately = append(r.lately, v); len(r.lately) > lately {
		r.lately = r.lately[1:]
	}
	r.floor = quiet(r.lately)
	if v > max(voice, above*r.floor) {
		r.loud = min(r.loud+1, loudest)
	} else {
		r.loud = max(0, r.loud-1)
	}
	return r.loud >= begins && len(r.lately) >= 2*begins // it has to know the room first
}
