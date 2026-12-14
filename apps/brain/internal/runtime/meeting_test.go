package runtime

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// meetWithin is how long a request waits at a meeting for the rest: long, as
// a loaded machine is slow, and it is reached only when the runs do not meet.
const meetWithin = 10 * time.Second

// meeting holds a run's request, one whose messages hold one of want, until
// a request for every one of them has arrived, or meetWithin passes. Each of
// want counts once, however many requests carry it. met counts requests, not
// runs: a run whose first request met the rest counts once more for each
// later request, which by then meets at once.
type meeting struct {
	inner *scripted
	want  []string
	all   chan struct{}
	met   atomic.Int32

	mu      sync.Mutex
	arrived map[string]bool
}

func newMeeting(inner *scripted, want ...string) *meeting {
	return &meeting{inner: inner, want: want, all: make(chan struct{}), arrived: map[string]bool{}}
}

func (m *meeting) Complete(ctx context.Context, req agent.Request) (agent.Response, error) {
	if w, ok := m.wanted(textOf(req.Messages)); ok {
		m.arrive(w)
		t := time.NewTimer(meetWithin)
		select {
		case <-m.all:
			m.met.Add(1)
		case <-t.C:
		case <-ctx.Done():
		}
		t.Stop()
	}
	return m.inner.Complete(ctx, req)
}

// wanted is the first of want that text holds.
func (m *meeting) wanted(text string) (string, bool) {
	for _, w := range m.want {
		if strings.Contains(text, w) {
			return w, true
		}
	}
	return "", false
}

func (m *meeting) arrive(w string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.arrived[w] {
		return
	}
	m.arrived[w] = true
	if len(m.arrived) == len(m.want) {
		close(m.all)
	}
}

func (m *meeting) Stream(ctx context.Context, req agent.Request) (agent.Stream, error) {
	return m.inner.Stream(ctx, req)
}
