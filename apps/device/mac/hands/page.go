//go:build darwin

package hands

/*
#include "ax.h"
*/
import "C"

import (
	"context"
	"runtime"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// Page is a web page, as its browser tells of it. One that does not say whether
// it is all there is taken to be.
func (h *Hands) Page(ctx context.Context, _ act.App, page screen.Item) (act.Page, error) {
	type told struct {
		page act.Page
		err  error
	}
	t, err := look(ctx, func() told {
		defer runtime.KeepAlive(page)
		el, err := of(page)
		if err != nil {
			return told{err: err}
		}
		p := act.Page{Address: text(C.ax_address(el)), Loaded: C.ax_loaded(el) != 0, Words: text(C.ax_words(el))}
		return told{page: p, err: why(C.ax_answers(el))} // one that is gone, or hangs, tells nothing either
	})
	if err != nil {
		return act.Page{}, err
	}
	return t.page, t.err
}
