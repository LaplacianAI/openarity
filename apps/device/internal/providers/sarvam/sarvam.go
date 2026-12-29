// Package sarvam hears and speaks the languages of India, also mixed with English, by Sarvam AI.
package sarvam

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"iter"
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
}, Says: &offer.Says{
	Says: "Bulbul v4: Tamil, Hindi, English (India) and eight more", Models: []string{"bulbul:v4-flash"}, In: offer.Speaks("bn en gu hi kn ml mr or pa ta te", "bulbul:v4-flash", "bulbul:v3"),
	Voice: func(a offer.Access) speech.Voice { return &voice{Access: a} },
}}

type voice struct {
	offer.Access
	plain offer.Plain
}

// names are its voices where they choose none, each for its own language.
var names = map[string]string{
	"bn": "arnab_bn_conversation", "en": "simran_en_customer", "gu": "bhavik_gu_conversation", "hi": "ishita_hi_ads", "kn": "chaitra_kn_conversation", "ml": "anagha_ml_companion",
	"mr": "ishita_mr_conversational", "od": "ashis_or_customer", "pa": "anand_pa_conversation", "ta": "arun_ta_customer", "te": "kavitha_te_conversation",
}

// Say has it said. Another model has other voices, and one of its own that speaks where none
// is named.
func (v *voice) Say(ctx context.Context, words, language string) iter.Seq2[[]byte, error] {
	return v.plain.Say(func(plain bool) iter.Seq2[[]byte, error] { return v.says(ctx, words, language, plain) })
}

func (v *voice) says(ctx context.Context, words, in string, plain bool) iter.Seq2[[]byte, error] {
	code, _ := language([]string{in})
	body := map[string]any{"text": words, "language_code": code, "model": v.Model, "speech_sample_rate": speech.Says, "output_audio_codec": "wav"}
	if !plain {
		body["speaker"] = cmp.Or(v.Voice, names[speech.Base([]string{code})])
	}
	req, err := offer.JSON(ctx, cmp.Or(v.Address, "https://api.sarvam.ai")+"/text-to-speech", body)
	if err != nil {
		return offer.Fails(err)
	}
	req.Header.Set("api-subscription-key", string(v.Key))
	return func(yield func([]byte, error) bool) {
		var out struct {
			Audios [][]byte `json:"audios"` // which JSON has as text (base64)
		}
		if err := v.Ask(who, req, &out); err != nil {
			yield(nil, err)
			return
		}
		none, some := &offer.Error{Who: who}, false
		for _, file := range out.Audios {
			sound, rate, err := speech.Unwrap(bytes.NewReader(file))
			if err != nil {
				yield(nil, none)
				return
			}
			for piece, err := range speech.Pieces(sound, rate, func(error) error { return none }) {
				if some = true; !yield(piece, err) {
					return
				}
			}
		}
		if !some {
			yield(nil, none)
		}
	}
}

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
