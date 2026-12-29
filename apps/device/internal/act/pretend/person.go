package pretend

import (
	"context"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// Unseen is a person who lets nobody see a window. A test whose person is asked of none has it in
// theirs.
type Unseen struct{}

func (Unseen) MaySee(context.Context, act.App, bool) (bool, error) { return false, nil }
func (Unseen) Sees(act.App) bool                                   { return false }
func (Unseen) NoPictures()                                         {}
func (Unseen) Waits(act.App, bool)                                 {}
func (Unseen) Aims(act.Mouse)                                      {}
