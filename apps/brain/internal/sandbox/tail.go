package sandbox

import (
	"errors"
	"io"
	"strings"
	"unicode"
)

// ExitOutputBytes bounds the output a provider reads of an exited command:
// its end, which says why. The keeper blanks the room's secrets in it and
// keeps only its last few KiB, so a secret this cut would split is still
// whole when it is blanked, and the keeper's own cut lands far from this one.
const ExitOutputBytes = 16 << 10

// ReadTail reads r to its end and returns about its last limit bytes, as
// valid UTF-8 (a byte that is not, a rune the cut split among them, becomes
// U+FFFD), trimmed. When it had to cut, the line the cut landed in goes,
// unless it is the only one: a secret split there could not be blanked.
func ReadTail(r io.Reader, limit int) (string, error) {
	var buf []byte
	chunk := make([]byte, 32<<10)
	cut := false
	for {
		n, err := r.Read(chunk)
		buf = append(buf, chunk[:n]...)
		if len(buf) > limit {
			cut = true
			if len(buf) > 2*limit {
				buf = append(buf[:0], buf[len(buf)-limit:]...)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
	}
	text := strings.TrimRightFunc(strings.ToValidUTF8(string(buf[max(0, len(buf)-limit):]), "\uFFFD"), unicode.IsSpace)
	if cut {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
	}
	return strings.TrimSpace(text), nil
}
