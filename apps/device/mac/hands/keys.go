//go:build darwin

package hands

/*
#include "ax.h"
#include "apps.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// codes are the keys that write no sign, by their place, which is the same on
// every keyboard. macOS calls some by a sign of their own in a menu.
var codes = map[string]C.int{
	"return": 36, "tab": 48, "space": 49, "delete": 51, "esc": 53, "home": 115, "page up": 116, "end": 119, "page down": 121,
	"left": 123, "right": 124, "down": 125, "up": 126,
}

var signs = map[string]string{
	"\r": "return", "\n": "return", "\x03": "return", "\t": "tab", " ": "space", "\b": "delete", "\x7f": "delete", "\x1b": "esc",
	"\uf700": "up", "\uf701": "down", "\uf702": "left", "\uf703": "right", "\uf729": "home", "\uf72b": "end", "\uf72c": "page up", "\uf72d": "page down",
	"+": "=",
}

// keysOf is the keys that a command of the menus says it has.
func keysOf(it C.ax_item) (steps.Keys, bool) {
	if it.mods < 0 {
		return steps.Keys{}, false
	}
	k := steps.Keys{Key: strings.ToLower(C.GoString(it.value))}
	if name, ok := signs[k.Key]; ok {
		k.Key = name
	}
	for name, code := range codes {
		if k.Key == "" && it.code == code {
			k.Key = name
		}
	}
	for bit, held := range map[C.int]steps.Mods{1: steps.Shift, 2: steps.Option, 4: steps.Control} {
		if it.mods&bit != 0 {
			k.Mods |= held
		}
	}
	if it.mods&8 == 0 { // this one says that ⌘ is not held
		k.Mods |= steps.Main
	}
	return k, k.Key != ""
}

// Keys presses keys in one app alone, wherever its cursor is.
func (h *Hands) Keys(ctx context.Context, app act.App, k steps.Keys) (err error) {
	if app.PID <= 0 {
		return gone{} // they would go to whatever is in front
	}
	if not := first(ctx, func() { err = key(app, k) }); not != nil {
		return not
	}
	return err
}

// Back is the command of the menus for it, which browsers, the Finder and many others
// have, or its keys.
func (h *Hands) Back(ctx context.Context, app act.App) error {
	k := steps.Keys{Key: "[", Mods: steps.Main}
	switch it, ok, err := h.Shortcut(ctx, app, k); {
	case err != nil:
		return fmt.Errorf("its menus could not be read, and so nobody knows how it goes back: %w", err)
	case ok && !it.Enabled:
		return errors.New("there is nothing to go back to")
	case ok:
		return h.Press(ctx, app, it)
	}
	return h.Keys(ctx, app, k) // no command has them, so they do no harm
}

// KeysIn presses keys in a field while each box is as it was read. Return in a
// field of one line is done by its name, as a press is.
func (h *Hands) KeysIn(ctx context.Context, app act.App, k steps.Keys, field screen.Item, boxes []screen.Item) error {
	return work(ctx, field, func(el C.AXUIElementRef) error {
		byName := k == (steps.Keys{Key: "return"}) && field.Kind != screen.Document && C.ax_confirms(el) != 0
		if !byName {
			if err := why(C.ax_cursor(C.int(app.PID), el)); err != nil {
				return err
			}
		}
		if _, ok := still(field); !ok || !holding(boxes) { // now, as the cursor may take a moment to get there
			return act.ErrChanged
		}
		if byName {
			return why(C.ax_confirm(el))
		}
		return key(app, k)
	})
}

// key presses keys, those of a letter where this keyboard has it.
func key(app act.App, k steps.Keys) error {
	code, named := codes[k.Key]
	sign := C.UniChar(0)
	if !named {
		sign = C.UniChar([]rune(k.Key)[0])
		if code = C.apps_key(sign); code < 0 {
			return fmt.Errorf("this keyboard has no key for %s", k.Key)
		}
	}
	held := C.CGEventFlags(0)
	for mod, flag := range map[steps.Mods]C.CGEventFlags{
		steps.Main: C.kCGEventFlagMaskCommand, steps.Shift: C.kCGEventFlagMaskShift, steps.Control: C.kCGEventFlagMaskControl, steps.Option: C.kCGEventFlagMaskAlternate,
	} {
		if k.Mods&mod != 0 {
			held |= flag
		}
	}
	if k.Mods != 0 {
		sign = 0 // what a key writes with others held is for the keyboard to say
	}
	C.ax_key(C.int(app.PID), code, sign, held)
	return nil
}
