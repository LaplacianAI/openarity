//go:build darwin

// Package hands is a Mac's hands (act.Computer). They read and work other apps
// by Accessibility, the way macOS has for apps that read the screen to blind
// people: each thing by its name, and not by where it is. The person allows it
// once, in System Settings.
//
// They decide nothing and ask nobody. What may be done is for act.
package hands

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework Carbon
#include <stdlib.h>
#include "ax.h"
#include "apps.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"runtime/cgo"
	"time"
	"unsafe"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

const (
	// answersIn is how long an app may take over one question. One that takes
	// longer counts as stuck.
	answersIn = 1500 * time.Millisecond
	// readsIn is how long it may take to read an app's menus.
	readsIn = 2 * time.Second
	// glancesIn is how long a window is read of which it is known that all of it takes too long, and
	// againIn how long that is taken for so, until all of it is tried once more.
	glancesIn = 150 * time.Millisecond
	againIn   = time.Minute
)

// windowIn is how long it may take to read a window.
var windowIn = 2 * time.Second

// Hands are the hands of the Mac this runs on. All they do is done on the first
// thread, one thing after the other, in the order it is asked for: macOS wants
// some of it there, and what is in front is known there.
//
// What they keep is used there alone as well, so it needs no lock.
type Hands struct {
	woken map[int]bool      // the apps that were asked to tell what is on their pages
	kinds map[string]traits // what is known of an app, by where it is
	slow  map[int]time.Time // the apps whose window took too long to read, and when
}

var _ act.Computer = (*Hands)(nil)

func init() { runtime.LockOSThread() } // main stays on the first thread, for Main

// Main has do done beside macOS's own loop, which it runs on the first thread
// until do is over. A program with hands calls it from its main: without it
// they do nothing.
func Main(do func()) {
	C.ax_patience(C.float(answersIn.Seconds()))
	go func() {
		defer C.apps_end()
		do()
	}()
	C.apps_loop()
}

// New are hands that have done nothing yet. Close them when they are done with.
func New() *Hands {
	return &Hands{woken: map[int]bool{}, kinds: map[string]traits{}, slow: map[int]time.Time{}}
}

// Close lets the apps be as they were.
func (h *Hands) Close() {
	_ = first(context.Background(), func() {
		for pid := range h.woken {
			C.ax_wake(C.int(pid), 0)
		}
		clear(h.woken)
	})
}

// Allowed is whether the person lets this app use Accessibility.
func Allowed() bool { return C.AXIsProcessTrusted() != 0 }

// Ask has macOS ask the person for that, in a box of its own that leads to the list
// where they switch it on. It puts this app on that list.
func Ask() { C.ax_ask() }

// first has something done on the first thread, after all that was asked for
// before. What was not begun when ctx ends is not done, and gives its error;
// what was begun is waited for, so that it is known what came of it.
func first(ctx context.Context, do func()) error {
	begun, over := false, make(chan struct{})
	enter(func() {
		defer close(over)
		if begun = ctx.Err() == nil; begun {
			do()
		}
	})
	<-over
	if !begun {
		return ctx.Err()
	}
	return nil
}

// look has something found out there. It changes nothing, so nobody has to wait
// for it once ctx ends: an app that hangs may take seconds.
func look[T any](ctx context.Context, find func() T) (T, error) {
	found := make(chan T, 1)
	enter(func() {
		if ctx.Err() == nil {
			found <- find()
		}
	})
	select {
	case t := <-found:
		return t, nil
	case <-ctx.Done():
		var none T
		return none, ctx.Err()
	}
}

func enter(do func()) { C.apps_first(C.uintptr_t(cgo.NewHandle(do))) }

//export handsFirst
func handsFirst(what C.uintptr_t) {
	h := cgo.Handle(what)
	defer h.Delete()
	if do, ok := h.Value().(func()); ok {
		do()
	}
}

// reading is what one look at a window brought. What it holds of the app is let
// go together, once nobody has an item of it any more.
type reading struct{ of C.ax_items }

func newReading(all C.ax_items) *reading {
	r := &reading{all}
	runtime.AddCleanup(r, func(all C.ax_items) { C.ax_free(all) }, all)
	return r
}

func (r *reading) items() []C.ax_item { return unsafe.Slice(r.of.list, int(r.of.n)) }

// hold is an item's Ref: which it is of its reading.
type hold struct {
	in *reading
	at int
}

// of is the app's own thing that an item is, while what it was read in is still on
// show. It is good for as long as the item is kept (runtime.KeepAlive).
func of(it screen.Item) (C.AXUIElementRef, error) {
	h, ok := it.Ref.(hold)
	if !ok {
		return 0, fmt.Errorf("“%s” was not read by these hands", it.Label())
	}
	return h.in.items()[h.at].el, why(C.ax_shown(h.in.of, C.int(h.at)))
}

// work does something with an app's own thing, on the first thread.
func work(ctx context.Context, it screen.Item, do func(C.AXUIElementRef) error) (err error) {
	if not := first(ctx, func() {
		var el C.AXUIElementRef
		if el, err = of(it); err == nil {
			err = do(el)
		}
	}); not != nil {
		return not
	}
	runtime.KeepAlive(it)
	return err
}

// gone is that a thing is not there any more. As with words that changed, nothing
// was done to it.
type gone struct{}

func (gone) Error() string     { return "it is gone" }
func (gone) Is(err error) bool { return err == act.ErrChanged }

var (
	// ErrNotAllowed is that the person has not allowed Accessibility, or took it
	// back.
	ErrNotAllowed = errors.New("macOS does not let this app read or press anything: Accessibility is off for it")
	errStuck      = errors.New("it does not answer")
	errCannot     = errors.New("it takes no such thing")
)

// why is an error of macOS in words.
func why(code C.int) error {
	switch code {
	case C.kAXErrorSuccess:
		return nil
	case C.kAXErrorAPIDisabled:
		return ErrNotAllowed
	case C.kAXErrorInvalidUIElement:
		return gone{}
	case C.kAXErrorCannotComplete:
		return errStuck
	case C.kAXErrorActionUnsupported, C.kAXErrorAttributeUnsupported, C.kAXErrorNotImplemented, C.kAXErrorNoValue, C.kAXErrorParameterizedAttributeUnsupported:
		return errCannot
	}
	return fmt.Errorf("macOS says no (%d)", int(code))
}

// text is a text of C's, which is let go.
func text(s *C.char) string {
	defer C.free(unsafe.Pointer(s))
	return C.GoString(s)
}
