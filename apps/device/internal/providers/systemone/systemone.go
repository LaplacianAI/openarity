// Package systemone makes small decisions by the request that llama.cpp, TypeSafe, Ollama
// and gateways take (/v1/systemone): how things stand, a question, and what each answer to
// it is. What comes back is how likely each of them is.
package systemone

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// Those who take it.
var (
	TypeSafe = offer.Provider{ID: "typesafe", Name: "TypeSafe", Decides: &offer.Decides{
		Says: "Jev", Models: []string{"jev-latest"},
		Model: func(a offer.Access) understand.Model {
			return &model{a, "TypeSafe", cmp.Or(a.Address, "https://api.typesafe.ai")}
		},
	}}
	Ollama = offer.Provider{ID: "ollama", Name: "Ollama", Has: has, Decides: &offer.Decides{
		Says: "Clef", Models: []string{"clef"},
		Model: func(a offer.Access) understand.Model {
			return &model{a, "Ollama", cmp.Or(a.Address, "https://ollama.com")}
		},
	}}
)

// has is which models Ollama has in its cloud. What each does it does not say.
func has(ctx context.Context, a offer.Access) (all []offer.Model, err error) {
	var out struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := a.Get(ctx, "Ollama", cmp.Or(a.Address, "https://ollama.com")+"/api/tags", "Authorization", "Bearer "+string(a.Key), &out); err != nil {
		return nil, err
	}
	for _, m := range out.Models {
		all = append(all, offer.Model{Name: m.Name})
	}
	return offer.Some("Ollama", all)
}

// Model is one at a person's gateway.
func Model(a offer.Access) understand.Model { return &model{a, "Your gateway", a.Address} }

type model struct {
	offer.Access
	who, at string
}

func (m *model) Ask(ctx context.Context, state understand.Facts, q understand.Question) (map[string]float64, error) {
	req, err := Request(ctx, m.at+"/v1/systemone", m.Model, state, q)
	if err != nil {
		return nil, err
	}
	if m.Key != "" { // some gateways want none
		req.Header.Set("Authorization", "Bearer "+string(m.Key))
	}
	var out Answer
	if err := m.Access.Ask(m.who, req, &out); err != nil {
		return nil, err
	}
	return out.Of(m.who, q)
}

// Request asks a model one question.
func Request(ctx context.Context, address, model string, state understand.Facts, q understand.Question) (*http.Request, error) {
	kind := "choice"
	if q.YesOrNo {
		kind = "noul" // which has one number
	}
	asks := understand.Facts{{Name: "model", Is: model}, {Name: "state", Is: state}, {Name: "questions", Is: understand.Facts{
		{Name: "q", Is: understand.Facts{{Name: "type", Is: kind}, {Name: "instructions", Is: q.Text}, {Name: "criteria", Is: q.Answers}}},
	}}}
	if len(q.Pictures) > 0 {
		var all []string
		for _, p := range q.Pictures {
			all = append(all, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(p))
		}
		asks = append(asks, understand.Fact{Name: "images", Is: all})
	}
	body, err := json.Marshal(asks)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

// Answer is what comes back.
type Answer struct {
	Answers map[string]struct {
		Noul          *float64           `json:"noul"`
		Probabilities map[string]float64 `json:"probabilities"`
	} `json:"answers"`
}

// Of is how likely each answer to a question is. Less than that is no answer.
func (a Answer) Of(who string, q understand.Question) (map[string]float64, error) {
	likely := a.Answers["q"].Probabilities
	if is := a.Answers["q"].Noul; is != nil {
		likely = map[string]float64{understand.Yes: *is, understand.No: 1 - *is}
	}
	for _, one := range q.Answers {
		if how, ok := likely[one.Name]; !ok || how < 0 || how > 1 {
			return nil, &offer.Error{Who: who}
		}
	}
	return likely, nil
}
