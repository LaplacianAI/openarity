package shell

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// besides is a computer without the app they talk to it by: what they are at is the one
// they came from. Before that is known it is none, and never this one: an agent that worked
// here could say yes to itself.
type besides struct {
	act.Computer
	own func(act.App) bool

	mu  sync.Mutex
	was act.App // the one in front last that is not our own
}

const looksEvery = 200 * time.Millisecond

var errNowhere = errors.New("no app is in front but this one: go to the one you mean first")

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
	}
	if b.was.PID == 0 {
		return act.App{}, errNowhere
	}
	return b.was, nil
}
