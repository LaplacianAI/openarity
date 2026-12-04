package sandbox_test

import (
	"errors"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
)

// The end is kept, without the line the cut lands in unless it is the only
// one, whatever line breaks end it; output short of the cut is all kept.
func TestReadTailKeepsTheEnd(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 100)
	cases := map[string]struct{ in, want string }{
		"short":                  {"first\nsecond\n", "first\nsecond"},
		"cut in a line":          {long + "\nthe reason\n", "the reason"},
		"one line":               {long + "the reason", strings.Repeat("x", 54) + "the reason"},
		"one line and a newline": {long + "the reason\n", strings.Repeat("x", 53) + "the reason"},
		"invalid bytes":          {"ok\xff\xfeend\n", "ok\uFFFDend"},
		"a rune the cut splits":  {"é" + strings.Repeat("x", 63), "\uFFFD" + strings.Repeat("x", 63)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// One byte a read, so the cut is made as it streams in.
			got, err := sandbox.ReadTail(iotest.OneByteReader(strings.NewReader(c.in)), 64)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Fatalf("ReadTail = %q, want %q", got, c.want)
			}
		})
	}
}

func TestReadTailSaysAReadThatFails(t *testing.T) {
	t.Parallel()
	boom := errors.New("reset")
	if _, err := sandbox.ReadTail(iotest.ErrReader(boom), 64); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}
