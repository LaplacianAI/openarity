//go:build darwin

package hands

/*
#include <stdlib.h>
#include "ax.h"
#include "apps.h"
*/
import "C"

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/cgo"
	"slices"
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
var never = regexp.MustCompile(`(?i)^(?:com\.apple\.(?:passwords|keychainaccess|systempreferences|systemsettings.*|securityagent|authenticationservices.*|localauthentication.*|coreauth.*|loginwindow)|com\.(?:1password|agilebits)\..*|com\.bitwarden\..*|com\.lastpass\..*|com\.dashlane\..*|org\.keepassxc\..*|me\.proton\.pass.*|in\.sinew\.enpass.*|com\.callpod\.keeper.*|com\.nordpass\..*|com\.markmcguill\.strongbox.*|com\.hicknhacksoftware\.macpass|net\.antelle\.keeweb|com\.outercorner\..*|com\.siber\.roboform.*|pw\.buttercup\..*)$`)

// ours is this app. An agent that could press in it could say yes to itself.
const ours = "io.github.laplacianai.openarity"

func barred(id string) bool { return strings.EqualFold(id, ours) || never.MatchString(id) }

const finder = "com.apple.finder"

// traits are what is known of an app by where it lies.
type traits struct {
	name    string // as macOS shows it
	browses bool   // it opens web addresses
	silent  bool   // it tells what is on its pages only once it is asked to
}

// Front is the app in front of the person.
func (h *Hands) Front(ctx context.Context) (act.App, error) {
	return look(ctx, func() act.App { app, _ := h.app(front()); return app })
}

// front is what macOS says is in front. That may be a helper of its own that shows a note or an
// alert, which nobody works in: it is the app behind it then.
func front() C.apps_app {
	a := C.apps_front(0)
	if !passes(C.GoString(a.id)) {
		return a
	}
	frees(a)
	return C.apps_front(1)
}

// passes is whether what is in front may be passed over. Who asks for a password is not, and nor is
// an app of somebody else, as a launcher that lies over all windows: keys would go there.
func passes(id string) bool { return strings.HasPrefix(id, "com.apple.") && !barred(id) }

func frees(a C.apps_app) {
	for _, s := range []*C.char{a.name, a.id, a.path} {
		C.free(unsafe.Pointer(s))
	}
}

func inFront(app act.App) bool {
	a := front()
	frees(a)
	return int(a.pid) == app.PID
}

// app is an app in the shared words, and where it lies.
func (h *Hands) app(a C.apps_app) (act.App, string) {
	name, id, path := text(a.name), text(a.id), text(a.path)
	if path != "" { // the name it is installed under, and not the short one it may give itself
		name = cmp.Or(h.traits(path).name, name)
	}
	return act.App{PID: int(a.pid), Name: name, Kind: h.kindOf(int(a.pid), id, path)}, path
}

// kindOf is kind of an app that runs: this program, and the app it runs in, are ours by any name.
func (h *Hands) kindOf(pid int, id, path string) act.AppKind {
	if pid == os.Getpid() || pid == os.Getppid() {
		return act.Locked
	}
	return h.kind(id, path)
}

func (h *Hands) kind(id, path string) act.AppKind {
	switch {
	case barred(id):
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
		t = traits{name: nameOf(path), browses: C.apps_browses(c) != 0, silent: len(engine) > 0}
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

// places are where apps lie, one of a name before another further down. Those in a folder
// of one of them are found too, and macOS's search finds the rest (elsewhere).
var places = func() []string {
	home, _ := os.UserHomeDir()
	return []string{"/Applications", filepath.Join(home, "Applications"), "/System/Applications", "/System/Library/CoreServices/Finder.app"}
}

// Apps are all that can be opened, by the names that macOS shows for them.
func (h *Hands) Apps(ctx context.Context) ([]string, error) {
	var names []string
	for _, app := range installed(ctx, true) {
		names = append(names, app.name)
	}
	return names, ctx.Err()
}

type lies struct{ name, path string }

// installed is each app once by its name, with where it lies. Those in the usual folders
// come first, and are all where every is false: that is quicker. One that lies elsewhere,
// as among what was fetched, never takes the place of one of those: a "Photoshop" there
// is none where Adobe Photoshop is installed, and no newer version of it is either.
func installed(ctx context.Context, every bool) (all []lies) {
	seen := map[string]bool{}
	add := func(path string) {
		if filepath.Ext(path) != ".app" {
			return
		}
		if name := nameOf(path); name != "" && !seen[name] {
			seen[name] = true
			all = append(all, lies{name, path})
		}
	}
	for _, place := range places() {
		for _, under := range []string{"", "*.app", "*/*.app"} {
			some, _ := filepath.Glob(filepath.Join(place, under))
			for _, p := range some {
				add(p)
			}
		}
	}
	if !every {
		return all
	}
	usual := all
	for _, p := range elsewhere(ctx) {
		if name := nameOf(p); !slices.ContainsFunc(usual, func(app lies) bool {
			return words.SameApp(app.name, name) || words.Calls(app.name, name) >= words.Ending
		}) {
			add(p)
		}
	}
	return all
}

const (
	bundles = "kMDItemContentType == 'com.apple.application-bundle'"
	// searchIn is how long macOS's search may take. It takes a tenth of a second.
	searchIn = 2 * time.Second
)

// inner is in the path of what nobody installed as an app: a part of another, or what one
// keeps for itself.
var inner = regexp.MustCompile(`\.(?:app|framework|bundle|plugin|xpc|appex)/|/(?:Library|node_modules|DerivedData|\.[^/]+)/`)

// elsewhere is what macOS's search knows of apps in other folders. With no search, as
// where someone switched it off, it is nothing.
var elsewhere = func(ctx context.Context) (all []string) {
	ctx, late := context.WithTimeout(ctx, searchIn)
	defer late()
	out, _ := exec.CommandContext(ctx, "/usr/bin/mdfind", "-0", bundles).Output()
	for p := range strings.SplitSeq(string(out), "\x00") {
		if p != "" && !inner.MatchString(p) {
			all = append(all, p)
		}
	}
	slices.Sort(all)
	return all
}

// nameOf is an app's name as macOS shows it, in the person's language.
func nameOf(path string) string {
	c := C.CString(path)
	defer C.free(unsafe.Pointer(c))
	return text(C.apps_name(c))
}

// runningMost is how many open apps are looked through.
const runningMost = 512

// Running are the apps that are open, but for those that macOS keeps out of sight.
func (h *Hands) Running(ctx context.Context) ([]act.App, error) {
	return look(ctx, func() (all []act.App) {
		var pids [runningMost]C.int
		for _, pid := range pids[:C.apps_running(&pids[0], runningMost)] {
			if app, _ := h.app(C.apps_of(pid)); app.PID != 0 && app.Name != "" {
				all = append(all, app)
			}
		}
		return all
	})
}

// Launch opens an app, or brings it to the front with a window.
func (h *Hands) Launch(ctx context.Context, name string) (act.App, error) {
	path := ""
	for _, every := range []bool{false, true} {
		all := installed(ctx, every)
		if at := slices.IndexFunc(all, func(app lies) bool { return app.name == name }); at >= 0 {
			path = all[at].path
			break
		}
	}
	if path == "" {
		return act.App{}, fmt.Errorf("there is no app called %s", name)
	}
	c := C.CString(path)
	defer C.free(unsafe.Pointer(c))
	app := act.App{Name: name, Kind: act.Locked}
	if barred(text(C.apps_id(c))) {
		return app, nil
	}
	pid, err := opens(ctx, func(what C.uintptr_t) { C.apps_open(c, what) })
	if err != nil {
		return act.App{}, err
	}
	return look(ctx, func() act.App {
		if now, _ := h.app(C.apps_of(C.int(pid))); now.PID != 0 {
			return now
		}
		return act.App{PID: pid, Name: name} // it only started another, and is gone
	})
}

// Browse opens an address in app when that is a browser, else in the one the
// person uses.
func (h *Hands) Browse(ctx context.Context, address string, app act.App) error {
	if !strings.HasPrefix(address, "https://") && !strings.HasPrefix(address, "http://") {
		return errors.New("that is no web address") // other kinds open apps, and may have them do something
	}
	a := C.CString(address)
	defer C.free(unsafe.Pointer(a))
	_, err := opens(ctx, func(what C.uintptr_t) {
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
	return err
}

// came is what macOS says of something it was to open: the app that has it now, or why not.
type came struct {
	pid int
	err error
}

// opens has macOS open something, and waits until it says how that went.
func opens(ctx context.Context, open func(what C.uintptr_t)) (pid int, err error) {
	over := make(chan came, 1)
	if err := first(ctx, func() { open(C.uintptr_t(cgo.NewHandle(over))) }); err != nil {
		return 0, err
	}
	select {
	case is := <-over:
		return is.pid, is.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

//export handsOpened
func handsOpened(what C.uintptr_t, pid C.int, not *C.char) {
	h := cgo.Handle(what)
	defer h.Delete()
	is := came{pid: int(pid)}
	if not != nil {
		is.err = errors.New(C.GoString(not))
	}
	if over, ok := h.Value().(chan came); ok {
		over <- is
	}
}
