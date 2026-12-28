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
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// Microphone is the one that is chosen in macOS, whichever that is at the moment.
type Microphone struct {
	alone atomic.Bool
	mu    sync.Mutex
	leave chan struct{} // closed once it is to leave out what this Mac says, while somebody listens
}

var _ speech.Microphone = (*Microphone)(nil)

// Alone is as speech.Microphone says.
func (m *Microphone) Alone() bool { return m.alone.Load() }

// LeaveOut is as speech.Microphone says.
func (m *Microphone) LeaveOut() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leave != nil {
		close(m.leave)
		m.leave = nil
	}
}

// mic is one that is on.
type mic struct {
	h       cgo.Handle
	on      unsafe.Pointer
	heard   chan []byte
	hears   chan struct{} // closed once it heard something
	first   sync.Once
	changed chan struct{}
}

const (
	// holds is for how many pieces nobody may take any. Then some are lost.
	holds = 100
	// comesIn is how long another microphone may take until it can be used: a headset needs a
	// moment as it is put on, and so does the Mac's own once that is taken off.
	comesIn = 5 * time.Second
	// tries is how often macOS is asked to leave out what this Mac says, while somebody
	// listens. It has to be asked again with each other microphone.
	tries = 5
)

func start(alone bool) (*mic, error) {
	m := &mic{heard: make(chan []byte, holds), hears: make(chan struct{}), changed: make(chan struct{}, 1)}
	m.h = cgo.NewHandle(m)
	if e := C.mic_start(C.uintptr_t(m.h), one(alone), &m.on); e != 0 { //nolint:gocritic // of what cgo makes of it
		m.h.Delete()
		return nil, fmt.Errorf("the microphone does not start (macOS error %d)", int(e))
	}
	return m, nil
}

// one is a yes, as C has it.
func one(yes bool) C.int {
	if yes {
		return 1
	}
	return 0
}

func (m *mic) stop() {
	C.mic_stop(m.on)
	m.h.Delete()
}

// Listen is as speech.Microphone says. One that leaves out what this Mac says takes the place
// of the plain one only once it hears. Where another microphone is chosen it goes on with that.
func (m *Microphone) Listen(ctx context.Context) (<-chan []byte, error) {
	if err := may(ctx); err != nil {
		return nil, err
	}
	now, err := start(false)
	if err != nil {
		return nil, err
	}
	out, leave := make(chan []byte), make(chan struct{})
	m.mu.Lock()
	m.leave = leave
	m.mu.Unlock()
	go func() {
		defer close(out)
		ctx, over := context.WithCancel(ctx)
		defer over()
		var better chan *mic
		left := 0
		for {
			if better == nil && left > 0 && !m.Alone() {
				left--
				better = make(chan *mic)
				go starts(ctx, better)
			}
			select {
			case <-ctx.Done():
			case <-leave:
				left, leave = tries, nil
				continue
			case is := <-better:
				if better = nil; is != nil {
					now.stop()
					now = is
					m.alone.Store(true)
				}
				continue
			case <-now.changed:
				now.stop()
				m.alone.Store(false)
				if now, err = again(ctx); err != nil {
					if ctx.Err() == nil {
						slog.Warn("the microphone is gone", "why", err)
					}
					return
				}
				continue
			case piece := <-now.heard:
				select {
				case out <- piece:
					continue
				case <-ctx.Done():
				}
			}
			now.stop()
			m.alone.Store(false)
			return
		}
	}()
	return out, nil
}

// starts hands on one that leaves out what this Mac says once it hears, or none where that
// cannot be.
func starts(ctx context.Context, out chan<- *mic) {
	m, err := start(true)
	if err == nil {
		select {
		case <-m.hears:
		case <-m.changed:
			err = errors.New("it is another one by now")
		case <-time.After(comesIn):
			err = errors.New("it hears nothing")
		case <-ctx.Done():
		}
		if err != nil || ctx.Err() != nil {
			m.stop()
			m = nil
		}
	}
	if err != nil {
		slog.Info("the microphone hears this Mac too", "why", err)
	}
	select {
	case out <- m:
	case <-ctx.Done():
		if m != nil {
			m.stop()
		}
	}
}

// again starts the one that is chosen by now.
func again(ctx context.Context) (*mic, error) {
	for began := time.Now(); ; {
		m, err := start(false)
		if err == nil || time.Since(began) > comesIn {
			return m, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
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
	m := of[*mic](h)
	m.first.Do(func() { close(m.hears) })
	select {
	case m.heard <- C.GoBytes(sound, n):
	default:
	}
}

//export micChanged
func micChanged(h C.uintptr_t) {
	select {
	case of[*mic](h).changed <- struct{}{}:
	default:
	}
}

// Allow opens the list in System Settings where people let apps hear them.
func (*Microphone) Allow(ctx context.Context) error {
	if err := exec.CommandContext(ctx, "/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone").Run(); err != nil {
		return errors.New("macOS does not open its settings: it is under Privacy & Security, Microphone")
	}
	return nil
}
