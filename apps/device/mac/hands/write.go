//go:build darwin

package hands

/*
#include <stdlib.h>
#include "ax.h"
*/
import "C"

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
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

// settlesIn is how long a field may take to have the cursor, where no page does.
const settlesIn = 400 * time.Millisecond

var errSecret = errors.New("that is a password box")

// Write has the text in the field as if it had been typed there, but all at once:
// the end that is to go is marked and replaced. What does not offer that is given all
// it is to hold, and else it is typed. The next way is taken only where the field
// still holds what it did, or it would have the text twice. A box of a page that turns out
// to be for formatted text once it was given all of it has that typed over (ax_formatted).
func (h *Hands) Write(ctx context.Context, app act.App, field screen.Item, keep int, s string) error {
	var was string
	var all []way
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
				all = append(ways(app, field, was, keep, from, count, s), way{do: func(el C.AXUIElementRef) error {
					return typeIn(app, el, pageOf(field), from, count, was, s)
				}})
			}
			return all[n].do(el)
		})
		switch {
		case errors.Is(err, errCannot) && n < len(all)-1: // this way alone
			continue
		case err != nil || there:
			return err
		}
		tried = true
		ctx := ctx
		if all[n].whole { // what the page may not know of is not left standing, also where the work stops
			ctx = context.WithoutCancel(ctx)
		}
		if err := h.arrives(ctx, field, was); err != nil {
			return err
		}
		if all[n].whole {
			if over, err := h.typedOver(ctx, app, field, was, string([]rune(was)[:keep])+s); over || err != nil {
				return err
			}
		}
	}
	return nil // what comes of it shows in the window
}

// way is one how a field may take a text. whole is that it is given all it is to hold.
type way struct {
	do    func(C.AXUIElementRef) error
	whole bool
}

// typedOver types all of a text over what a box of a page was given, where the page was not
// told of that, and says whether it did. What cannot be typed there is not left standing:
// it would look written, and go nowhere.
func (h *Hands) typedOver(ctx context.Context, app act.App, field screen.Item, was, all string) (over bool, err error) {
	page := pageOf(field)
	if page == 0 {
		return false, nil
	}
	err = work(ctx, field, func(el C.AXUIElementRef) error {
		if over = C.ax_formatted(el) != 0; !over {
			return nil
		}
		now, ok := again(field)
		switch {
		case !ok || !words.Same(now.Lines, all) && !words.Same(now.Lines, was):
			return act.ErrChanged
		case now.Kind == screen.Password:
			return errSecret
		}
		_, count, err := end(el, now.Lines, 0)
		if err == nil {
			err = typeIn(app, el, page, 0, count, now.Lines, all)
		}
		if err != nil {
			return errors.Join(err, put(el, was))
		}
		return nil
	})
	return over, err
}

// ways are how a field may take a text at once: in place of what is marked, or with all
// of it given anew, where that loses nothing of how the text that stays is set.
func ways(app act.App, field screen.Item, was string, keep, from, count int, s string) []way {
	page := pageOf(field)
	return []way{
		{do: func(el C.AXUIElementRef) error { return replace(app, el, page, from, count, s) }},
		{whole: true, do: func(el C.AXUIElementRef) error {
			if page == 0 && from > 0 || page != 0 && (C.ax_parts(el, flag(from > 0)) != 0 || C.ax_formatted(el) != 0) {
				return errCannot
			}
			return put(el, string([]rune(was)[:keep])+s)
		}},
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
	if err := cursor(app, el, page); err != nil {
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
// of them there. holds is what the field holds.
func typeIn(app act.App, el, page C.AXUIElementRef, from, count int, holds, s string) error {
	if page != 0 && !inFront(app) {
		return behind(app)
	}
	if err := cursor(app, el, page); err != nil {
		return err
	}
	if page != 0 && !inFront(app) { // they went elsewhere meanwhile
		return behind(app)
	}
	if err := mark(app, el, page, from, count, holds); err != nil {
		return err
	}
	if s == "" && count > 0 {
		return key(app, steps.Keys{Key: "delete"})
	}
	if u := utf16.Encode([]rune(steps.Letters(s))); len(u) > 0 {
		C.ax_letters(C.int(app.PID), (*C.UniChar)(unsafe.Pointer(&u[0])), C.int(len(u)))
	}
	return nil
}

// cursor puts the cursor in a field. Most have it within a few thousandths of a second, and
// on a busy Mac it was seen to take a quarter of one. A page is waited for longer, as what
// is typed there has no other way in.
func cursor(app act.App, el, page C.AXUIElementRef) error {
	most, began := settlesIn, time.Now()
	if page != 0 {
		most = arrivesIn
	}
	err := why(C.ax_cursor(C.int(app.PID), el, C.double(most.Seconds())))
	if errors.Is(err, errCannot) {
		return fmt.Errorf("%w: it did not have the cursor after %v", errCannot, time.Since(began).Round(time.Millisecond))
	}
	return err
}

func behind(app act.App) error {
	return fmt.Errorf("%s takes typing there only while it is in front: open it first, then type again", app.Name)
}

// mark marks a part of a field, or puts the cursor at its end where there is nothing to
// mark. Where a page draws something beside the text, all of its box can be marked by the
// keys for it alone. What they marked has to be what the field holds, and nothing else of
// the page: it is about to go.
func mark(app act.App, el, page C.AXUIElementRef, from, count int, holds string) error {
	err := why(C.ax_mark(el, C.long(from), C.long(count)))
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, errCannot):
		return err
	case count == 0:
		return key(app, steps.Keys{Key: "down", Mods: steps.Main}) // to its end
	case from > 0 || page == 0:
		return err // it would stand beside what is to go
	}
	marked, err := markAll(app, el)
	if err == nil && words.Same(marked, holds) {
		return nil
	}
	return errors.Join(cmp.Or(err, errors.New("what it holds could not be marked, and so nothing was typed")), unmark(app, el, count))
}

// markAll marks all of the box that has the cursor, and says what that is.
func markAll(app act.App, el C.AXUIElementRef) (string, error) {
	if err := key(app, steps.Keys{Key: "a", Mods: steps.Main}); err != nil {
		return "", err
	}
	marked := C.ax_marked(el)
	if marked == nil {
		return "", errors.New("it does not say what is marked in it")
	}
	return text(marked), nil
}

// unmark puts the cursor behind what a field holds. Were that left marked, the next key they
// press would take its place.
func unmark(app act.App, el C.AXUIElementRef, count int) error {
	return mark(app, el, 0, count, 0, "")
}

// Blank is whether a field holds nothing where it shows some text: the hint that a page draws
// in a box of its own, of which nothing can be marked. It is true only where the box says so.
func (h *Hands) Blank(ctx context.Context, app act.App, field screen.Item) (blank bool, err error) {
	page := pageOf(field)
	if page == 0 {
		return false, nil
	}
	err = work(ctx, field, func(el C.AXUIElementRef) (err error) {
		now, ok := again(field)
		if !ok {
			return act.ErrChanged
		}
		if now.Kind == screen.Password || C.ax_formatted(el) == 0 {
			return nil
		}
		if !inFront(app) {
			return behind(app) // nothing but typing gets in there either
		}
		_, count, err := end(el, now.Lines, 0)
		if err != nil || count == 0 {
			return err
		}
		if err := cursor(app, el, page); err != nil {
			return err
		}
		defer func() {
			if !blank {
				err = errors.Join(err, unmark(app, el, count))
			}
		}()
		switch err := why(C.ax_mark(el, 0, C.long(count))); {
		case err == nil:
			return nil
		case !errors.Is(err, errCannot):
			return err
		}
		marked, err := markAll(app, el)
		if err == nil && !inFront(app) { // they went elsewhere meanwhile, where nothing is marked by keys
			return behind(app)
		}
		blank = err == nil && strings.TrimSpace(marked) == "" // an empty line can be
		return err
	})
	return blank, err
}
