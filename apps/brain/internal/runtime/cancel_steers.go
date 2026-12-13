package runtime

import (
	"context"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// cancelAwareStore is the transcript store a run's loop reads steers from:
// its take hands none once the run, or any run above it, has been asked to
// cancel (TakeSteersUnlessCancelled). A run stopping reads no message sent
// while it stops: that message waits for the run that answers it after the
// cancel, rather than being read by one about to end and answered by nobody.
// Everything else is the store's own.
type cancelAwareStore struct {
	agent.Store
	take func(ctx context.Context, session string) ([]string, error)
}

func (s cancelAwareStore) TakeSteers(ctx context.Context, session string) ([]string, error) {
	return s.take(ctx, session)
}

// SaveFrom keeps the store's own, which a session uses when it has one: the
// wrapper must not hide it, or every save would write the whole transcript.
func (s cancelAwareStore) SaveFrom(ctx context.Context, session string, from int, msgs []agent.Message) error {
	if f, ok := s.Store.(agent.SavingFrom); ok {
		return f.SaveFrom(ctx, session, from, msgs)
	}
	return s.Save(ctx, session, msgs)
}
