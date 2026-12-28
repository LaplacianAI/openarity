//go:build darwin

package hands

/*
#include <stdlib.h>
#include "ax.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// arrivesIn is how long a field may take to hold what was put in it. A web page
// tells of it a moment later, and a slow one half a second later.
const arrivesIn = answersIn

var errSecret = errors.New("that is a password box")

// Write has the text in the field as if it had been typed there, but all at once:
// the end that is to go is marked and replaced. What does not offer that is given all
// it is to hold, and else it is typed. The next way is taken only where the field
// still holds what it did, or it would have the text twice.
func (h *Hands) Write(ctx context.Context, app act.App, field screen.Item, keep int, s string) error {
	var was string
	var all []func(C.AXUIElementRef) error
	tried, there := false, false
	for n := 0; n == 0 || n < len(all); n++ {
		err := work(ctx, field, func(el C.AXUIElementRef) error {
			now, ok := again(field)
			switch {
			case !ok || n > 0 && !words.Same(now.Lines, was):
				if !tried {
					return act.ErrChanged // they typed there themselves
				}
				there = true // the way before was taken
				return nil
			case now.Kind == screen.Password: // it may have become one since it was read
				return errSecret
			case n == 0:
				from, count, err := end(el, now.Lines, keep)
				if err != nil {
					return err
				}
				was = now.Lines
				if there = words.Same(string([]rune(was)[:keep])+s, was); there {
					return nil
				}
				last := func(el C.AXUIElementRef) error { return typeIn(app, el, pageOf(field), from, count, s) }
				all = append(ways(app, field, was, keep, from, count, s), last)
			}
			return all[n](el)
		})
		switch {
		case errors.Is(err, errCannot) && all != nil: // this way alone
			continue
		case err != nil || there:
			return err
		}
		tried = true
		if err := h.arrives(ctx, field, was); err != nil {
			return err
		}
	}
	return nil // what comes of it shows in the window
}

// ways are how a field may take a text at once: in place of what is marked, or with all
// of it given anew, where that loses nothing of how the text that stays is set.
func ways(app act.App, field screen.Item, was string, keep, from, count int, s string) []func(C.AXUIElementRef) error {
	page := pageOf(field)
	return []func(C.AXUIElementRef) error{
		func(el C.AXUIElementRef) error { return replace(app, el, page, from, count, s) },
		func(el C.AXUIElementRef) error {
			if page == 0 && from > 0 || page != 0 && C.ax_parts(el, flag(from > 0)) != 0 {
				return errCannot
			}
			return put(el, string([]rune(was)[:keep])+s)
		},
	}
}

// pageOf is the web page that an item stands in, or 0.
func pageOf(it screen.Item) C.AXUIElementRef {
	h, ok := it.Ref.(hold)
	if !ok {
		return 0
	}
	all := h.in.items()
	if at := int(all[h.at].page); at >= 0 {
		return all[at].el
	}
	return 0
}

// end is the part of a field behind the letters that stay, in macOS's counting.
func end(el C.AXUIElementRef, was string, keep int) (from, count int, err error) {
	from, count = units(was, keep), length(was)
	if from < 0 {
		return 0, 0, act.ErrChanged // it holds less than what is to stay
	}
	// Names that are things of their own count as one sign each, so that only its
	// start and its end can be told.
	if n := int(C.ax_length(el)); n >= 0 && n != count {
		if from != 0 && from != count {
			return 0, 0, errCannot
		}
		if from != 0 {
			from = n
		}
		count = n
	}
	return from, count - from, nil
}

// arrives waits until a field holds something else than it did, as long as one may take.
func (h *Hands) arrives(ctx context.Context, field screen.Item, was string) error {
	for began := time.Now(); time.Since(began) < arrivesIn; {
		if now, err := h.now(ctx, field); err != nil || !words.Same(now, was) {
			return err
		}
		if err := pause(ctx, 5*time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

// now is what a field holds this moment.
func (h *Hands) now(ctx context.Context, field screen.Item) (string, error) {
	now, ok := field, false
	if err := first(ctx, func() { now, ok = again(field) }); err != nil {
		return "", err
	}
	if !ok {
		return "", gone{}
	}
	return now.Lines, nil
}

// units is where the first letters of a text end as macOS counts, which takes many
// a sign for two. It is -1 where the text has fewer.
func units(s string, letters int) int {
	n := 0
	for _, r := range s {
		if letters == 0 {
			break
		}
		letters--
		n += utf16.RuneLen(r)
	}
	if letters > 0 {
		return -1
	}
	return n
}

func length(s string) int { return units(s, utf8.RuneCountInString(s)) }

func replace(app act.App, el, page C.AXUIElementRef, from, count int, s string) error {
	if page != 0 && C.ax_operates(page) == 0 {
		return errCannot
	}
	if err := why(C.ax_cursor(C.int(app.PID), el)); err != nil {
		return err
	}
	if err := why(C.ax_mark(el, C.long(from), C.long(count))); err != nil {
		return err
	}
	c := C.CString(s)
	defer C.free(unsafe.Pointer(c))
	if page != 0 {
		return why(C.ax_operate(page, c, flag(count > 0)))
	}
	return why(C.ax_replace(el, c))
}

func put(el C.AXUIElementRef, s string) error {
	c := C.CString(s)
	defer C.free(unsafe.Pointer(c))
	return why(C.ax_put(el, c))
}

// typeIn types a text letter by letter where the cursor was put, and nowhere
// else. A browser gives its page the keys behind another app too, but makes no text
// of them there.
func typeIn(app act.App, el, page C.AXUIElementRef, from, count int, s string) error {
	if page != 0 && !inFront(app) {
		return fmt.Errorf("%s takes typing there only while it is in front: open it first, then type again", app.Name)
	}
	if err := why(C.ax_cursor(C.int(app.PID), el)); err != nil {
		return err
	}
	if err := why(C.ax_mark(el, C.long(from), C.long(count))); err != nil {
		if count > 0 {
			return err // it would stand beside what is to go
		}
		if err := key(app, steps.Keys{Key: "down", Mods: steps.Main}); err != nil { // to its end
			return err
		}
	}
	if u := utf16.Encode([]rune(steps.Letters(s))); len(u) > 0 {
		C.ax_letters(C.int(app.PID), (*C.UniChar)(unsafe.Pointer(&u[0])), C.int(len(u)))
	}
	return nil
}
