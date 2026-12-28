//go:build darwin

package sound

/*
#include <stdlib.h>
#include "listen.h"
*/
import "C"

import (
	"context"
	"errors"
	"iter"
	"runtime/cgo"
	"time"
	"unsafe"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// Voice is macOS's own. It has one for many languages, and people may get more in System
// Settings. It needs macOS's main loop (hands.Main).
type Voice struct{}

var _ speech.Voice = Voice{}

// For is the name of the voice for a language, or none.
func (Voice) For(language string) string {
	l := C.CString(language)
	defer C.free(unsafe.Pointer(l))
	name := C.voice_of(l)
	if name == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(name))
	return C.GoString(name)
}

var (
	errNoVoice = errors.New("macOS has no voice for that language")
	errSilent  = errors.New("the voices of macOS do not answer")
)

// silentFor is how long macOS may take for the next piece. The first one of all takes it
// half a second.
const silentFor = 5 * time.Second

// Say is as speech.Voice says.
func (v Voice) Say(ctx context.Context, words, language string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		if v.For(language) == "" {
			yield(nil, errNoVoice)
			return
		}
		made := make(chan []byte, 1<<12) // more than a sentence has
		h := cgo.NewHandle(made)
		w, l := C.CString(words), C.CString(language)
		say := C.say_start(C.uintptr_t(h), w, l, speech.Says)
		C.free(unsafe.Pointer(w))
		C.free(unsafe.Pointer(l))
		defer h.Delete()
		defer C.say_stop(say)
		for {
			select {
			case sound, more := <-made:
				if !more || !yield(sound, nil) {
					return
				}
			case <-time.After(silentFor):
				yield(nil, errSilent)
				return
			case <-ctx.Done():
				yield(nil, ctx.Err())
				return
			}
		}
	}
}

//export sayMade
func sayMade(h C.uintptr_t, sound unsafe.Pointer, n C.int) {
	select {
	case of[chan []byte](h) <- C.GoBytes(sound, n):
	default: // nobody takes it
	}
}

//export sayOver
func sayOver(h C.uintptr_t) { close(of[chan []byte](h)) }
