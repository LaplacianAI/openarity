//go:build darwin

// Package sound is a Mac's microphone. It is on only while somebody listens, and macOS
// shows a sign for as long.
package sound

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework AVFoundation -framework AudioToolbox -framework CoreAudio -framework Foundation
#include "listen.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"runtime/cgo"
	"time"
	"unsafe"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// Microphone is the one that is chosen in macOS, whichever that is at the moment.
type Microphone struct{}

var _ speech.Microphone = Microphone{}

// listening is somebody who listens.
type listening struct {
	heard   chan []byte
	changed chan struct{}
}

// holds is for how many pieces of 20 ms nobody may take any. Then some are lost.
const holds = 100

// Listen is as speech.Microphone says. Where another microphone is chosen it goes on with
// that one.
func (Microphone) Listen(ctx context.Context) (<-chan []byte, error) {
	if err := may(ctx); err != nil {
		return nil, err
	}
	l := &listening{heard: make(chan []byte, holds), changed: make(chan struct{}, 1)}
	h := cgo.NewHandle(l)
	mic, err := start(h)
	if err != nil {
		h.Delete()
		return nil, err
	}
	out := make(chan []byte)
	go func() {
		defer close(out)
		defer h.Delete()
		defer func() {
			if mic != nil {
				C.mic_stop(mic)
			}
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-l.changed:
				C.mic_stop(mic)
				if mic, err = again(ctx, h); err != nil {
					if ctx.Err() == nil {
						slog.Warn("the microphone is gone", "why", err)
					}
					return
				}
			case piece := <-l.heard:
				select {
				case out <- piece:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// comesIn is how long another microphone may take until it can be used: a headset needs a
// moment as it is put on, and so does the Mac's own once that is taken off.
const comesIn = 5 * time.Second

// again starts the one that is chosen by now.
func again(ctx context.Context, h cgo.Handle) (mic unsafe.Pointer, err error) {
	for began := time.Now(); ; {
		if mic, err = start(h); err == nil || time.Since(began) > comesIn {
			return mic, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func start(h cgo.Handle) (mic unsafe.Pointer, err error) {
	if e := C.mic_start(C.uintptr_t(h), &mic); e != 0 { //nolint:gocritic // of what cgo makes of it
		return nil, fmt.Errorf("the microphone does not start (macOS error %d)", int(e))
	}
	return mic, nil
}

// may waits until it is known whether this app may hear them.
func may(ctx context.Context) error {
	switch C.mic_may() {
	case 1:
		return nil
	case 0:
	default:
		return speech.ErrDeaf
	}
	said := make(chan bool, 1)
	h := cgo.NewHandle(said) // it is told once, however late, and lets go of that itself
	C.mic_ask(C.uintptr_t(h))
	select {
	case yes := <-said:
		if !yes {
			return speech.ErrDeaf
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// of is what a handle was made of.
func of[T any](h C.uintptr_t) T {
	is, _ := cgo.Handle(h).Value().(T)
	return is
}

//export micAsked
func micAsked(h C.uintptr_t, yes C.int) {
	of[chan bool](h) <- yes != 0
	cgo.Handle(h).Delete()
}

//export micHeard
func micHeard(h C.uintptr_t, sound unsafe.Pointer, n C.int) {
	select {
	case of[*listening](h).heard <- C.GoBytes(sound, n):
	default:
	}
}

//export micChanged
func micChanged(h C.uintptr_t) {
	select {
	case of[*listening](h).changed <- struct{}{}:
	default:
	}
}

// Allow opens the list in System Settings where people let apps hear them.
func (Microphone) Allow(ctx context.Context) error {
	if err := exec.CommandContext(ctx, "/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone").Run(); err != nil {
		return errors.New("macOS does not open its settings: it is under Privacy & Security, Microphone")
	}
	return nil
}
