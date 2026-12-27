package main

import (
	"context"
	"io"
	"os"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// runs is the app beneath its window (mac/app), which started it and is at the other ends
// of in and out. What they are at is the app in front that is not that window's. It ends
// as the window does.
func runs(ctx context.Context, on system, in io.Reader, out io.Writer) error {
	hands, done := on.Hands()
	defer done()
	window := os.Getppid()
	return shell.Serve(ctx, shell.Options{
		System: on, Hands: hands, Own: func(app act.App) bool { return app.PID == window }, Mind: understand.Window{},
		Called: "Mac", Folder: folder(), Version: version(),
	}, in, out)
}
