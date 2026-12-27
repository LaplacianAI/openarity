package shell

import (
	"context"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// besides is a computer without the app they talk to it by: what they are at is the one
// they came from.
type besides struct {
	act.Computer
	own func(act.App) bool

	mu  sync.Mutex
	was act.App // the one in front last that is not our own
}

const looksEvery = 200 * time.Millisecond

// follow notes where they are until ctx ends, also while nobody asks.
func (b *besides) follow(ctx context.Context) {
	for t := time.NewTicker(looksEvery); ; {
		_, _ = b.Front(ctx)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func (b *besides) Front(ctx context.Context) (act.App, error) {
	app, err := b.Computer.Front(ctx)
	if err != nil {
		return app, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.own(app) {
		b.was = app
	} else if b.was.PID != 0 {
		return b.was, nil
	}
	return app, nil
}
