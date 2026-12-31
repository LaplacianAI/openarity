package speech

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"iter"
	"time"
)

// WAV is some sound as a file, which all ears take.
func WAV(sound []byte) []byte {
	b := make([]byte, 0, len(sound)+44)
	b = append(b, "RIFF"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(36+len(sound))) //nolint:gosec // half a minute at most
	b = append(b, "WAVEfmt "...)
	b = binary.LittleEndian.AppendUint32(b, 16)
	b = binary.LittleEndian.AppendUint16(b, 1) // as it is
	b = binary.LittleEndian.AppendUint16(b, 1) // one track
	b = binary.LittleEndian.AppendUint32(b, Rate)
	b = binary.LittleEndian.AppendUint32(b, 2*Rate)
	b = binary.LittleEndian.AppendUint16(b, 2)
	b = binary.LittleEndian.AppendUint16(b, 16)
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(sound))) //nolint:gosec // as above
	return append(b, sound...)
}

// ErrNoSound is that something is no sound, or none that is known here.
var ErrNoSound = errors.New("that is no sound")

// Unwrap is the sound in a file, as it comes, and how many samples a second it has. Each of
// them has 16 bits, and there is one track. What is no file (WAV) is an error.
func Unwrap(r io.Reader) (sound io.Reader, rate int, err error) {
	head := make([]byte, 12)
	if _, err := io.ReadFull(r, head); err != nil || string(head[:4]) != "RIFF" || string(head[8:]) != "WAVE" {
		return nil, 0, ErrNoSound
	}
	for {
		part := make([]byte, 8)
		if _, err := io.ReadFull(r, part); err != nil {
			return nil, 0, ErrNoSound
		}
		size := int64(binary.LittleEndian.Uint32(part[4:]))
		switch string(part[:4]) {
		case "data": // its size may be a guess, where the file is still made
			if rate == 0 {
				return nil, 0, ErrNoSound
			}
			return r, rate, nil
		case "fmt ":
			is := make([]byte, 16)
			if _, err := io.ReadFull(r, is); err != nil || size < 16 {
				return nil, 0, ErrNoSound
			}
			how, tracks, bits := binary.LittleEndian.Uint16(is), binary.LittleEndian.Uint16(is[2:]), binary.LittleEndian.Uint16(is[14:])
			if how != 1 && how != 0xFFFE || tracks != 1 || bits != 16 { // as it is, said in one of two ways
				return nil, 0, ErrNoSound
			}
			rate, size = int(binary.LittleEndian.Uint32(is[4:])), size-16
			if rate < 8000 || rate > 192000 { // which nobody speaks in
				return nil, 0, ErrNoSound
			}
		}
		if _, err := io.CopyN(io.Discard, r, size+size%2); err != nil {
			return nil, 0, ErrNoSound
		}
	}
}

// saidMost is how long what is said may be at most: a sentence takes a sixth of that.
const saidMost = 2 * time.Minute

// Pieces is some sound of so many samples a second as what is said has (Says), a piece at a
// time as it comes, and no more than saidMost of it. why makes something else of an error in
// between.
func Pieces(r io.Reader, rate int, why func(error) error) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		from := bufio.NewReader(r)
		next := func() (float64, error) {
			var b [2]byte
			_, err := io.ReadFull(from, b[:])
			if errors.Is(err, io.ErrUnexpectedEOF) {
				err = io.EOF
			}
			return float64(int16(binary.LittleEndian.Uint16(b[:]))), err //nolint:gosec // it is one, by its bits
		}
		piece := make([]byte, 0, pieceOf)
		a, err := next() // this sample, and b the one after it
		b, over := a, false
		if err == nil {
			if b, err = next(); err != nil {
				b, over = a, true
			}
		}
		for at, left := 0.0, int(Says*saidMost/time.Second); left > 0 && (err == nil || over && errors.Is(err, io.EOF)); at, left = at+float64(rate)/Says, left-1 {
			for ; at >= 1 && !over; at-- {
				a = b
				if b, err = next(); err != nil {
					b, over = a, true
				}
			}
			if at >= 1 {
				break
			}
			piece = binary.LittleEndian.AppendUint16(piece, uint16(int16(a+(b-a)*at))) //nolint:gosec // it is one, by its bits
			if len(piece) == cap(piece) {
				if !yield(piece, nil) {
					return
				}
				piece = make([]byte, 0, pieceOf)
			}
		}
		if len(piece) > 0 && !yield(piece, nil) {
			return
		}
		if err != nil && !errors.Is(err, io.EOF) {
			yield(nil, why(err))
		}
	}
}

const pieceOf = 2 * Says / 10 // a tenth of a second
