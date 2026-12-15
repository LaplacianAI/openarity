package agent

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// A provider that counts twice the character estimate, and a system prompt
// that takes most of the threshold: a compaction can never get far under it.
// The run compacts, then waits for its input to grow a quarter of the
// threshold before it compacts for tokens again, never on two steps running.
func TestARunNearItsThresholdCompactsOnceNotEveryStep(t *testing.T) {
	const threshold = 20_000
	r := rig(Compaction{AfterInputTokens: threshold, KeepTokens: 1_000})
	r.model.perToken = 2
	system := []Content{{Type: ContentText, Text: strings.Repeat("s", 36_000)}} // 18,000 measured
	msgs := conversation(2, func(int) string { return strings.Repeat("r", 4_000) })

	compactedAt := []int{}
	const steps = 24
	for step := range steps {
		id := fmt.Sprintf("step_%d", step)
		msgs = append(msgs, called(id, "read_file"), result(id, strings.Repeat("r", 4_000))) // 2,000 measured
		before := len(r.compacted())
		if _, err := r.client.Complete(t.Context(), Request{System: system, Messages: msgs}); err != nil {
			t.Fatalf("step %d: %v", step, err)
		}
		if len(r.compacted()) > before {
			compactedAt = append(compactedAt, step)
		}
	}

	if len(compactedAt) == 0 {
		t.Fatal("never compacted, want it to once over the threshold")
	}
	for i := 1; i < len(compactedAt); i++ {
		if compactedAt[i]-compactedAt[i-1] < 2 {
			t.Fatalf("compacted at steps %v: twice running, want a quarter of the threshold's growth between", compactedAt)
		}
	}
	if len(compactedAt) > steps/2 {
		t.Errorf("compacted %d times in %d steps (%v), want under half", len(compactedAt), steps, compactedAt)
	}
}

// A compaction reports what the next request reads in the provider's tokens,
// not in the character estimate's: with a provider that counts twice the
// estimate, and with one that also counts input no estimate sees (an image),
// which the compaction leaves in.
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
			reqs := r.model.requests()
			last := reqs[len(reqs)-1]
			read := int(tc.perToken*float64(charTokens(last, last.Messages))) + tc.unseen
			if got := events[0].After; got < read*9/10 || got > read*11/10 {
				t.Errorf("the compaction said %d after, the next request read %d; want within a tenth", got, read)
			}
		})
	}
}

// The latest KeepTokens are kept in the provider's tokens: at two measured
// tokens a character-estimated one, half the characters.
func TestTheKeptPartIsKeepTokensAsTheProviderCounts(t *testing.T) {
	c := &compactingClient{cfg: Compaction{KeepTokens: 1000}, scale: 2}
	msgs := conversation(6, func(int) string { return strings.Repeat("z", 1600) }) // 400 estimated, 800 measured

	kept := c.scaled(tokensOf(msgs[c.keepFrom(msgs):]))

	if kept < 1000 || kept > 1000+800+100 {
		t.Fatalf("kept %d measured tokens, want just over 1000", kept)
	}
}

// The scale is 1 until a call reports its input, the first call's whole
// ratio until a second call measures what it added, and held between
// scaleMin and scaleMax however odd a report is.
func TestTheScaleComesFromWhatACallAdded(t *testing.T) {
	first := Request{Messages: []Message{say(RoleUser, strings.Repeat("x", 4_000))}} // 1,000 estimated
	second := Request{Messages: append(slices.Clone(first.Messages), say(RoleAssistant, strings.Repeat("y", 4_000)))}
	for _, tc := range []struct {
		name          string
		first, second int
		want          float64
	}{
		{"no input reported", 0, 0, 1},
		{"one call, its whole ratio", 3_000, 0, 3},
		{"what the second added", 9_000, 11_000, 2},
		{"far over", 1_000, 101_000, scaleMax},
		{"far under", 1_000, 1_010, scaleMin},
		{"a smaller second report keeps the first", 3_000, 2_000, 3},
	} {
		c := newCompactingClient(nil, Compaction{AfterInputTokens: 1}, &compactHandle{}, nil, nil)
		c.measured(tc.first, first)
		if tc.second > 0 {
			c.measured(tc.second, second)
		}
		if c.scale != tc.want {
			t.Errorf("%s: scale %v, want %v", tc.name, c.scale, tc.want)
		}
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
		if _, err := r.client.Complete(t.Context(), Request{System: system, Messages: msgs}); err != nil {
			t.Fatal(err)
		}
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

// What a compaction left is its estimate until the first call after it
// reports, and that call's measured input after: the wait is counted from
// what was really sent, not from the estimate.
func TestTheFirstCallAfterACompactionMeasuresWhatItLeft(t *testing.T) {
	c := newCompactingClient(nil, Compaction{AfterInputTokens: 1}, &compactHandle{}, nil, nil)
	c.left = 4_000 // a compaction's estimate
	sent := Request{Messages: []Message{say(RoleUser, "x")}}

	c.measured(5_000, sent)
	c.measured(6_000, Request{Messages: append(slices.Clone(sent.Messages), say(RoleAssistant, "y"))})

	if c.left != 5_000 || !c.leftMeasured {
		t.Errorf("left %d (measured %v), want the first call's 5000", c.left, c.leftMeasured)
	}
}
