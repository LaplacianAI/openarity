package speech

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"testing"
	"time"
)

func TestSoundIsAFile(t *testing.T) {
	t.Parallel()
	b := WAV([]byte{1, 2, 3, 4})
	if len(b) != 48 || string(b[:4]) != "RIFF" || binary.LittleEndian.Uint32(b[4:]) != 40 || string(b[36:40]) != "data" || binary.LittleEndian.Uint32(b[40:]) != 4 || b[44] != 1 {
		t.Errorf("it is % x", b)
	}
	if binary.LittleEndian.Uint32(b[24:]) != Rate {
		t.Errorf("it has %d samples a second", binary.LittleEndian.Uint32(b[24:]))
	}
}

func file(rate int, samples ...int16) []byte {
	b := WAV(nil)
	binary.LittleEndian.PutUint32(b[24:], uint32(rate))
	for _, s := range samples {
		b = binary.LittleEndian.AppendUint16(b, uint16(s))
	}
	return b
}

// slowly gives a few bytes at a time, and an error in place of its end, if there is one.
type slowly struct {
	left []byte
	err  error
}

func (s *slowly) Read(into []byte) (int, error) {
	n := copy(into, s.left[:min(3, len(s.left))])
	if s.left = s.left[n:]; n == 0 {
		return 0, cmp.Or(s.err, io.EOF)
	}
	return n, nil
}

// Whatever rate a voice has, it is said as fast and as high as it was made.
func TestASoundOfAnyRate(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		rate     int
		is, want []int16
	}{
		"as it is":      {24000, []int16{1, -2, 3, 400}, []int16{1, -2, 3, 400}},
		"half as many":  {12000, []int16{0, 100, 200}, []int16{0, 50, 100, 150, 200, 200}},
		"twice as many": {48000, []int16{0, 10, 20, 30, 40, 50}, []int16{0, 20, 40}},
		"two thirds":    {16000, []int16{0, 300, 600}, []int16{0, 200, 400, 600, 600}},
		"one alone":     {24000, []int16{7}, []int16{7}},
		"none":          {24000, nil, nil},
	} {
		sound, rate, err := Unwrap(&slowly{left: file(c.rate, c.is...)})
		if err != nil || rate != c.rate {
			t.Fatalf("%s: %d, %v", name, rate, err)
		}
		var got []int16
		for piece, err := range Pieces(sound, rate, func(err error) error { return err }) {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			for i := 0; i < len(piece); i += 2 {
				got = append(got, int16(binary.LittleEndian.Uint16(piece[i:])))
			}
		}
		if len(got) < len(c.want) || len(got) > len(c.want)+1 || !slices.Equal(got[:len(c.want)], c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func TestWhatIsNoSound(t *testing.T) {
	t.Parallel()
	loud := file(24000, 1, 2)
	eight, floats, two, twice := slices.Clone(loud), slices.Clone(loud), slices.Clone(loud), slices.Clone(loud)
	eight[34], floats[20], two[22] = 8, 3, 2
	copy(twice[12:], "data")
	film := slices.Clone(loud)
	copy(film[8:], "AVI ")
	for name, b := range map[string][]byte{"nothing": nil, "a film": film, "a page": []byte("<html>Sign in to this network</html>"), "half of it": loud[:30], "with eight bits": eight, "with floats": floats, "with two tracks": two, "with no rate": twice} {
		if _, rate, err := Unwrap(bytes.NewReader(b)); !errors.Is(err, ErrNoSound) {
			t.Errorf("%s has %d samples a second (%v)", name, rate, err)
		}
	}
	more := append(slices.Clone(loud[:12]), "LIST\x05\x00\x00\x00abcde\x00"...) // with something before it
	if sound, rate, err := Unwrap(bytes.NewReader(append(more, loud[12:]...))); err != nil || rate != 24000 {
		t.Errorf("%v, %d, %v", sound, rate, err)
	}
	no, told := errors.New("cut"), errors.New("told")
	n := 0
	for piece, err := range Pieces(&slowly{left: make([]byte, 2*Says), err: no}, Says, func(err error) error {
		if !errors.Is(err, no) {
			t.Errorf("why is %v", err)
		}
		return told
	}) {
		if n += len(piece); err != nil && !errors.Is(err, told) {
			t.Error(err)
		} else if err != nil {
			n = -n
		}
	}
	if n != -2*Says {
		t.Errorf("what was there before it was cut is not all: %d bytes", n)
	}
	for range Pieces(bytes.NewReader(make([]byte, 9*Says)), Says, func(err error) error { return err }) { //nolint:errcheck // that is not what this is about
		break // whoever has enough
	}
}

// endless is a sound that never ends.
type endless struct{}

func (endless) Read(into []byte) (int, error) { return len(into), nil }

// Whoever is asked for a sentence may send anything, for ever.
func TestASoundThatDoesNotEnd(t *testing.T) {
	t.Parallel()
	n := 0
	for piece, err := range Pieces(endless{}, Says, func(err error) error { return err }) {
		if err != nil {
			t.Fatal(err)
		}
		n += len(piece)
	}
	if n != int(2*Says*saidMost/time.Second) {
		t.Errorf("it has %d bytes", n)
	}
	for _, rate := range []int{0, 1, 7999, 192001, 1 << 30} {
		if _, _, err := Unwrap(bytes.NewReader(file(rate, 1, 2, 3))); !errors.Is(err, ErrNoSound) {
			t.Errorf("%d samples a second are a sound: %v", rate, err)
		}
	}
}
