package store

import (
	"testing"
	"time"
)

// The chat's stop line names the stopper, or someone in the team, and each
// count in its own form; runs it could not ask are said to be at work.
func TestTheStopLineSaysWhatWasDone(t *testing.T) {
	t.Parallel()
	const tail = "; nothing more will be handed over."
	for _, c := range []struct {
		who             string
		asked, couldNot int
		refused         int64
		want            string
	}{
		{"", 0, 0, 0, "Stopped by someone in the team: nothing was left at work" + tail},
		{"Priya", 1, 0, 0, "Stopped by Priya: 1 run in this chain was asked to stop" + tail},
		{"Priya", 0, 0, 1, "Stopped by Priya: 1 hand-over on its way was called off" + tail},
		{"Priya", 2, 0, 3, "Stopped by Priya: 2 runs in this chain were asked to stop, and 3 hand-overs on their way were called off" + tail},
		{"Priya", 0, 1, 0, "Stopped by Priya: 1 run in this chain could not be asked to stop (say stop again to retry)" + tail},
		{"Priya", 1, 1, 2, "Stopped by Priya: 1 run in this chain was asked to stop, and 1 run could not be asked to stop (say stop again to retry), and 2 hand-overs on their way were called off" + tail},
		{"Priya", 2, 3, 0, "Stopped by Priya: 2 runs in this chain were asked to stop, and 3 runs could not be asked to stop (say stop again to retry)" + tail},
	} {
		if got := StoppedChainLine(c.who, c.asked, c.couldNot, c.refused); got != c.want {
			t.Errorf("StoppedChainLine(%q, %d, %d, %d) =\n %q\nwant\n %q", c.who, c.asked, c.couldNot, c.refused, got, c.want)
		}
	}
}

// A committed stop is bounded by the store's option, or by the default when
// none was given, or one of zero or less: a bound already over would leave
// every stop part-way and untold.
func TestAStopsFinishBoundFallsBackToTheDefault(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		opts []Option
		want time.Duration
	}{
		{"none given", nil, defaultStopFinishWithin},
		{"given", []Option{WithStopFinishWithin(time.Second)}, time.Second},
		{"zero", []Option{WithStopFinishWithin(0)}, defaultStopFinishWithin},
		{"negative", []Option{WithStopFinishWithin(-time.Second)}, defaultStopFinishWithin},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := &Store{}
			for _, opt := range c.opts {
				opt(s)
			}
			if got := s.finishStopWithin(); got != c.want {
				t.Errorf("bound %v, want %v", got, c.want)
			}
		})
	}
}
