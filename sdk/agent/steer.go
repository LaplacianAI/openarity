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
	// told is that a request has carried the wrap-up: the model has read it,
	// and the next one it makes may only answer.
	told bool

	// notes wait for the next request, as a wrap-up does; unlike a
	// wrap-up, they leave every tool working.
	notes []string
}

// note queues text for the next request, as the caller's words. A run that
// has finished takes none, and an empty note says nothing and is not sent, as
// one a session hands over is not.
func (b *steerBox) note(text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.finished {
		return ErrRunFinished
	}
	if text != "" {
		b.notes = append(b.notes, text)
	}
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

// fill queues what a session handed over for the request being made: its
// steers as the user's words, its notes as note queues the caller's. An
// empty note says nothing, and is not sent.
func (b *steerBox) fill(steers, notes []string) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.pending = append(b.pending, steers...)
	for _, n := range notes {
		if n != "" {
			b.notes = append(b.notes, n)
		}
	}
}

// take is what a request at at carries, and whether the model may only
// answer it: a request after the one that carried the wrap-up is most often a
// model that called a tool all the same, and would go on to the run's last
// step and leave nothing. Where a steer or an answer cut short made it, an
// answer is still all that is left to give.
func (b *steerBox) take(at int) (fresh []string, carried []steer, answerNow bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	answerNow = b.told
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
		b.wrapUp, b.told = "", true
	}
	return fresh, slices.Clone(b.carried), answerNow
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

// settled forgets what was carried, once the messages have it. What waits for
// the next request waits on.
func (b *steerBox) settled() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.carried = nil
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
	req, err := c.apply(ctx, req)
	if err != nil {
		return Response{}, err
	}
	return c.inner.Complete(ctx, req)
}

func (c *steeringClient) Stream(ctx context.Context, req Request) (Stream, error) {
	req, err := c.apply(ctx, req)
	if err != nil {
		return nil, err
	}
	return c.inner.Stream(ctx, req)
}

func (c *steeringClient) apply(ctx context.Context, req Request) (Request, error) {
	if err := c.collect(ctx); err != nil {
		return Request{}, err
	}

	fresh, carried, answerNow := c.box.take(len(req.Messages))

	for _, text := range fresh {
		if c.emit != nil {
			c.emit(SteerEvent{Text: text})
		}
	}
	req.Messages = recordSteers(req.Messages, carried)
	req.NoCalls = req.NoCalls || answerNow
	return req, nil
}

// collect takes what the session holds for the run, its steers and then its
// notes, into the box. Steers taken before notes fail are kept in the box, so
// the run hands them back unapplied rather than losing them; notes handed over
// with an error are not taken, as TakeNotes says.
func (c *steeringClient) collect(ctx context.Context) error {
	if c.session == nil {
		return nil
	}
	steers, err := c.session.TakeSteers(ctx)
	if err != nil {
		return fmt.Errorf("collecting the steers left for this session: %w", err)
	}
	var notes []string
	if n, ok := c.session.(NoteTakingSession); ok {
		if notes, err = n.TakeNotes(ctx); err != nil {
			notes = nil
		}
	}
	c.box.fill(steers, notes)
	if err != nil {
		return fmt.Errorf("collecting the notes left for this session: %w", err)
	}
	return nil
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
