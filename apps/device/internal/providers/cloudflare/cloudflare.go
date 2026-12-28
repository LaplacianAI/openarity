// Package cloudflare makes small decisions by Clef at Cloudflare, which wants to know whose
// account it is, and wraps what it says.
package cloudflare

import (
	"cmp"
	"context"
	"net/url"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/systemone"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

const who = "Cloudflare"

// Provider is what it offers.
var Provider = offer.Provider{ID: "cloudflare", Name: who, Account: "Account ID", Decides: &offer.Decides{
	Says: "Clef", Models: []string{"clef"},
	Model: func(a offer.Access) understand.Model { return &model{a} },
}}

type model struct{ offer.Access }

func (m *model) Ask(ctx context.Context, state understand.Facts, q understand.Question) (map[string]float64, error) {
	at := cmp.Or(m.Address, "https://api.cloudflare.com") + "/client/v4/accounts/" + url.PathEscape(m.Account) + "/ai/run/@cf/cloudflare/" + url.PathEscape(m.Model)
	req, err := systemone.Request(ctx, at, m.Model, state, q)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+string(m.Key))
	var out struct {
		Result systemone.Answer `json:"result"`
	}
	if err := m.Access.Ask(who, req, &out); err != nil {
		return nil, err
	}
	return out.Result.Of(who, q)
}
