package keeper

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
)

// Waker wakes a team's sandbox machine that its host paused for being idle:
// it asks url, with the key read when it does, and returns at once.
type Waker interface {
	Wake(team uuid.UUID, url string, key func() (string, error))
}

// Waking sets who wakes a team's machine, for the teams that gave a wake URL.
// Without one, a machine that does not answer is waited on as before.
func (k *Keeper) Waking(w Waker) *Keeper {
	k.waker = w
	return k
}

// readKey is how long the wake's key has to be read.
const readKey = 10 * time.Second

// roomsFor is the client for the team's provider as its settings stand. When
// the team gave a wake URL, a call that gets no answer wakes the machine too.
func (k *Keeper) roomsFor(ctx context.Context, team uuid.UUID, cfg teamSandbox) (sandbox.Rooms, error) {
	rooms, err := k.rooms(ctx, team, cfg.provider, cfg.url, cfg.keyID)
	if err != nil || k.waker == nil || cfg.wakeURL == "" {
		return rooms, err
	}
	key := func() (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), readKey)
		defer cancel()
		return sandboxKey(ctx, k.secrets, team, cfg.wakeKeyID)
	}
	return &waking{Rooms: rooms, wake: func() { k.waker.Wake(team, cfg.wakeURL, key) }}, nil
}

// waking calls wake when a call to the provider got no answer, and returns
// the error it was: the call fails as it would have, and the run that waits
// on it tries again once the machine is up.
type waking struct {
	sandbox.Rooms
	wake func()
}

func (w *waking) noted(err error) error {
	if errors.Is(err, sandbox.ErrUnavailable) {
		w.wake()
	}
	return err
}

func (w *waking) Create(ctx context.Context, s sandbox.Spec) (string, error) {
	id, err := w.Rooms.Create(ctx, s)
	return id, w.noted(err)
}

func (w *waking) Start(ctx context.Context, room string, argv []string) error {
	return w.noted(w.Rooms.Start(ctx, room, argv))
}

func (w *waking) URL(ctx context.Context, room string, port int) (sandbox.Endpoint, error) {
	ep, err := w.Rooms.URL(ctx, room, port)
	return ep, w.noted(err)
}

func (w *waking) Delete(ctx context.Context, room string) error {
	return w.noted(w.Rooms.Delete(ctx, room))
}

func (w *waking) Stop(ctx context.Context, room string) error {
	return w.noted(w.Rooms.Stop(ctx, room))
}

func (w *waking) Resume(ctx context.Context, room string, argv []string) error {
	return w.noted(w.Rooms.Resume(ctx, room, argv))
}

func (w *waking) Exited(ctx context.Context, room string) (*sandbox.Exit, error) {
	exit, err := w.Rooms.Exited(ctx, room)
	return exit, w.noted(err)
}
