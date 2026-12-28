package main

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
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
	self, _ := os.Executable()
	voices, speaker := on.Voice()
	return shell.Serve(ctx, helped(shell.Options{
		System: on, Hands: hands, Microphone: on.Microphone(), Speaker: speaker, Own: func(app act.App) bool { return app.PID == window },
		Called: "Mac", Folder: folder(), Version: version(),
	}, voices, self), in, out)
}
