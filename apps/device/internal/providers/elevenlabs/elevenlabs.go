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
var Provider = offer.Provider{ID: "elevenlabs", Name: who, Hears: &offer.Hears{
	Says: "Scribe v2", Models: []string{"scribe_v2"},
	Ear: func(a offer.Access) speech.Ear { return &ear{a} },
}}

type ear struct{ offer.Access }

func (*ear) Far() bool { return true }

func (e *ear) Words(ctx context.Context, sound []byte, how speech.How) (words string, unsure bool, err error) {
	fields := []offer.Field{
		{Name: "model_id", Is: e.Model},
		{Name: "file_format", Is: "pcm_s16le_16"}, // just the sound, which is quicker there
		{Name: "tag_audio_events", Is: "false"},   // or it writes "(laughter)"
	}
	if len(how.Languages) == 1 { // of more than one it finds out by itself
		fields = append(fields, offer.Field{Name: "language_code", Is: speech.Base(how.Languages)})
	}
	for _, n := range offer.Names(how.Names, 50, 50, `<>{}[]\`) {
		if len(strings.Fields(n)) <= 5 {
			fields = append(fields, offer.Field{Name: "keyterms", Is: n})
		}
	}
	at := cmp.Or(e.Address, "https://api.elevenlabs.io")
	req, err := offer.Form(ctx, at+"/v1/speech-to-text", "a.pcm", sound, fields)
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
