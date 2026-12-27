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
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// arrivesIn is how long a field may take to hold what was put in it. A web page
// tells of it a moment later.
const arrivesIn = 400 * time.Millisecond

var errSecret = errors.New("that is a password box")

// Write has the text in the field as if it had been typed there, but all at once:
// the end that is to go is marked and replaced. What does not offer that is given all
// it is to hold, and else it is typed. The next way is taken only where the field
// still holds what it did, or it would have the text twice.
func (h *Hands) Write(ctx context.Context, app act.App, field screen.Item, keep int, s string) error {
	if field.Kind == screen.Password {
		return errSecret
	}
	var was string
	var from, count int
	if err := work(ctx, field, func(el C.AXUIElementRef) (err error) {
		now, ok := again(field)
		if !ok {
			return errGone
		}
		was = now.Lines
		from, count, err = end(el, was, keep)
		return err
	}); err != nil {
		return err
	}
	if words.Same(string([]rune(was)[:keep])+s, was) {
		return nil
	}
	for _, way := range ways(app, field, was, keep, from, count, s) {
		switch err := work(ctx, field, way); {
		case errors.Is(err, errCannot):
			continue
		case err != nil:
			return err
		}
		if there, err := h.arrives(ctx, field, was); there || err != nil {
			return err
		}
	}
	return work(ctx, field, func(el C.AXUIElementRef) error { return typeIn(app, el, from, count, s) })
}

// ways are how a field may take a text at once, the first of them first.
func ways(app act.App, field screen.Item, was string, keep, from, count int, s string) []func(C.AXUIElementRef) error {
	all := []func(C.AXUIElementRef) error{func(el C.AXUIElementRef) error { return replace(app, el, from, count, s, false) }}
	whole := func(el C.AXUIElementRef) error { return put(el, s) }
	switch h, _ := field.Ref.(hold); {
	case h.in == nil || h.in.items()[h.at].web == 0:
		if from == 0 {
			all = append(all, whole)
		}
	case from == 0: // a page is told of that as of any other change of it
		all = append([]func(C.AXUIElementRef) error{whole}, all...)
	default:
		// It has to have something marked, so the last sign goes with it.
		sign := lastSign(string([]rune(was)[:keep]))
		all = append([]func(C.AXUIElementRef) error{func(el C.AXUIElementRef) error {
			return replace(app, el, from-length(sign), count+length(sign), sign+s, true)
		}}, all...)
	}
	return all
}

// lastSign is the last sign of a text as a person sees it, which may be several
// letters: a letter with its marks, or a face of two parts.
func lastSign(s string) string {
	r := []rune(s)
	at := len(r)
	for at > 0 {
		at--
		joined := at > 0 && (r[at-1] == '\u200d' || r[at] == '\u200d' || r[at] >= 0x1F3FB && r[at] <= 0x1F3FF || unicode.In(r[at], unicode.M))
		if !joined {
			break
		}
	}
	return string(r[at:])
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

// arrives waits until a field holds something else than it did.
func (h *Hands) arrives(ctx context.Context, field screen.Item, was string) (bool, error) {
	for began := time.Now(); time.Since(began) < arrivesIn; {
		if now, err := h.now(ctx, field); err != nil || !words.Same(now, was) {
			return true, err
		}
		if err := pause(ctx, 5*time.Millisecond); err != nil {
			return false, err
		}
	}
	return false, nil
}

// now is what a field holds this moment.
func (h *Hands) now(ctx context.Context, field screen.Item) (string, error) {
	now, ok := field, false
	if err := first(ctx, func() { now, ok = again(field) }); err != nil {
		return "", err
	}
	if !ok {
		return "", errGone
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

func replace(app act.App, el C.AXUIElementRef, from, count int, s string, web bool) error {
	if err := why(C.ax_cursor(C.int(app.PID), el)); err != nil {
		return err
	}
	if err := why(C.ax_mark(el, C.long(from), C.long(count))); err != nil {
		return err
	}
	c := C.CString(s)
	defer C.free(unsafe.Pointer(c))
	if web {
		return why(C.ax_swap(el, c))
	}
	return why(C.ax_replace(el, c))
}

func put(el C.AXUIElementRef, s string) error {
	c := C.CString(s)
	defer C.free(unsafe.Pointer(c))
	return why(C.ax_put(el, c))
}

// typeIn types a text letter by letter where the cursor was put, and nowhere
// else.
func typeIn(app act.App, el C.AXUIElementRef, from, count int, s string) error {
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
