package agent

import "slices"

// site/content/docs/agent-sdk/compaction.md quotes these: change the page
// with them.
const (
	// scaleMin and scaleMax hold the measured tokens a character-estimated
	// token is worth: code, logs and JSON run about two characters a token,
	// prose about four, and one odd usage report must not swing it far.
	scaleMin = 0.5
	scaleMax = 4
	// scaleSample is the least a call must add, by the character estimate,
	// for the input it adds to measure the scale: less is mostly noise.
	scaleSample = 250
	// scaleSamples is how many of the latest measures the scale is the
	// median of.
	scaleSamples = 3
)

// tokenMeter is a run's measure of its requests in the provider's tokens: the
// last call's measured input (the base the next estimate builds on), the
// scale from the character estimate to the provider's tokens, and what the
// last compaction left. A zero tokenMeter measures nothing yet: no base, a
// scale of 1, no compaction to wait after.
type tokenMeter struct {
	base    int // input tokens the last call that reported any read
	baseLen int // messages in the view that call sent

	// samples are the latest scales measured on what a call added since the
	// call before, at most scaleSamples, oldest first. What a request holds
	// that no estimate sees (an image, each message's framing) counts once in
	// the base and not in these. whole is the first call's whole input over
	// its estimate, the scale until a call has added enough to measure.
	samples []float64
	whole   float64

	// left is what the last compaction left, measured by the first call
	// after it (its own estimate until that call reports); leftMeasured
	// says it was. A compaction for tokens waits for the input to grow
	// regrow of the threshold past it.
	left         int
	leftMeasured bool
}

// scale is the provider's tokens for one token of the character estimate:
// the median of the latest samples (the mean of the middle two of an even
// count), so one odd report does not swing it, else the first call's whole
// ratio, else 1; held between scaleMin and scaleMax.
func (m *tokenMeter) scale() float64 {
	s := 1.0
	switch {
	case len(m.samples) > 0:
		sorted := slices.Sorted(slices.Values(m.samples))
		mid := len(sorted) / 2
		s = sorted[mid]
		if len(sorted)%2 == 0 {
			s = (sorted[mid-1] + sorted[mid]) / 2
		}
	case m.whole > 0:
		s = m.whole
	}
	return min(scaleMax, max(scaleMin, s))
}

// scaled is a character estimate in the provider's tokens.
func (m *tokenMeter) scaled(chars int) int {
	return int(float64(chars) * m.scale())
}

// estimate is the input req would read with view as its messages: the last
// call's measured input plus what was added since, or the whole of it by size
// when there is no measured call to build on.
func (m *tokenMeter) estimate(req Request, view []Message) int {
	if m.baseLen > 0 && m.baseLen <= len(view) {
		return m.base + m.scaled(tokensOf(view[m.baseLen:]))
	}
	return m.scaled(charTokens(req, view))
}

// observe keeps what a call that sent sent read. A call that reports no input
// (an error, a stream that broke before its end, a provider that counts none)
// changes nothing: the last base measured a view this one starts with, so
// the next estimate still builds on it.
func (m *tokenMeter) observe(input int, sent Request) {
	if input <= 0 {
		return
	}
	prev, prevLen := m.base, m.baseLen
	m.base, m.baseLen = input, len(sent.Messages)
	if m.left > 0 && !m.leftMeasured {
		m.left, m.leftMeasured = input, true
	}
	if prev > 0 && prevLen > 0 && prevLen < len(sent.Messages) {
		if added := tokensOf(sent.Messages[prevLen:]); added >= scaleSample && input > prev {
			m.samples = append(m.samples, float64(input-prev)/float64(added))
			if len(m.samples) > scaleSamples {
				m.samples = m.samples[1:]
			}
		}
		return
	}
	if chars := charTokens(sent, sent.Messages); chars > 0 && m.whole == 0 {
		m.whole = float64(input) / float64(chars)
	}
}

// rebase drops the base: a compaction changed the view it measured.
func (m *tokenMeter) rebase() {
	m.base, m.baseLen = 0, 0
}

// compacted follows a compaction that changed the view and left after, in
// the provider's tokens: the base measured the view before it, and the wait
// starts from after, until the next call that reports measures it.
func (m *tokenMeter) compacted(after int) {
	m.rebase()
	m.left, m.leftMeasured = after, false
}

// forget drops what was measured of a conversation that no longer starts the
// same: its base and the last compaction. The scale is the model's and the
// content's, so it is kept.
func (m *tokenMeter) forget() {
	m.rebase()
	m.left, m.leftMeasured = 0, false
}

// waiting is whether a request estimated at est, over threshold, waits for
// the input to grow regrow of the threshold past what the last compaction
// left before it compacts for tokens again.
func (m *tokenMeter) waiting(est, threshold int) bool {
	return m.left > 0 && est <= m.left+int(regrow*float64(threshold))
}
