package main

import (
	"context"
	"os/exec"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	ofmac "github.com/LaplacianAI/openarity/apps/device/mac/hands"
	"github.com/LaplacianAI/openarity/apps/device/mac/sound"
)

// Hands are this Mac's. Until macOS allows it they reach no other app.
func (mac) Hands() (on act.Computer, done func()) {
	h := ofmac.New()
	return h, h.Close
}

// Microphone is this Mac's. It is off until somebody listens.
func (mac) Microphone() speech.Microphone { return &sound.Microphone{} }

// Voice is that of macOS, out of the loudspeaker that is chosen there.
func (mac) Voice() (providers.Voices, speech.Speaker) { return sound.Voice{}, &sound.Speaker{} }

func (mac) Allowed() bool { return ofmac.Allowed() }

func (mac) Away() (locked bool, since time.Duration) { return ofmac.Away() }

// asked and askedToSee are whether macOS was asked already since this began.
var asked, askedToSee atomic.Bool

// Allow has macOS ask them, which puts this app on its list. It does that once. Then they
// are shown the list itself.
func (mac) Allow(ctx context.Context) error {
	if !asked.Swap(true) {
		ofmac.Ask()
		return nil
	}
	return exec.CommandContext(ctx, "/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility").Run()
}

// MaySee is whether macOS lets it take pictures.
func (mac) MaySee() bool { return ofmac.SeeAllowed() }

// AllowPictures is as Allow, for pictures of windows. This app may take them once it is started again.
func (mac) AllowPictures(ctx context.Context) error {
	if !askedToSee.Swap(true) && !ofmac.SeeAllowed() {
		ofmac.AskToSee()
		return nil
	}
	return exec.CommandContext(ctx, "/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture").Run()
}

// memory is how much this Mac has, in bytes.
func memory() int64 {
	n, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 8 << 30 // none has less
	}
	return int64(n) //nolint:gosec // no Mac has as much
}

// withHands has something done beside macOS's own loop, which hands need.
func withHands(do func()) { ofmac.Main(do) }
