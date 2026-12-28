// Package openai hears by the request that OpenAI began with and others took over: Groq,
// Together, and gateways such as LiteLLM. OpenAI's own newest model wants some of its
// fields under other names.
package openai

import (
	"context"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// Those who take it.
var (
	OpenAI = offer.Provider{ID: "openai", Name: "OpenAI", Has: has("OpenAI", "https://api.openai.com/v1"), Hears: &offer.Hears{
		Says: "gpt-transcribe", Models: []string{"gpt-transcribe"},
		Ear: func(a offer.Access) speech.Ear {
			return &ear{Access: a, who: "OpenAI", at: at(a, "https://api.openai.com/v1"), newest: true}
		},
	}}
	Groq = offer.Provider{ID: "groq", Name: "Groq", Has: has("Groq", "https://api.groq.com/openai/v1"), Hears: &offer.Hears{
		Says: "Whisper large v3 turbo", Models: []string{"whisper-large-v3-turbo", "whisper-large-v3"},
		Ear: func(a offer.Access) speech.Ear {
			return &ear{Access: a, who: "Groq", at: at(a, "https://api.groq.com/openai/v1")}
		},
	}}
	Together = offer.Provider{ID: "together", Name: "Together", Hears: &offer.Hears{
		Says: "Whisper large v3", Models: []string{"openai/whisper-large-v3", "nvidia/parakeet-tdt-0.6b-v3"},
		Ear: func(a offer.Access) speech.Ear {
			return &ear{Access: a, who: "Together", at: at(a, "https://api.together.ai/v1")}
		},
	}}
)

// Ear is one at a person's gateway.
func Ear(a offer.Access) speech.Ear {
	return &ear{Access: a, who: "Your gateway", at: a.Address + "/v1"}
}

// Has is which models a person's gateway has.
func Has(ctx context.Context, a offer.Access) ([]offer.Model, error) {
	return a.Has(ctx, "Your gateway", a.Address+"/v1/models")
}

func has(who, own string) func(context.Context, offer.Access) ([]offer.Model, error) {
	return func(ctx context.Context, a offer.Access) ([]offer.Model, error) {
		return a.Has(ctx, who, at(a, own)+"/models")
	}
}

// at is where one is. Only a test says otherwise.
func at(a offer.Access, own string) string {
	if a.Address != "" {
		return a.Address
	}
	return own
}

type ear struct {
	offer.Access
	who, at string
	newest  bool // OpenAI's own names for what goes beside the sound
	plain   offer.Plain
}

func (*ear) Far() bool { return true }

// promptMost is how long the names may be together, in letters. Whisper reads 224 tokens of
// it, and with more it leaves out the first.
const promptMost = 500

func (e *ear) Words(ctx context.Context, sound []byte, how speech.How) (words string, unsure bool, err error) {
	err = e.plain.Ask(func(plain bool) (err error) {
		words, err = e.words(ctx, sound, how, plain)
		return err
	})
	return words, false, err
}

func (e *ear) words(ctx context.Context, sound []byte, how speech.How, plain bool) (string, error) {
	fields := []offer.Field{{Name: "model", Is: e.Model}, {Name: "response_format", Is: "json"}}
	switch {
	case plain:
	case e.newest:
		for _, l := range how.Languages {
			fields = append(fields, offer.Field{Name: "languages[]", Is: speech.Base([]string{l})})
		}
		for _, n := range offer.Names(how.Names, 50, 60, "<>") {
			fields = append(fields, offer.Field{Name: "keywords[]", Is: n})
		}
	default:
		fields = append(fields, offer.Field{Name: "temperature", Is: "0"})
		if language := speech.ForWhisper(how.Languages); language != "" {
			fields = append(fields, offer.Field{Name: "language", Is: language})
		}
		prompt := ""
		for _, n := range offer.Names(how.Names, 50, 60, "") {
			if len(prompt)+len(n) > promptMost {
				break
			}
			prompt += n + ", "
		}
		if prompt != "" {
			fields = append(fields, offer.Field{Name: "prompt", Is: strings.TrimSuffix(prompt, ", ") + "."})
		}
	}
	req, err := offer.Form(ctx, e.at+"/audio/transcriptions", "a.wav", speech.WAV(sound), fields)
	if err != nil {
		return "", err
	}
	if e.Key != "" { // some gateways want none
		req.Header.Set("Authorization", "Bearer "+string(e.Key))
	}
	var out struct {
		Text *string `json:"text"`
	}
	if err := e.Ask(e.who, req, &out); err != nil {
		return "", err
	}
	if out.Text == nil {
		return "", &offer.Error{Who: e.who}
	}
	return strings.TrimSpace(*out.Text), nil
}
