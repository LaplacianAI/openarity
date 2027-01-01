package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/reel"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
)

var errNoHands = errors.New("agents can work a Mac only, as yet")

// quietly is how its window starts it where they quit the app and it goes on with what they wait for.
const quietly = "run quiet"

// runs is the app beneath its window, which started it and is at the other ends
// of in and out. What they are at is the app in front that is not that window's. It ends
// as the window does.
func runs(ctx context.Context, on system, in io.Reader, out io.Writer, quiet bool) error {
	hands, done := on.Hands()
	defer done()
	if hands == nil {
		return errNoHands
	}
	self, _ := os.Executable()
	voices, speaker := on.Voice()
	o := of(on, hands)
	o.Speaker, o.Quiet = speaker, quiet
	return shell.Serve(ctx, helped(o, voices, self), in, out)
}

// of is what the app has of this Mac, beside who does the smaller jobs (helped).
func of(on system, hands act.Computer) shell.Options {
	window := os.Getppid()
	return shell.Options{
		System: on, Hands: hands, Microphone: on.Microphone(), Own: func(app act.App) bool { return app.PID == window },
		Reel: hour(), Me: me(), Called: "Mac", Folder: folder(), Version: version(), Took: took,
	}
}

// hour keeps the last while of the screen, where macOS lays what no backup is made of. Where it
// cannot, nothing is kept.
func hour() *reel.Reel {
	at, err := os.UserCacheDir()
	if err == nil {
		var r *reel.Reel
		if r, err = reel.New(filepath.Join(at, "Openarity", "hour")); err == nil {
			return r
		}
	}
	fmt.Fprintln(os.Stderr, "the last while of the screen is not kept:", err)
	return nil
}

// took writes down how long something took, where this app says what went wrong with itself. It has
// nothing of what was said or seen.
func took(what string, how time.Duration) {
	fmt.Fprintf(os.Stderr, "%s  %5d ms  %s\n", time.Now().Format("2006-01-02 15:04:05"), how.Milliseconds(), what)
}

// me is the full name that their account on this computer has, or none.
func me() string {
	is, err := user.Current()
	if err != nil {
		return ""
	}
	return is.Name
}
