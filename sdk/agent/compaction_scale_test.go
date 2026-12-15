package agent

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
)

// streamed answers a stream with the scripted answer, its usage on the final
// event, as a provider that streams does.
type streamed struct{ *scripted }

func (s streamed) Stream(ctx context.Context, req Request) (Stream, error) {
	resp, err := s.Complete(ctx, req)
	if err != nil {
		return nil, err
	}
	return &lateStream{events: []StreamEvent{{Final: &resp}}}, nil
}

// ask sends req through c the way the run does, completed or streamed.
func ask(t *testing.T, c *compactingClient, req Request, stream bool) {
	t.Helper()
	if !stream {
		if _, err := c.Complete(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		return
	}
	s, err := c.Stream(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	for s.Next() {
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
}

// A provider that counts about twice the character estimate, and a system
// prompt that takes most of the threshold: a compaction can never get far
// under it. Each step adds about 2,000 measured tokens and the wait is a
// quarter of the threshold, 5,000, so compactions come three steps apart at
// the least, completed or streamed.
func TestARunNearItsThresholdCompactsOnceNotEveryStep(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("streamed %v", stream), func(t *testing.T) {
			const threshold = 20_000
			r := rig(Compaction{AfterInputTokens: threshold, KeepTokens: 1_000})
			r.model.perToken = 2
			r.client.inner = streamed{r.model}
			system := []Content{{Type: ContentText, Text: strings.Repeat("s", 36_000)}}
			msgs := conversation(2, func(int) string { return strings.Repeat("r", 4_000) })

			var at []int
			const steps = 24
			for step := range steps {
				id := fmt.Sprintf("step_%d", step)
				msgs = append(msgs, called(id, "read_file"), result(id, strings.Repeat("r", 4_000)))
				before := len(r.compacted())
				ask(t, r.client, Request{System: system, Messages: msgs}, stream)
				if len(r.compacted()) > before {
					at = append(at, step)
				}
			}

			if len(at) < 2 {
				t.Fatalf("compacted at steps %v, want over and over as it grows", at)
			}
			for i := 1; i < len(at); i++ {
				if at[i]-at[i-1] < 3 {
					t.Fatalf("compacted at steps %v: want three steps apart at the least", at)
				}
			}
		})
	}
}

// A compaction reports what the next request reads as the provider counts
// it: with a provider that counts twice the estimate, and with one that also
// counts input no estimate sees (an image), which the compaction leaves in.
func TestACompactionsAfterIsWhatTheNextRequestReads(t *testing.T) {
	for _, tc := range []struct {
		name     string
		perToken float64
		unseen   int
	}{
		{"twice the estimate", 2, 0},
		{"input no estimate sees", 1, 8_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := rig(Compaction{AfterInputTokens: 20_000, KeepTokens: 1_000})
			r.model.perToken, r.model.unseen = tc.perToken, tc.unseen
			n := 0 // one call a step, as a run grows
			more := func() []Message {
				n++
				id := fmt.Sprintf("more_%d", n)
				return []Message{called(id, "read_file"), result(id, strings.Repeat("d", 8_000))}
			}
			msgs := append([]Message{say(RoleUser, "review the pull request")}, more()...)
			r.send(t, msgs) // measured: the base, then each step what it added
			for len(r.compacted()) == 0 && len(msgs) < 200 {
				msgs = append(msgs, more()...)
				r.send(t, msgs)
			}

			events := r.compacted()
			if len(events) != 1 {
				t.Fatalf("compacted %d times, want once", len(events))
			}
			read := r.model.reported[len(r.model.reported)-1]
			if got := events[0].After; got < read*9/10 || got > read*11/10 {
				t.Errorf("the compaction said %d after, the next request read %d; want within a tenth", got, read)
			}
		})
	}
}

// The latest KeepTokens are kept as the provider counts: at two measured
// tokens a character-estimated one, half the characters.
func TestTheKeptPartIsKeepTokensAsTheProviderCounts(t *testing.T) {
	c := newCompactingClient(nil, Compaction{KeepTokens: 1000}, &compactHandle{}, nil, nil)
	c.meter.samples = []float64{2}
	msgs := conversation(6, func(int) string { return strings.Repeat("z", 1600) }) // 400 estimated, 800 measured

	kept := c.meter.scaled(tokensOf(msgs[c.keepFrom(msgs):]))

	if kept < 1000 || kept > 1000+800+100 {
		t.Fatalf("kept %d measured tokens, want just over 1000", kept)
	}
}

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
		{"far over", []call{{1_000, grown(0, "y")}, {101_000, grown(1, "y")}}, scaleMax},
		{"far under", []call{{1_000, grown(0, "y")}, {1_010, grown(1, "y")}}, scaleMin},
		{"a smaller second report keeps the first", []call{{3_000, grown(0, "y")}, {2_000, grown(1, "y")}}, 3},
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

// A call that reports no input between two that do leaves the base it had:
// the run still compacts when its input crosses the threshold.
func TestACallThatReportsNoInputLeavesTheBase(t *testing.T) {
	r := rig(Compaction{AfterInputTokens: 20_000, KeepTokens: 1_000})
	r.model.perToken = 2
	msgs := conversation(2, func(int) string { return strings.Repeat("d", 8_000) })
	r.send(t, msgs) // measured
	r.model.silent = 1
	msgs = append(msgs, conversation(1, func(int) string { return strings.Repeat("d", 8_000) })[1:]...)
	r.send(t, msgs) // reports nothing
	if n := len(r.compacted()); n != 0 {
		t.Fatalf("compacted %d times under the threshold", n)
	}

	msgs = append(msgs, conversation(2, func(int) string { return strings.Repeat("d", 8_000) })[1:]...)
	r.send(t, msgs)

	if n := len(r.compacted()); n != 1 {
		t.Fatalf("compacted %d times past the threshold after a silent call, want once", n)
	}
}

// The wait after a compaction is for tokens only: a request refused as too
// long, and one asked for, compact at once.
func TestAnOverflowAndAnAskCompactDuringTheWait(t *testing.T) {
	r := rig(Compaction{AfterInputTokens: 20_000, KeepTokens: 1_000})
	r.model.perToken = 2
	system := []Content{{Type: ContentText, Text: strings.Repeat("s", 36_000)}}
	msgs := conversation(6, func(int) string { return strings.Repeat("r", 4_000) })
	send := func() {
		t.Helper()
		ask(t, r.client, Request{System: system, Messages: msgs}, false)
	}
	send() // measured: the scale is 2, so the next request is over
	msgs = append(msgs, called("c8", "read_file"), result("c8", strings.Repeat("r", 4_000)))
	send()
	if n := len(r.compacted()); n != 1 {
		t.Fatalf("compacted %d times, want once over the threshold", n)
	}

	msgs = append(msgs, called("c9", "read_file"), result("c9", strings.Repeat("r", 4_000)))
	r.model.refuse = 1
	send()
	if e := r.compacted(); len(e) != 2 || e[1].Reason != "overflow" {
		t.Fatalf("compactions %+v, want an overflow one during the wait", e)
	}

	msgs = append(msgs, called("c10", "read_file"), result("c10", strings.Repeat("r", 4_000)))
	r.handle.force.Store(true)
	send()
	if e := r.compacted(); len(e) != 3 || e[2].Reason != "asked" {
		t.Fatalf("compactions %+v, want an asked one during the wait", e)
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

// A conversation that no longer starts the same forgets the last compaction:
// its next compaction for tokens does not wait after one it never had.
func TestARewrittenConversationForgetsTheWait(t *testing.T) {
	r := rig(Compaction{AfterInputTokens: 20_000, KeepTokens: 1_000})
	r.model.perToken = 2
	msgs := conversation(1, func(int) string { return strings.Repeat("r", 8_000) })
	r.send(t, msgs)
	for len(r.compacted()) == 0 && len(msgs) < 200 {
		msgs = append(msgs, conversation(1, func(int) string { return strings.Repeat("r", 8_000) })[1:]...)
		r.send(t, msgs)
	}
	if r.client.meter.left == 0 {
		t.Fatal("no compaction to forget: want one over the threshold")
	}

	other := conversation(1, func(int) string { return "small" })
	other[0] = say(RoleUser, "a different task")
	r.send(t, other)

	if r.client.meter.left != 0 {
		t.Errorf("left %d after the conversation changed, want it forgotten", r.client.meter.left)
	}
}
