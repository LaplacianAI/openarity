package api

import "context"

type shutdownKey struct{}

// WithShutdown is ctx for the requests of a server that begins to shut down
// when down ends.
func WithShutdown(ctx, down context.Context) context.Context {
	return context.WithValue(ctx, shutdownKey{}, down)
}

// UntilShutdown is ctx, ended also when its server begins to shut down. A
// stream goes on for as long as its client listens, so without this each one
// would hold a shutdown until that gives up waiting.
func UntilShutdown(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	down, ok := ctx.Value(shutdownKey{}).(context.Context)
	if !ok {
		return ctx, cancel
	}
	forget := context.AfterFunc(down, cancel)
	return ctx, func() {
		forget()
		cancel()
	}
}
