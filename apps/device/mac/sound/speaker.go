//go:build darwin

package sound

/*
#include "listen.h"
*/
import "C"

import (
	"context"
	"fmt"
	"iter"
	"runtime/cgo"
	"sync"
	"unsafe"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// Speaker is what is chosen in macOS to hear it by, whichever that is at the moment. It plays
// one thing at a time.
type Speaker struct {
	mu   sync.Mutex
	loud unsafe.Pointer // what plays, while something does
	held bool
}

var _ speech.Speaker = (*Speaker)(nil)

// Holds is as speech.Speaker says.
func (s *Speaker) Holds(yes bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held = yes; s.loud != nil {
		C.loud_holds(s.loud, one(yes))
	}
}

// plays is what plays from now on, or nothing.
func (s *Speaker) plays(loud unsafe.Pointer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loud = loud; loud != nil {
		C.loud_holds(loud, one(s.held))
	}
}

// Play is as speech.Speaker says.
func (s *Speaker) Play(ctx context.Context, sound iter.Seq2[[]byte, error]) error {
	over := make(chan struct{}, 1)
	h := cgo.NewHandle(over)
	defer h.Delete()
	var loud unsafe.Pointer
	if e := C.loud_start(C.uintptr_t(h), speech.Says, &loud); e != 0 { //nolint:gocritic // of what cgo makes of it
		return fmt.Errorf("nothing can be played (macOS error %d)", int(e))
	}
	s.plays(loud)
	defer func() {
		s.plays(nil)
		C.loud_stop(loud)
	}()
	played := false
	for piece, err := range sound {
		if err != nil {
			return err
		}
		if len(piece) == 0 {
			continue
		}
		if e := C.loud_put(loud, unsafe.Pointer(&piece[0]), C.int(len(piece))); e != 0 { //nolint:gosec // a sentence at most
			return fmt.Errorf("nothing can be played (macOS error %d)", int(e))
		}
		played = true
	}
	if !played {
		return nil
	}
	C.loud_end(loud)
	select {
	case <-over:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

//export loudOver
func loudOver(h C.uintptr_t) {
	select {
	case of[chan struct{}](h) <- struct{}{}:
	default:
	}
}
