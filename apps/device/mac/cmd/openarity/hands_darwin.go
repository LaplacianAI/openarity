package main

import (
	"context"
	"os/exec"
	"sync/atomic"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	ofmac "github.com/LaplacianAI/openarity/apps/device/mac/hands"
)

// Hands are this Mac's. Until macOS allows it they reach no other app.
func (mac) Hands() (on act.Computer, done func()) {
	h := ofmac.New()
	return h, h.Close
}

func (mac) Allowed() bool { return ofmac.Allowed() }

// asked is whether macOS was asked already since this began.
var asked atomic.Bool

// Allow has macOS ask them, which puts this app on its list. It does that once. Then they
// are shown the list itself.
func (mac) Allow(ctx context.Context) error {
	if !asked.Swap(true) {
		ofmac.Ask()
		return nil
	}
	return exec.CommandContext(ctx, "/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility").Run()
}

// withHands has something done beside macOS's own loop, which hands need.
func withHands(do func()) { ofmac.Main(do) }
