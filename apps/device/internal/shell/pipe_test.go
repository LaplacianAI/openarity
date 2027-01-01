package shell

import (
	"slices"
	"testing"
)

// A window draws slower than things change, and needs the newest alone. But it waits to hear that it went quiet, so
// that is told also where they are back by then.
func TestTheWindowHearsThatTheyQuit(t *testing.T) {
	t.Parallel()
	d := drawn{more: make(chan struct{}, 1)}
	for _, now := range []Shows{{Lost: true}, {}, {Left: LeftQuiet, Lost: true}, {Left: LeftQuiet}, {Lost: true}, {May: true}} {
		d.adds(now)
	}
	var told []Left
	last := Shows{}
	for now, is := d.next(); is; now, is = d.next() {
		if last = now; now.Lost {
			t.Errorf("it is told what is over: %+v", now)
		}
		told = append(told, now.Left)
	}
	if !slices.Equal(told, []Left{"", LeftQuiet, ""}) || !last.May {
		t.Errorf("it is told %q, and %+v last", told, last)
	}
	select {
	case <-d.more:
	default:
		t.Error("nobody is told that there is something")
	}
}
