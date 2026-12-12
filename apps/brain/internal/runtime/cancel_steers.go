package runtime

import (
	"context"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// steersUntilCancel is the transcript store a run's loop reads steers from,
// which hands it none once the run or its root has been asked to cancel
// (TakeSteersUnlessCancelled). A run stopping reads no message sent while it
// stops: that message waits for the run that answers it after the cancel,
// rather than being read by one about to end and answered by nobody.
// Everything else is the store's own.
type steersUntilCancel struct {
	agent.Store
	take func(ctx context.Context, session string) ([]string, error)
}

func stopsReadingOnCancel(sessions agent.Store, s Store, row db.Run) agent.Store {
	return steersUntilCancel{Store: sessions, take: func(ctx context.Context, session string) ([]string, error) {
		return s.TakeSteersUnlessCancelled(ctx, db.TakeSteersUnlessCancelledParams{
			Session: session, RunID: row.ID, RootID: row.RootRunID,
		})
	}}
}

func (s steersUntilCancel) TakeSteers(ctx context.Context, session string) ([]string, error) {
	return s.take(ctx, session)
}

// SaveFrom keeps the store's own, which a session uses when it has one: the
// wrapper must not hide it, or every save would write the whole transcript.
func (s steersUntilCancel) SaveFrom(ctx context.Context, session string, from int, msgs []agent.Message) error {
	if f, ok := s.Store.(agent.SavingFrom); ok {
		return f.SaveFrom(ctx, session, from, msgs)
	}
	return s.Save(ctx, session, msgs)
}
