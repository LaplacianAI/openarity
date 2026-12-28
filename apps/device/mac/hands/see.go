//go:build darwin

package hands

import (
	"context"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// Bare is whether an app's window tells nothing. What it does tell goes no further.
func (h *Hands) Bare(ctx context.Context, app act.App) (bool, error) {
	v, err := h.Read(ctx, app)
	return act.Bare(v), err
}

// Pictures is false until See takes them.
func (*Hands) Pictures() bool { return false }

// See takes no picture yet.
func (*Hands) See(context.Context, act.App) (act.Picture, error) {
	return act.Picture{}, act.ErrNoPicture
}

// Mouse is not used before there is a picture to point in.
func (*Hands) Mouse(context.Context, act.App, act.Mouse) error { return act.ErrNoPicture }

// Rests is as if nobody were there, as nothing is done with their mouse yet.
func (*Hands) Rests(ctx context.Context) (time.Duration, error) { return time.Hour, ctx.Err() }
