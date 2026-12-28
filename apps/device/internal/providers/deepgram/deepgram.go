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
var Provider = offer.Provider{ID: "deepgram", Name: who, Has: has, Hears: &offer.Hears{
	Says: "Nova-3, with Tamil, Hindi and English (India)", Models: []string{"nova-3"},
	Ear: func(a offer.Access) speech.Ear { return &ear{Access: a} },
}}

func at(a offer.Access) string { return cmp.Or(a.Address, "https://api.deepgram.com") }

// has is which it has. Those that hear only while somebody still talks are asked another way.
func has(ctx context.Context, a offer.Access) (all []offer.Model, err error) {
	var out struct {
		STT []struct {
			Name  string `json:"canonical_name"`
			Batch bool   `json:"batch"`
		} `json:"stt"`
	}
	if err := a.Get(ctx, who, at(a)+"/v1/models", "Authorization", "Token "+string(a.Key), &out); err != nil {
		return nil, err
	}
	for _, m := range out.STT {
		if m.Batch {
			all = append(all, offer.Model{Name: m.Name, For: "hears"})
		}
	}
	return offer.Some(who, all)
}

type ear struct {
	offer.Access
	plain offer.Plain
}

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
	err = e.plain.Ask(func(plain bool) (err error) {
		words, unsure, err = e.words(ctx, sound, how, plain)
		return err
	})
	return words, unsure, err
}

func (e *ear) words(ctx context.Context, sound []byte, how speech.How, plain bool) (words string, unsure bool, err error) {
	q := url.Values{"model": {e.Model}, "language": {language(how.Languages)}}
	if !plain {
		q.Set("smart_format", "true")
		for _, n := range offer.Names(how.Names, 50, 60, "") {
			q.Add("keyterm", n)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, at(e.Access)+"/v1/listen?"+q.Encode(), bytes.NewReader(speech.WAV(sound)))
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
