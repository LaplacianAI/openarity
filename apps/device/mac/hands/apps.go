//go:build darwin

package hands

/*
#include <stdlib.h>
#include "ax.h"
#include "apps.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime/cgo"
	"strings"
	"time"
	"unsafe"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// wakesIn is how long it may take until an app that was asked to tells what is on
// its page. It took Chrome 2 s, once after each start.
const wakesIn = 4 * time.Second

// never are the apps that are not touched, by the name macOS has for them, which
// no language changes: what holds passwords, and the system's own settings.
var never = regexp.MustCompile(`(?i)^(?:com\.apple\.(?:passwords|keychainaccess|systempreferences|systemsettings.*|securityagent|authenticationservices.*|loginwindow)|com\.(?:1password|agilebits)\..*|com\.bitwarden\..*|com\.lastpass\..*|com\.dashlane\..*|org\.keepassxc\..*|me\.proton\.pass.*|in\.sinew\.enpass.*|com\.callpod\.keeper.*|com\.nordpass\..*|com\.markmcguill\.strongbox.*)$`)

const finder = "com.apple.finder"

// traits are what is known of an app by where it lies.
type traits struct {
	browses bool // it opens web addresses
	silent  bool // it tells what is on its pages only once it is asked to
}

// Front is the app in front of the person.
func (h *Hands) Front(ctx context.Context) (act.App, error) {
	return look(ctx, func() act.App { app, _ := h.app(C.apps_front()); return app })
}

// app is an app in the shared words, and where it lies.
func (h *Hands) app(a C.apps_app) (act.App, string) {
	name, id, path := text(a.name), text(a.id), text(a.path)
	return act.App{PID: int(a.pid), Name: name, Kind: h.kind(id, path)}, path
}

func (h *Hands) kind(id, path string) act.AppKind {
	switch {
	case never.MatchString(id):
		return act.Locked
	case id == finder:
		return act.Files
	case path != "" && h.traits(path).browses:
		return act.Browser
	}
	return act.Plain
}

// traits looks them up once for each app.
func (h *Hands) traits(path string) traits {
	t, known := h.kinds[path]
	if !known {
		c := C.CString(path)
		defer C.free(unsafe.Pointer(c))
		// Whatever is built from Chrome carries this file.
		engine, _ := filepath.Glob(filepath.Join(path, "Contents/Frameworks/*.framework/Versions/*/Resources/icudtl.dat"))
		t = traits{browses: C.apps_browses(c) != 0, silent: len(engine) > 0}
		h.kinds[path] = t
	}
	return t
}

// wake asks an app that tells nothing of its pages to do so, once, and says
// whether it was asked just now.
func (h *Hands) wake(ctx context.Context, app act.App) (asked bool) {
	_ = first(ctx, func() {
		_, path := h.app(C.apps_of(C.int(app.PID)))
		if path == "" || !h.traits(path).silent {
			return
		}
		if asked = !h.woken[app.PID]; asked {
			h.woken[app.PID] = true
			C.ax_wake(C.int(app.PID), 1) // Chrome says no and does it all the same
		}
	})
	return asked
}

// places are where apps lie. Those in a folder of one of them are found too.
var places = func() []string {
	home, _ := os.UserHomeDir()
	return []string{"/Applications", filepath.Join(home, "Applications"), "/System/Applications", "/System/Library/CoreServices/Finder.app"}
}

// Installed is an app by its name, or by the end of it: "Code" is Visual Studio
// Code. One that has just that name comes first.
func (h *Hands) Installed(name string) (string, bool) {
	path, ok := find(name)
	if !ok {
		return "", false
	}
	return called(path), true
}

func called(path string) string { return strings.TrimSuffix(filepath.Base(path), ".app") }

func find(name string) (path string, ok bool) {
	for _, place := range places() {
		for _, under := range []string{"", "*.app", "*/*.app"} {
			all, _ := filepath.Glob(filepath.Join(place, under))
			for _, p := range all {
				switch {
				case filepath.Ext(p) != ".app":
				case words.Fold(called(p)) == words.Fold(name):
					return p, true
				case path == "" && words.Ends(called(p), name):
					path = p
				}
			}
		}
	}
	return path, path != ""
}

// Launch opens an app, or brings it to the front with a window.
func (h *Hands) Launch(ctx context.Context, name string) error {
	path, ok := find(name)
	if !ok {
		return fmt.Errorf("there is no app called %s", name)
	}
	c := C.CString(path)
	defer C.free(unsafe.Pointer(c))
	return opens(ctx, func(what C.uintptr_t) { C.apps_open(c, what) })
}

// Browse opens an address in app when that is a browser, else in the one the
// person uses.
func (h *Hands) Browse(ctx context.Context, address string, app act.App) error {
	if !strings.HasPrefix(address, "https://") && !strings.HasPrefix(address, "http://") {
		return errors.New("that is no web address") // other kinds open apps, and may have them do something
	}
	a := C.CString(address)
	defer C.free(unsafe.Pointer(a))
	return opens(ctx, func(what C.uintptr_t) {
		path := ""
		if app.Kind == act.Browser {
			_, path = h.app(C.apps_of(C.int(app.PID)))
		}
		if path == "" {
			path = text(C.apps_browser())
		}
		p := C.CString(path)
		defer C.free(unsafe.Pointer(p))
		C.apps_browse(a, p, what)
	})
}

// opens has macOS open something, and waits until it says how that went.
func opens(ctx context.Context, open func(what C.uintptr_t)) error {
	over := make(chan error, 1)
	if err := first(ctx, func() { open(C.uintptr_t(cgo.NewHandle(over))) }); err != nil {
		return err
	}
	select {
	case err := <-over:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

//export handsOpened
func handsOpened(what C.uintptr_t, why *C.char) {
	h := cgo.Handle(what)
	defer h.Delete()
	over, ok := h.Value().(chan error)
	switch {
	case !ok:
	case why == nil:
		over <- nil
	default:
		over <- errors.New(C.GoString(why))
	}
}
