package offer

import (
	"context"
	"net/http"
	"sync/atomic"
)

// Get asks an address for something, with what is in a header.
func (a Access) Get(ctx context.Context, who, address, header, is string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	if a.Key != "" { // some gateways want none
		req.Header.Set(header, is)
	}
	return a.Ask(who, req, out)
}

// Has is which models there are at an address that lists them as OpenAI does. What they do
// it does not say.
func (a Access) Has(ctx context.Context, who, address string) ([]Model, error) {
	var out struct {
		Data []struct {
			ID      string `json:"id"`
			Created int64  `json:"created"`
			Active  *bool  `json:"active"` // which Groq says
		} `json:"data"`
	}
	if err := a.Get(ctx, who, address, "Authorization", "Bearer "+string(a.Key), &out); err != nil {
		return nil, err
	}
	var all []Model
	for _, m := range out.Data {
		if m.Active == nil || *m.Active {
			all = append(all, Model{Name: m.ID, Made: m.Created})
		}
	}
	return Some(who, all)
}

// Some is what one says that it has. Nobody has none: that is no answer.
func Some(who string, all []Model) ([]Model, error) {
	if len(all) == 0 {
		return nil, &Error{Who: who}
	}
	return all, nil
}

// Plain is how to ask a model that nobody here knows. First it is asked with all that helps,
// as the languages they speak and names to listen for. One that refuses that is asked for
// the least from then on. Both times share what time there is: nobody waits twice as long.
type Plain struct{ is atomic.Bool }

// Ask asks it.
func (p *Plain) Ask(asks func(plain bool) error) error {
	if !p.is.Load() {
		err := asks(false)
		if !refused(err) {
			return err
		}
	}
	err := asks(true)
	if err == nil {
		p.is.Store(true)
	}
	return err
}
