// Package elevenlabs hears and speaks by ElevenLabs.
package elevenlabs

import (
	"cmp"
	"context"
	"iter"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

const who = "ElevenLabs"

// Provider is what it offers.
var Provider = offer.Provider{ID: "elevenlabs", Name: who, Has: has, Hears: &offer.Hears{
	Says: "Scribe v2", Models: []string{"scribe_v2"},
	Ear: func(a offer.Access) speech.Ear { return &ear{Access: a} },
}, Says: &offer.Says{
	Says: "Multilingual v2: Tamil, Hindi, English and more", Models: []string{usual, "eleven_v4"}, In: in,
	Voice: func(a offer.Access) speech.Voice { return &voice{Access: a} },
}}

func at(a offer.Access) string { return cmp.Or(a.Address, "https://api.elevenlabs.io") }

// has is which it has. Of those that hear it says no more than that they do not speak. Any of
// its voices speaks by any of the others.
func has(ctx context.Context, a offer.Access) (all []offer.Model, err error) {
	var out []struct {
		ID     string `json:"model_id"`
		Speaks bool   `json:"can_do_text_to_speech"`
		Turns  bool   `json:"can_do_voice_conversion"`
	}
	if err := a.Get(ctx, who, at(a)+"/v1/models", "xi-api-key", string(a.Key), &out); err != nil {
		return nil, err
	}
	for _, m := range out {
		is := offer.Model{Name: m.ID}
		switch {
		case m.Speaks:
			is.For = "says"
		case m.Turns:
			is.For = offer.Other
		}
		all = append(all, is)
	}
	if voices, err := voices(ctx, a, 100); err == nil {
		all = append(all, voices...)
	}
	return offer.Some(who, all)
}

// voices are the first ones that they have there, their own among them.
func voices(ctx context.Context, a offer.Access, most int) (all []offer.Model, err error) {
	var out struct {
		Voices []struct {
			ID   string `json:"voice_id"`
			Name string `json:"name"`
		} `json:"voices"`
	}
	if err := a.Get(ctx, who, at(a)+"/v2/voices?page_size="+strconv.Itoa(most), "xi-api-key", string(a.Key), &out); err != nil {
		return nil, err
	}
	for _, v := range out.Voices {
		if v.ID != "" {
			all = append(all, offer.Model{Name: v.ID, Called: v.Name, For: offer.AVoice})
		}
	}
	return offer.Some(who, all)
}

// usual is the model that is taken where they choose none.
const usual = "eleven_multilingual_v2"

var in = offer.Speaks("en ja zh de hi fr ko pt it es id nl tr tl pl sv bg ro ar cs el fi hr ms sk da ta uk ru", usual)

type voice struct {
	offer.Access
	mu   sync.Mutex
	name string // of the voice, as it is known there
}

// named is the voice that speaks: the one they chose, or the first one that they have there.
// All of them speak each language.
func (v *voice) named(ctx context.Context) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.name = cmp.Or(v.name, v.Voice); v.name == "" {
		first, err := voices(ctx, v.Access, 1)
		if err != nil {
			return "", err
		}
		v.name = first[0].Name
	}
	return v.name, nil
}

func (v *voice) Say(ctx context.Context, words, _ string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		name, err := v.named(ctx)
		if err != nil {
			yield(nil, err)
			return
		}
		to := at(v.Access) + "/v1/text-to-speech/" + url.PathEscape(name) + "/stream?output_format=pcm_" + strconv.Itoa(speech.Says)
		req, err := offer.JSON(ctx, to, map[string]string{"text": words, "model_id": v.Model})
		if err != nil {
			yield(nil, err)
			return
		}
		req.Header.Set("xi-api-key", string(v.Key))
		for piece, err := range v.Sound(who, req, speech.Says) {
			if !yield(piece, err) {
				return
			}
		}
	}
}

type ear struct {
	offer.Access
	plain offer.Plain
}

func (*ear) Far() bool { return true }

func (e *ear) Words(ctx context.Context, sound []byte, how speech.How) (words string, unsure bool, err error) {
	err = e.plain.Ask(func(plain bool) (err error) {
		words, unsure, err = e.words(ctx, sound, how, plain)
		return err
	})
	return words, unsure, err
}

func (e *ear) words(ctx context.Context, sound []byte, how speech.How, plain bool) (words string, unsure bool, err error) {
	fields := []offer.Field{
		{Name: "model_id", Is: e.Model},
		{Name: "file_format", Is: "pcm_s16le_16"}, // just the sound, which is quicker there
	}
	if !plain {
		fields = append(fields, offer.Field{Name: "tag_audio_events", Is: "false"}) // or it writes "(laughter)"
		if len(how.Languages) == 1 {                                                // of more than one it finds out by itself
			fields = append(fields, offer.Field{Name: "language_code", Is: speech.Base(how.Languages)})
		}
		for _, n := range offer.Names(how.Names, 50, 50, `<>{}[]\`) {
			if len(strings.Fields(n)) <= 5 {
				fields = append(fields, offer.Field{Name: "keyterms", Is: n})
			}
		}
	}
	req, err := offer.Form(ctx, at(e.Access)+"/v1/speech-to-text", "a.pcm", sound, fields)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("xi-api-key", string(e.Key))
	var out struct {
		Text  *string `json:"text"`
		Words []struct {
			Type    string   `json:"type"`
			LogProb *float64 `json:"logprob"`
		} `json:"words"`
	}
	if err := e.Ask(who, req, &out); err != nil {
		return "", false, err
	}
	if out.Text == nil {
		return "", false, &offer.Error{Who: who}
	}
	for _, w := range out.Words {
		unsure = unsure || w.Type == "word" && w.LogProb != nil && math.Exp(*w.LogProb) < offer.Sure
	}
	return strings.TrimSpace(*out.Text), unsure, nil
}
