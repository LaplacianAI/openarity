package providers

import (
	"context"
	"errors"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// stepsIn is how long one that is somewhere else has to hear them, before the ear on this
// computer does.
const stepsIn = 2 * time.Second

var errDeaf = errors.New("nobody hears you yet")

// Ear is whoever hears them now.
func (s *Set) Ear() speech.Ear { return ear{s} }

type ear struct{ *Set }

func (e ear) now() (*far[speech.Ear], Chosen) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.hears, e.chosen
}

// Far is whether it is somewhere else.
func (e ear) Far() bool {
	f, _ := e.now()
	return f != nil
}

// There is whether it hears them at once.
func (e ear) There() bool { return e.Far() || is(e.ear) }

// is whether there is one on this computer, and it can be asked by now.
func is(by any) bool {
	may, comes := by.(interface{ There() bool })
	return by != nil && (!comes || may.There())
}

func (e ear) Words(ctx context.Context, sound []byte, how speech.How) (words string, unsure bool, err error) {
	defer func() {
		if speech.Phantom(words) {
			words, unsure = "", false
		}
	}()
	f, chosen := e.now()
	how.Languages = chosen.Speaks
	if f == nil {
		return e.hearsHere(ctx, sound, how, errDeaf)
	}
	told, began := how, time.Now()
	if chosen.Alone {
		told.Names = nil
	}
	hears := func(ctx context.Context) (string, bool, error) {
		in, done := context.WithTimeout(ctx, stepsIn)
		defer done()
		words, unsure, err := f.by.Words(in, sound, told)
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		worked(e.Set, f, err)
		return words, unsure, err
	}
	if fails, find := e.failed(f); fails { // nobody waits for it again before it works
		if find {
			go func() {
				_, _, _ = hears(context.WithoutCancel(ctx))
				e.mu.Lock()
				defer e.mu.Unlock()
				f.tried = false
			}()
		}
		return e.hearsHere(ctx, sound, how, errDeaf)
	}
	if words, unsure, err = hears(ctx); err != nil && ctx.Err() == nil {
		return e.hearsHere(ctx, sound, how, err)
	}
	if err == nil {
		e.done(Hears, began)
	}
	return words, unsure, err
}

// failed is whether one did not answer the last time, and the ear here can hear them. find
// is that nobody finds out yet whether it does again.
func (e ear) failed(f *far[speech.Ear]) (fails, find bool) {
	here := is(e.ear)
	e.mu.Lock()
	defer e.mu.Unlock()
	fails = f.fails && here
	find = fails && !f.tried
	f.tried = f.tried || find
	return fails, find
}

// hearsHere is the ear on this computer, or why nobody hears them where there is none.
func (e ear) hearsHere(ctx context.Context, sound []byte, how speech.How, why error) (string, bool, error) {
	if !is(e.ear) {
		return "", false, why
	}
	began := time.Now()
	words, unsure, err := e.ear.Words(ctx, sound, how)
	if err == nil {
		e.done(Hears, began)
	}
	return words, unsure, err
}
