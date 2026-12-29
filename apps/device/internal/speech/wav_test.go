package speech

import (
	"encoding/binary"
	"testing"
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
