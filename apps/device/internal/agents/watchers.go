package agents

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// Watcher is something that this computer is to look for: the Source at a Place, "window" of an app or
// "folder", as often as it says, until it finds what the Objective wants.
type Watcher struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Agent     string     `json:"agent"`
	Source    string     `json:"source"`
	Place     string     `json:"place"`
	Objective string     `json:"objective"`
	Every     int        `json:"every_seconds"`
	Once      bool       `json:"once"`
	Paused    bool       `json:"paused"`
	Why       string     `json:"paused_reason"`
	Ready     *time.Time `json:"ready_at"` // when a find begins something again; none is at once
}

// Find is what was found, in words, under a Key that is the same if it is said again, with the leave to
// work this Computer.
type Find struct {
	Key      string   `json:"key"`
	What     string   `json:"what"`
	Computer Computer `json:"computer"`
}

// What comes of a find that begins nothing: it was said before, or too soon after the last one, or the team's
// agents have done as much as they may in an hour.
const (
	Duplicate = "duplicate"
	Held      = "held"
	Capped    = "skipped_cap"
)

// Watchers is all that this computer is to look for.
func (c *Client) Watchers(ctx context.Context) ([]Watcher, error) {
	var out struct {
		Items []Watcher `json:"items"`
	}
	err := c.call(ctx, http.MethodGet, "/device/watchers", nil, &out)
	return out.Items, err
}

// ItFound says what one of them found.
func (c *Client) ItFound(ctx context.Context, id string, f Find) (Begun, error) {
	var out Begun
	err := c.call(ctx, http.MethodPost, "/device/watchers/"+url.PathEscape(id)+"/found", f, &out)
	return out, err
}

// Watches switches a watcher of this computer on or off, and Begins a schedule.
func (c *Client) Watches(ctx context.Context, id string, on bool) error {
	return c.pauses(ctx, "/device/watchers/", id, !on)
}

// Begins is as Watches says.
func (c *Client) Begins(ctx context.Context, id string, on bool) error {
	return c.pauses(ctx, "/device/schedules/", id, !on)
}

func (c *Client) pauses(ctx context.Context, what, id string, yes bool) error {
	return c.call(ctx, http.MethodPut, what+url.PathEscape(id)+"/paused", map[string]bool{"paused": yes}, nil)
}
