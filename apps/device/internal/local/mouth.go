package local

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// Mouth reads out (speech.Voice) by a model on this computer, which audio.cpp runs. While that is
// not there, does not answer in time, or has no such language, the voices of the system do.
type Mouth struct {
	*Kept
	System providers.Voices // or none

	voice atomic.Pointer[string] // whose sound it speaks with, once it spoke
}

var _ providers.Voices = (*Mouth)(nil)

// Pocket is the model this app was tried with (TestTheMouthItself), with the voice of somebody from
// India: speaker p248 of the VCTK corpus, which Yamagishi, Veaux and MacDonald made for this at the
// University of Edinburgh. Both are under CC BY 4.0.
var Pocket = hub.File{
	Repo: "audio-cpp/audio.cpp-gguf", Version: "0dc9c9307387635eb7731ae879671026c6994824", Name: "PocketTTS-GGUF/english/pocket-tts-english-q8_0.gguf",
	Size: 127867968, Sum: "3f71cf6a51f93c2f2e554e98970a3f49fb9a98d0c64bed5a815e65be3d2ff588",
	Part: &hub.File{
		Repo: "kyutai/tts-voices", Version: "323332d33f997de8394f24a193e1a76df720e01a", Name: "vctk/p248_023_enhanced.wav",
		Size: 855504, Sum: "795e02903a3ffaabdb27a075f4151d19d8e7f5907a13241928283d601d775bf4",
	},
}

var (
	// silentMost is how long it may take to begin. After that the system's voice says it.
	silentMost = 2 * time.Second
	// stallsMost is how long it may stop in the middle: what is said next waits for it.
	stallsMost = 10 * time.Second
	// warmsAgain is how long it waits before it tries once more to say something, at most.
	warmsAgain = 10 * time.Second
)

const (
	// pocket is how audio.cpp calls that kind of model, and the one that runs.
	pocket = "pocket_tts"
	// soundsMost is how much of it is given at a time, in bytes.
	soundsMost = 8 << 10
)

func (m *Mouth) reads(engine, model string) []string {
	return append([]string{engine, "--model", model, "--host", "unix:" + Socket, "--family", pocket, "--model-id", pocket, "--task", "tts", "--mode", "streaming"}, m.By...)
}

// Run gets a model and its voice and runs it, until ctx ends (Kept). What it says first takes it
// longer than all after that, so it says something that nobody hears.
func (m *Mouth) Run(ctx context.Context, of hub.File, told func(at int64, waits error)) error {
	if of.Part == nil {
		return errors.New("it has no voice")
	}
	voice := of.Part.In(m.Folder)
	ctx, end := context.WithCancel(ctx)
	warmed := make(chan struct{})
	defer func() {
		end()
		<-warmed
		m.voice.Store(nil)
	}()
	go func() {
		defer close(warmed)
		again := 100 * time.Millisecond
		for ctx.Err() == nil {
			var why error
			for _, err := range m.says(ctx, "Hello.", voice) {
				why = err
			}
			if why == nil {
				m.voice.Store(&voice)
				told(of.Whole(), nil)
				return
			}
			if m.Kept.There() && ctx.Err() == nil { // its engine runs, and that is what it answers
				told(of.Whole(), why)
				again = min(2*again, warmsAgain)
			}
			select {
			case <-ctx.Done():
			case <-time.After(again):
			}
		}
	}()
	return m.run(ctx, of, m.reads, told)
}

// Plain is who speaks where they chose no model: the system, or this one where there is none.
func (m *Mouth) Plain() providers.Voices {
	if m.System == nil {
		return m
	}
	return m.System
}

// There is whether it speaks at once.
func (m *Mouth) There() bool { return m.voice.Load() != nil && m.Kept.There() }

// speaks is whether the model says something in a language.
func (m *Mouth) speaks(language string) bool {
	return m.There() && speech.Base([]string{language}) == "en"
}

// For is the name of a voice for a language, or none.
func (m *Mouth) For(language string) string {
	if m.System != nil {
		if name := m.System.For(language); name != "" {
			return name
		}
	}
	if m.speaks(language) {
		return "Pocket TTS"
	}
	return ""
}

// Say is as speech.Voice says. The engine makes one after the other, so it is asked once what is said
// before is made, and has its 2 s from then on.
func (m *Mouth) Say(ctx context.Context, words, language string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		voice := m.voice.Load()
		if voice == nil || !m.speaks(language) {
			m.system(ctx, words, language, errNotThere, yield)
			return
		}
		if earlier := speech.Before(ctx); earlier != nil {
			select {
			case <-earlier:
			case <-ctx.Done():
				yield(nil, ctx.Err())
				return
			}
		}
		on, over := context.WithCancel(ctx)
		defer over()
		late := time.AfterFunc(silentMost, over)
		defer late.Stop()
		if m.System == nil || m.System.For(language) == "" { // nobody steps in, so it has all its time
			late.Stop()
		}
		first := true
		for sound, err := range m.says(on, words, *voice) {
			late.Stop() // whoever takes the sound may be slow
			switch {
			case ctx.Err() != nil:
				yield(nil, ctx.Err())
				return
			case err != nil && first: // nothing was heard of it
				m.system(ctx, words, language, err, yield)
				return
			case first && on.Err() != nil: // it came too late
				m.system(ctx, words, language, on.Err(), yield)
				return
			}
			first = false
			if !yield(sound, err) || err != nil {
				return
			}
			late.Reset(stallsMost)
		}
	}
}

// system has a voice of the system say it, or tells why nobody does.
func (m *Mouth) system(ctx context.Context, words, language string, why error, yield func([]byte, error) bool) {
	if m.System == nil || m.System.For(language) == "" {
		yield(nil, why)
		return
	}
	for sound, err := range m.System.Say(ctx, words, language) {
		if !yield(sound, err) {
			return
		}
	}
}

// says is the sound of some words by the model, in somebody's voice.
func (m *Mouth) says(ctx context.Context, words, voice string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		by, err := m.client(ctx)
		if err != nil {
			yield(nil, err)
			return
		}
		body, err := json.Marshal(map[string]any{"model": pocket, "input": words, "voice_ref": voice, "response_format": "pcm", "stream_format": "audio"})
		if err != nil {
			yield(nil, err)
			return
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://engine/v1/audio/speech", bytes.NewReader(body))
		if err != nil {
			yield(nil, err)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := by.Do(req)
		if err != nil {
			yield(nil, fmt.Errorf("the voice cannot be reached: %w", err))
			return
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			yield(nil, fmt.Errorf("the voice answered %s", resp.Status))
			return
		}
		sound, kept, some := make([]byte, soundsMost), 0, false
		for {
			n, err := resp.Body.Read(sound[kept:])
			n += kept
			whole := n &^ 1 // a sample has two bytes
			if whole > 0 {
				some = true
				if !yield(bytes.Clone(sound[:whole]), nil) {
					return
				}
			}
			if kept = n - whole; kept > 0 {
				sound[0] = sound[whole]
			}
			switch {
			case errors.Is(err, io.EOF) && some:
				return
			case errors.Is(err, io.EOF):
				yield(nil, errors.New("the voice said nothing"))
				return
			case err != nil:
				yield(nil, fmt.Errorf("the voice broke off: %w", err))
				return
			}
		}
	}
}
