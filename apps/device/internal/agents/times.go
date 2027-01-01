package agents

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// Scheduled is something that is to begin on this computer, at its Next time, by an agent. One that is Paused
// has none.
type Scheduled struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Agent  string    `json:"agent"`
	Paused bool      `json:"paused"`
	Next   time.Time `json:"next_at"`
}

// Due is that the time For has come, with the leave to work this Computer. Or Skip: they do not want it this
// time.
type Due struct {
	For      time.Time `json:"for"`
	Computer *Computer `json:"computer,omitempty"`
	Skip     bool      `json:"skip,omitempty"`
}

// Begun is the run that this led to. With none Outcome is why.
type Begun struct {
	Run     string `json:"run_id"`
	Outcome string `json:"outcome"`
}

// Schedules is all that is to begin on this computer, the next first, and what is paused.
func (c *Client) Schedules(ctx context.Context) ([]Scheduled, error) {
	var out struct {
		Items []Scheduled `json:"items"`
	}
	err := c.call(ctx, http.MethodGet, "/device/schedules", nil, &out)
	return out.Items, err
}

// ItIsTime begins one, or leaves it out. The same time said again is one.
func (c *Client) ItIsTime(ctx context.Context, id string, d Due) (Begun, error) {
	var out Begun
	err := c.call(ctx, http.MethodPost, "/device/schedules/"+url.PathEscape(id)+"/due", d, &out)
	return out, err
}
