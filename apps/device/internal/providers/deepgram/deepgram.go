// Package deepgram hears by Deepgram.
package deepgram

import (
	"bytes"
	"cmp"
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

const who = "Deepgram"

// Provider is what it offers.
var Provider = offer.Provider{ID: "deepgram", Name: who, Hears: &offer.Hears{
	Says: "Nova-3, with Tamil, Hindi and English (India)", Models: []string{"nova-3"},
	Ear: func(a offer.Access) speech.Ear { return &ear{a} },
}}

type ear struct{ offer.Access }

func (*ear) Far() bool { return true }

// language is what it is told that they speak. English has its countries, and more than one
// language is a word of its own.
func language(all []string) string {
	switch {
	case len(all) > 1:
		return "multi"
	case len(all) == 1 && speech.Base(all) == "en":
		return all[0]
	}
	return speech.Base(all)
}

func (e *ear) Words(ctx context.Context, sound []byte, how speech.How) (words string, unsure bool, err error) {
	q := url.Values{"model": {e.Model}, "language": {language(how.Languages)}, "smart_format": {"true"}}
	for _, n := range offer.Names(how.Names, 50, 60, "") {
		q.Add("keyterm", n)
	}
	at := cmp.Or(e.Address, "https://api.deepgram.com")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, at+"/v1/listen?"+q.Encode(), bytes.NewReader(speech.WAV(sound)))
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Content-Type", "audio/wav")
	req.Header.Set("Authorization", "Token "+string(e.Key))
	var out struct {
		Results struct {
			Channels []struct {
				Alternatives []struct {
					Transcript string `json:"transcript"`
					Words      []struct {
						Confidence float64 `json:"confidence"`
					} `json:"words"`
				} `json:"alternatives"`
			} `json:"channels"`
		} `json:"results"`
	}
	if err := e.Ask(who, req, &out); err != nil {
		return "", false, err
	}
	if len(out.Results.Channels) == 0 || len(out.Results.Channels[0].Alternatives) == 0 {
		return "", false, &offer.Error{Who: who}
	}
	best := out.Results.Channels[0].Alternatives[0]
	for _, w := range best.Words {
		unsure = unsure || w.Confidence < offer.Sure
	}
	return strings.TrimSpace(best.Transcript), unsure, nil
}
