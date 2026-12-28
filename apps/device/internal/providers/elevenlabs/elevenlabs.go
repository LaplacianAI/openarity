// Package elevenlabs hears by ElevenLabs.
package elevenlabs

import (
	"cmp"
	"context"
	"math"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

const who = "ElevenLabs"

// Provider is what it offers.
var Provider = offer.Provider{ID: "elevenlabs", Name: who, Has: has, Hears: &offer.Hears{
	Says: "Scribe v2", Models: []string{"scribe_v2"},
	Ear: func(a offer.Access) speech.Ear { return &ear{Access: a} },
}}

func at(a offer.Access) string { return cmp.Or(a.Address, "https://api.elevenlabs.io") }

// has is which it has. Of those that hear it says no more than that they do not speak.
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
		if m.Speaks || m.Turns {
			is.For = offer.Other
		}
		all = append(all, is)
	}
	return offer.Some(who, all)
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
