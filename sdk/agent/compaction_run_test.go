package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// bigResult is a tool result of 8,000 characters, 2,000 estimated tokens.
func bigResult(int) string { return strings.Repeat("d", 8_000) }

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
				return []Message{called(id, "read_file"), result(id, bigResult(0))}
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
	const oneResult = 800 // measured: 400 estimated at a scale of 2
	msgs := conversation(6, func(int) string { return strings.Repeat("z", 1600) })

	kept := c.meter.scaled(tokensOf(msgs[c.keepFrom(msgs):]))

	// Over KeepTokens by at most the result that crossed it and its call.
	if kept < 1000 || kept > 1000+oneResult+100 {
		t.Fatalf("kept %d measured tokens, want just over 1000", kept)
	}
}

// A call that reports no input between two that do leaves the base it had:
// the run still compacts when its input crosses the threshold.
func TestACallThatReportsNoInputLeavesTheBase(t *testing.T) {
	r := rig(Compaction{AfterInputTokens: 20_000, KeepTokens: 1_000})
	r.model.perToken = 2
	msgs := conversation(2, bigResult)
	r.send(t, msgs) // measured
	base := r.client.meter
	r.model.silent = 1
	msgs = append(msgs, conversation(1, bigResult)[1:]...)
	r.send(t, msgs) // reports nothing
	if n := len(r.compacted()); n != 0 {
		t.Fatalf("compacted %d times under the threshold", n)
	}
	if got := r.client.meter; got.base != base.base || got.baseLen != base.baseLen {
		t.Fatalf("the silent call moved the base from %d over %d to %d over %d",
			base.base, base.baseLen, got.base, got.baseLen)
	}

	msgs = append(msgs, conversation(2, bigResult)[1:]...)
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

// brokenOff is a stream that ends without its final event: what it read is
// never reported.
type brokenOff struct{ *scripted }

func (b brokenOff) Stream(_ context.Context, req Request) (Stream, error) {
	b.mu.Lock()
	b.sent = append(b.sent, req)
	b.mu.Unlock()
	return &lateStream{events: []StreamEvent{{Text: "par"}}}, nil
}

// A stream that breaks off before its end reports nothing, and leaves the
// base the last call measured.
func TestAStreamThatBreaksOffLeavesTheBase(t *testing.T) {
	r := rig(Compaction{AfterInputTokens: 20_000})
	r.model.perToken = 2
	msgs := conversation(2, func(int) string { return strings.Repeat("d", 4_000) })
	r.send(t, msgs)
	before := r.client.meter

	r.client.inner = brokenOff{r.model}
	ask(t, r.client, Request{Messages: append(msgs, say(RoleUser, "and?"))}, true)

	if got := r.client.meter; got.base != before.base || got.baseLen != before.baseLen || len(got.samples) != len(before.samples) {
		t.Errorf("meter %+v after a broken-off stream, want it as it was: %+v", got, before)
	}
}

// A stream past the threshold compacts first, then breaks off: what the
// compaction left stays its estimate, unmeasured, and no sample is taken.
func TestAStreamPastTheThresholdThatBreaksOffMeasuresNothing(t *testing.T) {
	r := rig(Compaction{AfterInputTokens: 20_000, KeepTokens: 1_000})
	r.model.perToken = 2
	msgs := conversation(1, bigResult)
	r.send(t, msgs)
	for range 2 {
		msgs = append(msgs, conversation(1, bigResult)[1:]...)
		r.send(t, msgs)
	}
	samples := slices.Clone(r.client.meter.samples)

	r.client.inner = brokenOff{r.model}
	msgs = append(msgs, conversation(4, bigResult)[1:]...)
	ask(t, r.client, Request{Messages: msgs}, true)

	e := r.compacted()
	if len(e) != 1 {
		t.Fatalf("compactions %+v, want one before the stream", e)
	}
	if m := r.client.meter; m.baseLen != 0 || m.left != e[0].After || m.leftMeasured || !slices.Equal(m.samples, samples) {
		t.Errorf("meter %+v, want no base, the wait from %d unmeasured, samples %v", m, e[0].After, samples)
	}
}

// CompactNow compacts during the wait, even before the first call after the
// last compaction has measured what it left.
func TestCompactNowBeforeTheWaitIsMeasured(t *testing.T) {
	r := rig(Compaction{AfterInputTokens: 20_000, KeepTokens: 1_000})
	r.model.perToken = 2
	msgs := conversation(1, func(int) string { return strings.Repeat("r", 8_000) })
	r.send(t, msgs)
	for len(r.compacted()) == 0 && len(msgs) < 200 {
		msgs = append(msgs, conversation(1, func(int) string { return strings.Repeat("r", 8_000) })[1:]...)
		r.model.silent = 1 // the call after a compaction reports nothing
		r.send(t, msgs)
	}
	if len(r.compacted()) != 1 || r.client.meter.leftMeasured {
		t.Fatalf("compactions %d, left measured %v; want one, unmeasured", len(r.compacted()), r.client.meter.leftMeasured)
	}

	r.handle.force.Store(true)
	r.send(t, append(msgs, say(RoleUser, "now")))

	if e := r.compacted(); len(e) != 2 || e[1].Reason != "asked" {
		t.Fatalf("compactions %+v, want an asked one", e)
	}
}

// The wait is for tokens only: past the message count, a run compacts during
// it.
func TestTooManyMessagesCompactDuringTheWait(t *testing.T) {
	r := rig(Compaction{AfterInputTokens: 20_000, AfterMessages: 20, KeepTokens: 1_000})
	r.model.perToken = 2
	system := []Content{{Type: ContentText, Text: strings.Repeat("s", 36_000)}}
	msgs := conversation(2, func(int) string { return strings.Repeat("r", 4_000) })
	send := func() { ask(t, r.client, Request{System: system, Messages: msgs}, false) }
	send()
	for len(r.compacted()) == 0 && len(msgs) < 200 {
		msgs = append(msgs, called("big", "read_file"), result("big", strings.Repeat("r", 4_000)))
		send()
	}
	if e := r.compacted(); len(e) != 1 || e[0].Reason != "tokens" {
		t.Fatalf("compactions %+v, want one for tokens", e)
	}

	for i := 0; len(r.compacted()) == 1 && i < 40; i++ {
		id := fmt.Sprintf("small_%d", i)
		msgs = append(msgs, called(id, "read_file"), result(id, "ok")) // a few tokens each: still waiting
		send()
	}

	e := r.compacted()
	if len(e) != 2 || e[1].Reason != "messages" {
		t.Fatalf("compactions %+v, want the second for messages, within the wait for tokens", e)
	}
}

// A summary that fails having cleared nothing leaves the view as it was, so
// the base still measures it and no wait starts.
func TestAFailedSummaryThatClearedNothingKeepsTheBase(t *testing.T) {
	r := rig(Compaction{AfterMessages: 1_000, KeepTokens: 10})
	r.model.perToken = 2
	r.model.fail = errors.New("the model is down")
	msgs := conversation(4, func(int) string { return "small" }) // under clearOver: nothing to clear
	r.send(t, msgs)
	before := r.client.meter
	if before.baseLen == 0 {
		t.Fatal("no base measured")
	}

	r.client.compact(t.Context(), Request{Messages: msgs}, "asked")

	e := r.compacted()
	if len(e) != 1 || e[0].Err == "" || e[0].Cleared != 0 {
		t.Fatalf("compactions %+v, want one failed summary that cleared nothing", e)
	}
	if got := r.client.meter; got.base != before.base || got.baseLen != before.baseLen || got.left != 0 {
		t.Errorf("meter %+v, want the base kept (%d over %d) and no wait", got, before.base, before.baseLen)
	}
}

// A clearing that is enough on its own drops the base, which measured the
// view before it, and starts the wait from what it left.
func TestAClearingDropsTheBase(t *testing.T) {
	r := rig(Compaction{AfterInputTokens: 20_000, KeepTokens: 1_000})
	r.model.perToken = 2
	msgs := conversation(4, bigResult)
	r.send(t, msgs)
	if r.client.meter.baseLen == 0 {
		t.Fatal("no base measured")
	}

	r.client.compact(t.Context(), Request{Messages: msgs}, "tokens")

	e := r.compacted()
	if len(e) != 1 || e[0].Cleared == 0 || e[0].Folded != 0 {
		t.Fatalf("compactions %+v, want one clearing alone", e)
	}
	if m := r.client.meter; m.base != 0 || m.baseLen != 0 || m.left != e[0].After || m.leftMeasured {
		t.Errorf("meter %+v after a clearing, want no base and the wait from %d", m, e[0].After)
	}
}

// A summary drops the base, which measured the view it replaced, and starts
// the wait from what it left.
func TestASummaryDropsTheBase(t *testing.T) {
	r := rig(Compaction{AfterInputTokens: 1_000_000, KeepTokens: 100})
	r.model.perToken = 2
	msgs := conversation(8, func(int) string { return strings.Repeat("r", 400) })
	r.send(t, msgs)
	if r.client.meter.baseLen == 0 {
		t.Fatal("no base measured")
	}

	r.client.compact(t.Context(), Request{Messages: msgs}, "asked")

	e := r.compacted()
	if len(e) != 1 || e[0].Folded == 0 {
		t.Fatalf("compactions %+v, want one summary", e)
	}
	if m := r.client.meter; m.baseLen != 0 || m.left != e[0].After {
		t.Errorf("meter %+v after a summary, want no base and the wait from %d", m, e[0].After)
	}
}

// A summary that fails after clearing has changed the view: the base goes,
// and the wait starts from what the clearing left.
func TestAFailedSummaryThatClearedDropsTheBase(t *testing.T) {
	r := rig(Compaction{AfterMessages: 1_000, KeepTokens: 1_000})
	r.model.perToken = 2
	r.model.fail = errors.New("the model is down")
	msgs := conversation(8, bigResult)
	r.send(t, msgs)
	if r.client.meter.baseLen == 0 {
		t.Fatal("no base measured")
	}

	r.client.compact(t.Context(), Request{Messages: msgs}, "asked")

	e := r.compacted()
	if len(e) != 1 || e[0].Err == "" || e[0].Cleared == 0 {
		t.Fatalf("compactions %+v, want one failed summary that cleared", e)
	}
	if m := r.client.meter; m.base != 0 || m.baseLen != 0 || m.left != e[0].After || m.leftMeasured {
		t.Errorf("meter %+v, want no base and the wait from %d", m, e[0].After)
	}
}
