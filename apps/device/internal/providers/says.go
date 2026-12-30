package providers

import (
	"context"
	"fmt"
	"iter"
	"slices"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// Voice is whoever reads answers out now.
func (s *Set) Voice() speech.Voice { return voice{s} }

// VoiceFor is the voice of this computer for a language, by its name, or none.
func (s *Set) VoiceFor(language string) string {
	if s.own.Voice == nil {
		return ""
	}
	return s.own.Voice.For(language)
}

// CanSay is whether somebody has a voice for a language: whom they chose, or this computer.
func (s *Set) CanSay(language string) bool {
	s.mu.Lock()
	f, in := s.says, s.in
	s.mu.Unlock()
	return f != nil && in(language) || s.VoiceFor(language) != ""
}

type voice struct{ *Set }

// Say is as speech.Voice says. Where one that is somewhere else has no sound after 2 s, or
// no voice for a language, one of this computer says it.
func (v voice) Say(ctx context.Context, words, language string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		v.mu.Lock()
		f, in := v.says, v.in
		v.mu.Unlock()
		here := v.VoiceFor(language) != ""
		if f == nil || !in(language) {
			v.saysHere(ctx, words, language, here, noVoice(language), yield)
			return
		}
		if here && failed(v.Set, f, func() { v.begins(context.WithoutCancel(ctx), f, words, language) }) {
			v.saysHere(ctx, words, language, here, nil, yield)
			return
		}
		began, first := time.Now(), true
		in2, over := context.WithCancel(ctx)
		defer over()
		late := time.AfterFunc(farMost, func() {
			if !v.once { // a try has all the time that it is given
				over()
			}
		})
		for sound, err := range f.by.Say(in2, words, language) {
			switch {
			case ctx.Err() != nil:
				yield(nil, ctx.Err())
				return
			case err != nil && first: // nothing was heard of it
				worked(v.Set, f, err)
				v.saysHere(ctx, words, language, here, err, yield)
				return
			case first:
				late.Stop()
				worked(v.Set, f, nil)
				v.done(Says, began)
				first = false
			}
			if !yield(sound, err) || err != nil {
				return
			}
		}
	}
}

// begins finds out whether one that is somewhere else speaks again. Nobody hears it.
func (v voice) begins(ctx context.Context, f *far[speech.Voice], words, language string) {
	ctx, over := v.farFor(ctx)
	defer over()
	for _, err := range f.by.Say(ctx, words, language) {
		worked(v.Set, f, err)
		return
	}
}

// saysHere has a voice of this computer say it, or tells why nobody does.
func (v voice) saysHere(ctx context.Context, words, language string, here bool, why error, yield func([]byte, error) bool) {
	if !here {
		yield(nil, why)
		return
	}
	began, first := time.Now(), true
	for sound, err := range v.own.Voice.Say(ctx, words, language) {
		if first && err == nil {
			v.done(Says, began)
			first = false
		}
		if !yield(sound, err) {
			return
		}
	}
}

func noVoice(language string) error {
	i := slices.IndexFunc(speech.Languages, func(l speech.Language) bool { return l.Code == language })
	if i < 0 {
		return fmt.Errorf("nobody speaks %s here", language)
	}
	return fmt.Errorf("there is no voice for %s here", speech.Languages[i].Name)
}
