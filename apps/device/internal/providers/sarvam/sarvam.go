// Package sarvam hears the languages of India, and those mixed with English, by Sarvam AI.
package sarvam

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

const who = "Sarvam AI"

// Provider is what it offers.
var Provider = offer.Provider{ID: "sarvam", Name: who, Hears: &offer.Hears{
	Says: "22 Indian languages, also mixed with English", Models: []string{"saaras:v4"}, For: "IN",
	Ear: func(a offer.Access) speech.Ear { return &ear{Access: a} },
}}

type ear struct {
	offer.Access
	plain offer.Plain
}

func (*ear) Far() bool { return true }

// knows are the languages it hears, by their first letters. Each is that of India.
var knows = strings.Fields("hi bn kn ml mr od pa ta te en gu as ur ne kok ks sd sa sat mni brx mai doi")

// language is what it is told that they speak, and whether they mix that with English.
func language(all []string) (code string, mixed bool) {
	var first, other string
	for _, l := range all {
		base := speech.Base([]string{l})
		if base == "or" {
			base = "od" // Odia, which has another name here
		}
		if !slices.Contains(knows, base) {
			continue
		}
		if first == "" {
			first = base
		}
		if other == "" && base != "en" {
			other = base
		}
	}
	if first == "" {
		return "unknown", len(all) > 1
	}
	return cmp.Or(other, first) + "-IN", len(all) > 1
}

func (e *ear) Words(ctx context.Context, sound []byte, how speech.How) (words string, unsure bool, err error) {
	err = e.plain.Ask(func(plain bool) (err error) {
		words, err = e.words(ctx, sound, how, plain)
		return err
	})
	return words, false, err
}

func (e *ear) words(ctx context.Context, sound []byte, how speech.How, plain bool) (string, error) {
	code, mixed := language(how.Languages)
	fields := []offer.Field{{Name: "model", Is: e.Model}, {Name: "language_code", Is: code}}
	if !plain {
		mode := "transcribe"
		if mixed {
			mode = "codemix" // English words stay in their own letters
		}
		fields = append(fields, offer.Field{Name: "mode", Is: mode})
	}
	if names := offer.Names(how.Names, 50, 64, ""); len(names) > 0 && !plain {
		b, err := json.Marshal(names)
		if err != nil {
			return "", err
		}
		fields = append(fields, offer.Field{Name: "keyterms", Is: string(b)})
	}
	at := cmp.Or(e.Address, "https://api.sarvam.ai")
	req, err := offer.Form(ctx, at+"/speech-to-text", "a.wav", speech.WAV(sound), fields)
	if err != nil {
		return "", err
	}
	req.Header.Set("api-subscription-key", string(e.Key))
	var out struct {
		Transcript *string `json:"transcript"`
	}
	if err := e.Ask(who, req, &out); err != nil {
		return "", err
	}
	if out.Transcript == nil {
		return "", &offer.Error{Who: who}
	}
	return strings.TrimSpace(*out.Transcript), nil
}
