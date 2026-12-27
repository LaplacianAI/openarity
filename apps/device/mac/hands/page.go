//go:build darwin

package hands

/*
#include "ax.h"
*/
import "C"

import (
	"context"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// Page is a web page, as its browser tells of it. One that does not say whether
// it is all there is taken to be.
func (h *Hands) Page(ctx context.Context, _ act.App, page screen.Item) (act.Page, error) {
	var p act.Page
	err := work(ctx, page, func(el C.AXUIElementRef) error {
		p = act.Page{Address: text(C.ax_address(el)), Loaded: C.ax_loaded(el) != 0, Words: text(C.ax_words(el))}
		return nil
	})
	return p, err
}
