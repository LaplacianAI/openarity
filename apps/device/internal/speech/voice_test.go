package speech

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech/pretend"
)

// tellsHums takes the voice of these tests for one, after 400 ms of it, and nothing else.
func tellsHums() Tells {
	n := 0
	return func(sound []byte) bool {
		for f := range slices.Chunk(sound, frame) {
			if high := int(loudness(f) * (1 << 15)); high >= pretend.Hum && high < pretend.Hum+100 {
				n++
			} else {
				n = 0
			}
		}
		return n >= 20
	}
}

// Something loud that is no voice goes to no ear. Whoever talks in the midst of it is heard from
// the first word on, and is done as they are, though it goes on.
func TestOnlyAVoiceIsHeard(t *testing.T) {
	t.Parallel()
	loud := func(d time.Duration) (b []byte) { // now more and now less, or it would be the room
		for i := range int(d / (100 * time.Millisecond)) {
			b = append(b, pretend.Sound(100*time.Millisecond, 700+500*(i%3))...)
		}
		return b
	}
	room := pretend.Sound(time.Second, pretend.Hush)
	hears := func() *Hearing { return &Hearing{Voices: tellsHums} }
	synctest.Test(t, func(t *testing.T) {
		e := &ear{takes: 100 * time.Millisecond}
		if all := heard(t, e, hears(), slices.Concat(room, loud(20*time.Second), room)); len(all) != 0 || len(e.passes) != 0 {
			t.Errorf("a noise: heard %+v, in %d passes", all, len(e.passes))
		}
	})
	for name, before := range map[string][]byte{"in a silent room": room, "after a noise": slices.Concat(room, loud(3*time.Second)), "once more after one": slices.Concat(room, loud(time.Second), room, loud(300*time.Millisecond))} {
		synctest.Test(t, func(t *testing.T) {
			e := &ear{takes: 100 * time.Millisecond}
			line := e.Says("open the mail from Priya")
			all := heard(t, e, hears(), slices.Concat(before, line, loud(4*time.Second)))
			// The ear of these tests makes something of every noise that it is given.
			if got := inTheEnd(all); !strings.Contains(got, "open the mail from Priya") {
				t.Errorf("%s: heard %q", name, got)
			}
			ends := lasts(len(before) + len(line))
			if i := slices.IndexFunc(all, func(h said) bool { return h.Done }); i < 0 {
				t.Errorf("%s: they are never done: %+v", name, all)
			} else if after := all[i].at - ends; after > 1500*time.Millisecond {
				t.Errorf("%s: they are done %s after their last word", name, after)
			}
		})
	}
	synctest.Test(t, func(t *testing.T) { // where the model cannot be read it goes by how loud it is
		e := &ear{takes: 100 * time.Millisecond}
		line := e.Says("open the mail")
		if got := inTheEnd(heard(t, e, &Hearing{Voices: func() Tells { return nil }}, slices.Concat(room, line, room, room))); got != "open the mail" {
			t.Errorf("without it they are heard to say %q", got)
		}
	})
}

// It listens while something is loud, and to a new sound from its start on.
func TestItListensToWhatIsLoudAlone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		begun, frames := 0, 0
		h := &Hearing{Voices: func() Tells {
			begun++
			return func([]byte) bool { frames++; return false }
		}}
		knock, room := pretend.Sound(200*time.Millisecond, 9000), pretend.Sound(5*time.Second, pretend.Hush)
		heard(t, &ear{}, h, slices.Concat(room, knock, room, knock, room))
		if begun != 3 || frames > 50 {
			t.Errorf("of two knocks it began to listen %d times, to %d frames", begun-1, frames)
		}
	})
}

// One moment is none: it has to be a voice twice in a row, and it is one until that is unlikely.
func TestWhenItIsAVoice(t *testing.T) {
	t.Parallel()
	likely := []float32{.1, .9, .1, .6, .6, .4, .4, .3, .9, .2}
	at := -1
	tells := tells(func([]float32) float32 { at++; return likely[at] })
	var got []bool
	for range likely {
		got = append(got, tells(make([]byte, 1024)))
	}
	if want := []bool{false, false, false, false, true, true, true, false, false, false}; !slices.Equal(got, want) {
		t.Errorf("it is a voice %v, want %v", got, want)
	}
}

// The model is there, and takes what comes in pieces of any length.
func TestTheRealOneTakesFrames(t *testing.T) {
	t.Parallel()
	tells := Voices()
	if tells == nil {
		t.Fatal("the model cannot be read")
	}
	for f := range slices.Chunk(pretend.Sound(2*time.Second, 9000), 700) {
		if tells(f) {
			t.Fatal("a square hum is a voice")
		}
	}
}

// A noise that went on for long is over as soon as a short one: what comes next is a new sound.
func TestALongNoiseIsOver(t *testing.T) {
	t.Parallel()
	r := &room{}
	for range 30 * 50 {
		r.hears(pretend.Sound(20*time.Millisecond, pretend.Hush), 3)
	}
	for i := range 20 * 50 {
		r.hears(pretend.Sound(20*time.Millisecond, 900+1500*(i%5)), 1.3)
	}
	frames := 0
	for ; r.loud > 0; frames++ {
		r.hears(pretend.Sound(20*time.Millisecond, pretend.Hush), 1.3)
	}
	if frames > loudest {
		t.Errorf("it is over after %d frames of silence", frames)
	}
}
