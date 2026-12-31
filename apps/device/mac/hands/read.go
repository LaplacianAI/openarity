//go:build darwin

package hands

/*
#include "ax.h"
*/
import "C"

import (
	"context"
	"errors"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// kinds are macOS's words for what is in a window, in the shared ones. What is
// not here holds other things and does nothing itself.
var kinds = map[string]screen.Kind{
	"AXWindow": screen.Window, "AXSheet": screen.Dialog, "AXWebArea": screen.Page,
	"AXButton": screen.Button, "AXMenuButton": screen.Button, "AXPopUpButton": screen.Button, "AXDisclosureTriangle": screen.Button,
	"AXLink": screen.Link, "AXCheckBox": screen.Checkbox, "AXRadioButton": screen.Choice, "AXRow": screen.Row,
	"AXTextField": screen.Field, "AXComboBox": screen.Field, "AXTextArea": screen.Document,
	"AXStaticText": screen.Text, "AXHeading": screen.Heading, "AXImage": screen.Image,
	"AXMenuBarItem": screen.MenuName, "AXMenu": screen.Menu, "AXMenuItem": screen.Command,
}

// special are those that are something else than their role says.
var special = map[string]screen.Kind{"AXSearchField": screen.Search, "AXSecureTextField": screen.Password}

func kindOf(it C.ax_item) screen.Kind {
	if k, ok := special[C.GoString(it.subrole)]; ok {
		return k
	}
	if k, ok := kinds[C.GoString(it.role)]; ok && it.idle == 0 {
		return k
	}
	return screen.Group
}

// Read is the window in front of an app, on whatever desktop it is.
func (h *Hands) Read(ctx context.Context, app act.App) (screen.View, error) {
	r, err := h.window(ctx, app)
	if err != nil {
		return nil, err
	}
	v := r.view()
	if v.First(screen.Page) < 0 && h.wake(ctx, app) {
		for began := time.Now(); v.First(screen.Page) < 0 && time.Since(began) < wakesIn; {
			if err := pause(ctx, 50*time.Millisecond); err != nil {
				return nil, err
			}
			if r, err = h.window(ctx, app); err != nil {
				return nil, err
			}
			v = r.view()
		}
	}
	return v, nil
}

// window reads the window in front of an app. macOS slows down one that lies
// idle behind others, so its first answer may come too late: asked again, it is
// awake.
func (h *Hands) window(ctx context.Context, app act.App) (r *reading, err error) {
	for range 2 {
		if r, err = look(ctx, func() *reading { return newReading(C.ax_window(C.int(app.PID), C.double(readsIn.Seconds()))) }); err != nil {
			return nil, err
		}
		if err = r.whole(); !errors.Is(err, errStuck) {
			break
		}
	}
	if err == nil && r.of.n == 0 {
		err = act.ErrNoWindow
	}
	return r, err
}

// whole is why a reading cannot be gone by. Of one that was cut nobody knows
// what is missing: another Delete, or that the button is there twice.
func (r *reading) whole() error {
	if r.of.cut != 0 {
		return errStuck
	}
	return why(r.of.error)
}

// view is the reading in the shared words.
func (r *reading) view() screen.View {
	items := make([]screen.Item, int(r.of.n))
	for i, it := range r.items() {
		items[i] = item(it)
		items[i].Ref = hold{r, i}
	}
	for i := len(items) - 1; i > 0; i-- { // a box in front has no name: what it says first is one
		if t := items[i]; t.Kind == screen.Text && t.Value != "" {
			for p := t.Parent; p > 0; p = items[p].Parent {
				if items[p].Kind == screen.Dialog && C.GoString(r.items()[p].name) == "" {
					items[p].Name = t.Value
				}
			}
		}
	}
	return screen.New(items)
}

func item(it C.ax_item) screen.Item {
	t := screen.Item{
		Kind: kindOf(it), Name: C.GoString(it.name), Value: C.GoString(it.value), Hint: C.GoString(it.hint), To: C.GoString(it.to),
		Enabled: it.enabled != 0, Focused: it.focused != 0, Parent: int(it.parent),
		X: float64(it.x), Y: float64(it.y), W: float64(it.w), H: float64(it.h),
	}
	if role := C.GoString(it.role); role == "AXSlider" || role == "AXIncrementor" {
		t.Turns = true
	}
	switch {
	case t.Kind.TakesText():
		t.Lines = t.Value
	case it.on == 0:
		t.State = screen.Off
	case it.on == 1:
		t.State = screen.On
	}
	return t
}

// Menus are the commands of an app that can be told: not the pages the person was
// on, nor the files they had open.
func (h *Hands) Menus(ctx context.Context, app act.App) (screen.Menus, error) {
	return menus(ctx, app, false)
}

func menus(ctx context.Context, app act.App, every bool) (screen.Menus, error) {
	r, err := look(ctx, func() *reading {
		return newReading(C.ax_menus(C.int(app.PID), C.double(readsIn.Seconds()), flag(every)))
	})
	if err != nil {
		return nil, err
	}
	if err := r.whole(); err != nil {
		return nil, err
	}
	out := make(screen.Menus, int(r.of.n))
	for i, it := range r.items() {
		out[i] = screen.Item{Kind: kindOf(it), Name: C.GoString(it.name), Enabled: it.enabled != 0, Parent: int(it.parent), Ref: hold{r, i}}
		if k, ok := keysOf(it); ok {
			out[i].Hint = k.String()
		}
	}
	return out, nil
}

// Shortcut is the command that keys stand for, out of all the menus: also one
// that no agent is told of, as its name says what the keys would do.
func (h *Hands) Shortcut(ctx context.Context, app act.App, k steps.Keys) (command screen.Item, is bool, err error) {
	all, err := menus(ctx, app, true)
	if err != nil {
		return screen.Item{}, false, err
	}
	for _, it := range all {
		if it.Hint == k.String() {
			return it, true, nil
		}
	}
	return screen.Item{}, false, nil
}

func flag(on bool) C.int {
	if on {
		return 1
	}
	return 0
}

func pause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
