package main

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

var errNoHands = errors.New("agents can work a Mac only, as yet")

// runs is the app beneath its window, which started it and is at the other ends
// of in and out. What they are at is the app in front that is not that window's. It ends
// as the window does.
func runs(ctx context.Context, on system, in io.Reader, out io.Writer) error {
	hands, done := on.Hands()
	defer done()
	if hands == nil {
		return errNoHands
	}
	window := os.Getppid()
	return shell.Serve(ctx, shell.Options{
		System: on, Hands: hands, Own: func(app act.App) bool { return app.PID == window }, Mind: understand.Window{},
		Called: "Mac", Folder: folder(), Version: version(),
	}, in, out)
}
