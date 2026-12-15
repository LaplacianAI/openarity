package agent

import (
	"math"
	"strings"
	"testing"
)

// The scale is 1 until a call reports its input, the first call's whole
// ratio until a later call adds enough to measure, then the median of the
// latest measures; held between scaleMin and scaleMax however odd a report.
func TestTheScaleComesFromWhatCallsAdded(t *testing.T) {
	grown := func(n int, by string) Request {
		msgs := []Message{say(RoleUser, strings.Repeat("x", 4_000))} // 1,000 estimated
		for range n {
			msgs = append(msgs, say(RoleAssistant, strings.Repeat(by, 4_000))) // 1,000 more each
		}
		return Request{Messages: msgs}
	}
	adding := func(n int) Request { // the first request and n estimated tokens more
		return Request{Messages: append(grown(0, "y").Messages, say(RoleAssistant, strings.Repeat("z", n*charsPerToken)))}
	}
	type call struct {
		input int
		sent  Request
	}
	for _, tc := range []struct {
		name  string
		calls []call
		want  float64
	}{
		{"no call", nil, 1},
		{"no input reported", []call{{0, grown(0, "y")}}, 1},
		{"a negative report", []call{{-5, grown(0, "y")}}, 1},
		{"one call, its whole ratio", []call{{3_000, grown(0, "y")}}, 3},
		{"what the second added", []call{{9_000, grown(0, "y")}, {11_000, grown(1, "y")}}, 2},
		{"too little added to measure", []call{{3_000, grown(0, "y")}, {3_400, Request{Messages: append(grown(0, "y").Messages, say(RoleAssistant, "short"))}}}, 3},
		{"just too little added: 249", []call{{3_000, grown(0, "y")}, {3_498, adding(249)}}, 3},
		{"just enough added: 250", []call{{3_000, grown(0, "y")}, {3_500, adding(250)}}, 2},
		{"far over", []call{{1_000, grown(0, "y")}, {101_000, grown(1, "y")}}, scaleMax},
		{"far under", []call{{1_000, grown(0, "y")}, {1_010, grown(1, "y")}}, scaleMin},
		{"a smaller second report keeps the first", []call{{3_000, grown(0, "y")}, {2_000, grown(1, "y")}}, 3},
		{"two measures, their mean", []call{{1_000, grown(0, "y")}, {3_000, grown(1, "y")}, {6_000, grown(2, "y")}}, 2.5},
		{"early odd reports, out of the latest three", []call{
			{1_000, grown(0, "y")},
			{11_000, grown(1, "y")}, // ten a token, three times: all of them would give 4
			{21_000, grown(2, "y")},
			{31_000, grown(3, "y")},
			{33_000, grown(4, "y")},
			{35_000, grown(5, "y")},
		}, 2},
		{"the median of the latest, not one odd report", []call{
			{1_000, grown(0, "y")},
			{3_000, grown(1, "y")},
			{5_000, grown(2, "y")},
			{15_000, grown(3, "y")}, // added ten a token: the latest, and odd
		}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var m tokenMeter
			for _, c := range tc.calls {
				m.observe(c.input, c.sent)
			}
			if got := m.scale(); math.Abs(got-tc.want) > 1e-9 {
				t.Errorf("scale %v, want %v", got, tc.want)
			}
		})
	}
}

// The wait ends past a quarter of the threshold's growth over what the last
// compaction left, and not at it.
func TestTheWaitEndsPastAQuarterOfTheThreshold(t *testing.T) {
	m := tokenMeter{left: 10_000, leftMeasured: true}
	if !m.waiting(15_000, 20_000) {
		t.Error("at a quarter of the threshold's growth it does not wait")
	}
	if m.waiting(15_001, 20_000) {
		t.Error("past a quarter of the threshold's growth it still waits")
	}
}

// What a compaction left is its estimate until the first call after it
// reports, and that call's measured input after: the wait is counted from
// what was really sent.
func TestTheFirstCallAfterACompactionMeasuresWhatItLeft(t *testing.T) {
	var m tokenMeter
	m.compacted(4_000)
	sent := Request{Messages: []Message{say(RoleUser, "x")}}

	m.observe(5_000, sent)
	m.observe(6_000, Request{Messages: append(sent.Messages, say(RoleAssistant, "y"))})

	if m.left != 5_000 || !m.leftMeasured {
		t.Errorf("left %d (measured %v), want the first call's 5000", m.left, m.leftMeasured)
	}
}

// A compaction drops the base, which measured the view before it, and
// starts the wait from what it left.
func TestACompactionDropsTheBaseAndStartsTheWait(t *testing.T) {
	m := tokenMeter{base: 30_000, baseLen: 12}

	m.compacted(9_000)

	if m.base != 0 || m.baseLen != 0 || m.left != 9_000 || m.leftMeasured {
		t.Errorf("meter %+v, want no base and a wait from 9000, unmeasured", m)
	}
}

// The first call's whole ratio is set once: a later first-of-its-view call
// (after a compaction dropped the base) does not replace it.
func TestTheFirstCallsRatioIsSetOnce(t *testing.T) {
	var m tokenMeter
	sent := Request{Messages: []Message{say(RoleUser, strings.Repeat("x", 4_000))}} // 1,000 estimated

	m.observe(3_000, sent)
	m.compacted(1_000)
	m.observe(1_500, sent)

	if math.Abs(m.whole-3) > 1e-9 || math.Abs(m.scale()-3) > 1e-9 {
		t.Errorf("whole %v, scale %v; want the first call's 3", m.whole, m.scale())
	}
}

// A conversation that no longer starts the same drops the base and the wait,
// and keeps the scale: that is the model's and the content's.
func TestForgettingKeepsTheScale(t *testing.T) {
	m := tokenMeter{base: 30_000, baseLen: 12, samples: []float64{2, 2.5}, whole: 3, left: 9_000, leftMeasured: true}

	m.forget()

	if m.base != 0 || m.baseLen != 0 || m.left != 0 || m.leftMeasured {
		t.Errorf("meter %+v, want no base and no wait", m)
	}
	if len(m.samples) != 2 || m.whole != 3 {
		t.Errorf("meter %+v, want the samples and the first call's ratio kept", m)
	}
}
