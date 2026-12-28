package speech

import "encoding/binary"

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
