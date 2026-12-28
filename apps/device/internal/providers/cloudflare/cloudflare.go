// Package cloudflare makes small decisions by Clef at Cloudflare, which wants to know whose
// account it is, and wraps what it says.
package cloudflare

import (
	"cmp"
	"context"
	"net/url"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/systemone"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

const who = "Cloudflare"

// Provider is what it offers.
var Provider = offer.Provider{ID: "cloudflare", Name: who, Account: "Account ID", Has: has, Decides: &offer.Decides{
	Says: "Clef", Models: []string{"clef"},
	Model: func(a offer.Access) understand.Model { return &model{a} },
}}

// at is where the models of an account are.
func at(a offer.Access) string {
	return cmp.Or(a.Address, "https://api.cloudflare.com") + "/client/v4/accounts/" + url.PathEscape(a.Account) + "/ai/"
}

// has is which it has, its own and those of others.
func has(ctx context.Context, a offer.Access) (all []offer.Model, err error) {
	var out struct {
		Result []struct {
			Name string `json:"name"`
		} `json:"result"`
	}
	if err := a.Get(ctx, who, at(a)+"models/search?per_page=1000", "Authorization", "Bearer "+string(a.Key), &out); err != nil {
		return nil, err
	}
	for _, m := range out.Result {
		if m.Name != "" {
			all = append(all, offer.Model{Name: strings.TrimPrefix(m.Name, own)})
		}
	}
	return offer.Some(who, all)
}

// own is before the name of each model that is Cloudflare's own.
const own = "@cf/cloudflare/"

type model struct{ offer.Access }

func (m *model) Ask(ctx context.Context, state understand.Facts, q understand.Question) (map[string]float64, error) {
	name := m.Model
	if !strings.HasPrefix(name, "@") {
		name = own + name
	}
	parts := strings.Split(name, "/") // of the address: what is no name leads nowhere else
	for i, part := range parts {
		if parts[i] = url.PathEscape(part); part == "" || part == "." || part == ".." {
			return nil, &offer.Error{Who: who, Kind: offer.Refused}
		}
	}
	req, err := systemone.Request(ctx, at(m.Access)+"run/"+strings.Join(parts, "/"), m.Model, state, q)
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
