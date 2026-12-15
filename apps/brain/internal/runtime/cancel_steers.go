package runtime

import (
	"context"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// cancelAwareStore is the transcript store a run's loop reads steers and
// notes from. Its take hands no steer once the run, or any run above it, has
// been asked to cancel (TakeSteersUnlessCancelled): a run stopping reads no
// message sent while it stops, which waits for the run that answers it after
// the cancel rather than being read by one about to end and answered by
// nobody. Its notes are its background delegates' reports (TakeNotes), taken
// even while it stops: they are the delegates' own, and a run that ends
// reads nothing after them either way. Saving and loading are the store's.
type cancelAwareStore struct {
	agent.Store
	take func(ctx context.Context, session string) ([]string, error)
	// notes takes the run's untold reports as notes; nil for a run that
	// can have no delegate in the background.
	notes func(ctx context.Context) ([]string, error)
}

func (s cancelAwareStore) TakeSteers(ctx context.Context, session string) ([]string, error) {
	return s.take(ctx, session)
}

// TakeNotes is agent.NoteTaking: every report of a background delegate that
// has finished and that the run has not read, each once, before its next
// request. The session is the run's own transcript, which notes needs no
// more of: the reports are the run's.
func (s cancelAwareStore) TakeNotes(ctx context.Context, _ string) ([]string, error) {
	if s.notes == nil {
		return nil, nil
	}
	return s.notes(ctx)
}

// SaveFrom keeps the store's own, which a session uses when it has one: the
// wrapper must not hide it, or every save would write the whole transcript.
func (s cancelAwareStore) SaveFrom(ctx context.Context, session string, from int, msgs []agent.Message) error {
	if f, ok := s.Store.(agent.SavingFrom); ok {
		return f.SaveFrom(ctx, session, from, msgs)
	}
	return s.Save(ctx, session, msgs)
}
