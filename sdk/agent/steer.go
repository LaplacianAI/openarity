package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
)

var ErrRunFinished = errors.New("the run has finished, so there is no request left to carry a steer")

type SteerEvent struct{ Text string }

func (SteerEvent) event() {}

type steer struct {
	text string
	at   int
	// verbatim is the caller's words, a wrap-up or a note, sent as they
	// are rather than as something the user said.
	verbatim bool
}

type steerBox struct {
	mu       sync.Mutex
	pending  []string
	carried  []steer
	finished bool

	// wrapUp waits for the next request; wrapped stays set once asked, and
	// makes every tool refuse with wrapText.
	wrapUp   string
	wrapped  bool
	wrapText string

	// notes wait for the next request, as a wrap-up does, and refuse
	// nothing.
	notes []string
}

// note queues text for the next request, as the caller's words. A run that
// has finished takes none.
func (b *steerBox) note(text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.finished {
		return ErrRunFinished
	}
	b.notes = append(b.notes, text)
	return nil
}

func (b *steerBox) wrap(text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.finished {
		return ErrRunFinished
	}
	if b.wrapped {
		return nil
	}
	b.wrapped, b.wrapUp, b.wrapText = true, text, text
	return nil
}

// refusal is the wrap-up's text once a wrap-up was asked for, so a tool can
// refuse with it.
func (b *steerBox) refusal() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.wrapText, b.wrapped
}

func (b *steerBox) add(text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.finished {
		return ErrRunFinished
	}
	b.pending = append(b.pending, text)
	return nil
}

func (b *steerBox) fill(texts []string) {
	if len(texts) == 0 {
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.pending = append(b.pending, texts...)
}

// fillNotes queues notes taken from a session for the request being made,
// as note does one from the caller.
func (b *steerBox) fillNotes(texts []string) {
	if len(texts) == 0 {
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.notes = append(b.notes, texts...)
}

func (b *steerBox) take(at int) (fresh []string, carried []steer) {
	b.mu.Lock()
	defer b.mu.Unlock()

	fresh = b.pending
	b.pending = nil
	for _, text := range fresh {
		b.carried = append(b.carried, steer{text: text, at: at})
	}
	for _, text := range b.notes {
		b.carried = append(b.carried, steer{text: text, at: at, verbatim: true})
	}
	b.notes = nil
	if b.wrapUp != "" {
		b.carried = append(b.carried, steer{text: b.wrapUp, at: at, verbatim: true})
		b.wrapUp = ""
	}
	return fresh, slices.Clone(b.carried)
}

func (b *steerBox) applied() []steer {
	b.mu.Lock()
	defer b.mu.Unlock()

	return slices.Clone(b.carried)
}

func (b *steerBox) restart() []string {
	b.mu.Lock()
	defer b.mu.Unlock()

	out := b.pending
	b.pending = nil
	b.carried = nil
	return out
}

func (b *steerBox) close() []string {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.finished = true
	b.wrapUp = ""
	b.notes = nil
	out := b.pending
	b.pending = nil
	return out
}

type steeringClient struct {
	inner   ModelClient
	box     *steerBox
	session Session
	emit    func(Event)
}

func (c *steeringClient) Complete(ctx context.Context, req Request) (Response, error) {
	msgs, err := c.apply(ctx, req.Messages)
	if err != nil {
		return Response{}, err
	}
	req.Messages = msgs
	return c.inner.Complete(ctx, req)
}

func (c *steeringClient) Stream(ctx context.Context, req Request) (Stream, error) {
	msgs, err := c.apply(ctx, req.Messages)
	if err != nil {
		return nil, err
	}
	req.Messages = msgs
	return c.inner.Stream(ctx, req)
}

func (c *steeringClient) apply(ctx context.Context, msgs []Message) ([]Message, error) {
	if c.session != nil {
		elsewhere, err := c.session.TakeSteers(ctx)
		if err != nil {
			return nil, fmt.Errorf("collecting the steers left for this session: %w", err)
		}
		c.box.fill(elsewhere)
		if n, ok := c.session.(NoteTaker); ok {
			notes, err := n.TakeNotes(ctx)
			if err != nil {
				return nil, fmt.Errorf("collecting the notes left for this session: %w", err)
			}
			c.box.fillNotes(notes)
		}
	}

	fresh, carried := c.box.take(len(msgs))

	for _, text := range fresh {
		if c.emit != nil {
			c.emit(SteerEvent{Text: text})
		}
	}
	return recordSteers(msgs, carried), nil
}

func steerMessage(s steer) Message {
	text := "The user sent this while you were working:\n" + s.text
	if s.verbatim {
		text = s.text
	}
	return Message{Role: RoleUser, Content: []Content{{Type: ContentText, Text: text}}}
}

func recordSteers(msgs []Message, steers []steer) []Message {
	if len(steers) == 0 {
		return msgs
	}

	out := slices.Clone(msgs)
	for i, s := range steers {
		at := min(s.at+i, len(out))
		out = slices.Insert(out, at, steerMessage(s))
	}
	return out
}

func steerMessages(steers []string) []Message {
	out := make([]Message, 0, len(steers))
	for _, text := range steers {
		out = append(out, Message{
			Role:    RoleUser,
			Content: []Content{{Type: ContentText, Text: text}},
		})
	}
	return out
}

var _ ModelClient = (*steeringClient)(nil)
