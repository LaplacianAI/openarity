//go:build darwin

// Package window shows a pretend program in a window of macOS, with its real
// controls. So hands are tried on what they meet in other apps, and the test
// knows what came of each press. Only tests import it.
//
// The window is one of the test itself (Main), which may be read with no leave of
// the person, and nobody sees it. Or it is one of another program (Beside), as
// all are that hands work outside of a test: that takes the leave, and is seen.
package window

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework WebKit
#include <stdlib.h>
#include "window.h"
*/
import "C"

import (
	"os"
	"runtime"
	"runtime/cgo"
	"slices"
	"sync"
	"time"
	"unsafe"

	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

func init() { runtime.LockOSThread() } // main stays on the first thread, for Main

// Main has do done beside the loop that windows need, which it runs on the first
// thread until do is over. A test calls it from TestMain.
func Main(do func()) { loop(0, do) }

func loop(seen C.int, do func()) {
	go func() {
		defer C.window_end()
		do()
	}()
	C.window_loop(seen)
}

// Window is a program in a window. There is one at a time.
type Window struct {
	mu    sync.Mutex // the program's own state
	p     *pretend.Program
	drawn screen.View

	show func([]screen.Item) // none closes it
	do   func(func())        // where that is done
	hang func(time.Duration)
	quit func()
}

const (
	pressed = C.WINDOW_PRESSED
	wrote   = C.WINDOW_WROTE
	entered = C.WINDOW_ENTERED
)

var showing *Window // only on the first thread

// Show puts a program in the window of this process.
func Show(p *pretend.Program) *Window {
	p.PID = os.Getpid()
	w := &Window{p: p, show: show, do: first}
	first(func() {
		show(nil)
		showing = w
		menus(p.Menus)
		w.draw()
	})
	return w
}

// Close takes it off the screen.
func (w *Window) Close() {
	if w.quit != nil {
		w.quit()
		return
	}
	first(func() {
		if showing == w {
			show(nil)
			showing = nil
		}
	})
}

// Change is something that happens in the program by itself, or that the person
// does by hand.
func (w *Window) Change(f func()) { w.do(func() { w.change(f) }) }

func (w *Window) change(f func()) {
	w.mu.Lock()
	f()
	w.mu.Unlock()
	w.draw()
}

func (w *Window) draw() {
	w.mu.Lock()
	var items []screen.Item
	if w.p.Draw != nil {
		items = w.p.Draw()
	}
	w.drawn = screen.New(slices.Clone(items))
	w.mu.Unlock()
	w.show(items)
}

// did is what was done to a control. A program takes its time to show what comes
// of it, but a box holds what is typed in it at once.
func (w *Window) did(what, item int, text string) {
	switch what {
	case C.WINDOW_CHOSE:
		w.later(w.p.Press, w.p.Menus[item])
		return
	case C.WINDOW_KEYS: // wherever the cursor is
		if k, ok := steps.ParseKeys(text); ok && w.p.Keys != nil {
			w.later(func(screen.Item) { w.p.Keys(k) }, screen.Item{})
		}
		return
	}
	w.mu.Lock()
	var it screen.Item
	there := item < len(w.drawn) // it may have closed since
	if there {
		it = w.drawn[item]
	}
	w.mu.Unlock()
	if !there {
		return
	}
	switch what {
	case C.WINDOW_PRESSED:
		w.later(w.p.Press, it)
	case C.WINDOW_OPENED:
		w.later(w.p.Open, it)
	case C.WINDOW_WROTE:
		if w.p.Write != nil {
			w.change(func() { w.p.Write(it, text) })
		}
	case C.WINDOW_ENTERED:
		if w.p.Return != nil {
			w.later(func(it screen.Item) { w.p.Return(it, steps.Keys{Key: "return"}) }, it)
		}
	}
}

func (w *Window) later(f func(screen.Item), it screen.Item) {
	switch {
	case f == nil:
	case w.p.Takes == 0:
		w.change(func() { f(it) }) // in the midst of it, as many a program does
	default:
		time.AfterFunc(w.p.Takes, func() { w.Change(func() { f(it) }) })
	}
}

// show and menus are for the first thread.
func show(items []screen.Item) {
	c, free := given(items)
	defer free()
	C.window_show(c, C.int(len(items)))
}

func menus(items []screen.Item) {
	c, free := given(items)
	defer free()
	C.window_menus(c, C.int(len(items)))
}

// given is items as C takes them, until they are freed.
func given(items []screen.Item) (*C.window_item, func()) {
	if len(items) == 0 {
		return nil, func() {}
	}
	var held []unsafe.Pointer
	c := func(s string) *C.char {
		p := C.CString(s)
		held = append(held, unsafe.Pointer(p))
		return p
	}
	all := (*C.window_item)(C.calloc(C.size_t(len(items)), C.sizeof_window_item))
	held = append(held, unsafe.Pointer(all))
	for i, t := range items {
		value := t.Value
		if t.Lines != "" {
			value = t.Lines
		}
		on := C.int(0)
		if t.Enabled {
			on = 1
		}
		unsafe.Slice(all, len(items))[i] = C.window_item{
			kind: c(string(t.Kind)), name: c(t.Name), value: c(value), hint: c(t.Hint), html: c(page(items, i)), parent: C.int(t.Parent), state: C.int(t.State), enabled: on,
		}
	}
	return all, func() {
		for _, p := range held {
			C.free(p)
		}
	}
}

// Pointer is where the mouse is.
func Pointer() (x, y float64) {
	p := C.window_pointer()
	return float64(p.x), float64(p.y)
}

// Nudge moves the mouse a little, as the person does.
func Nudge() { C.window_nudge() }

// Held is how many pieces of memory this process holds that Go does not know of,
// once Go has let go of what it can.
func Held() int {
	runtime.GC()
	time.Sleep(20 * time.Millisecond) // what is let go of is so on its own time
	return int(C.window_held())
}

// first has something done on the first thread, and waits for it.
func first(do func()) {
	over := make(chan struct{})
	C.window_first(C.uintptr_t(cgo.NewHandle(func() { defer close(over); do() })))
	<-over
}

//export windowFirst
func windowFirst(what C.uintptr_t) {
	h := cgo.Handle(what)
	defer h.Delete()
	if do, ok := h.Value().(func()); ok {
		do()
	}
}

//export windowDid
func windowDid(what, item C.int, text *C.char) {
	if tells != nil {
		tells(int(what), int(item), C.GoString(text))
	} else if showing != nil {
		showing.did(int(what), int(item), C.GoString(text))
	}
}
