package agents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/LaplacianAI/openarity/sdk/stream"
)

// Behind is a tool of an agent that is still at work, and goes on behind the run while the
// agent hears its person: N is its number in the run. As it begins to it is On, for Seconds
// by then, and once it is not any more it is over.
type Behind struct {
	N       int32   `json:"n"`
	Tool    string  `json:"tool"`
	State   string  `json:"state"`
	Seconds float64 `json:"seconds"`
}

// On is whether it goes on.
func (b Behind) On() bool { return b.State == "on" }

// BehindIn is what an event says of that, if it does.
func BehindIn(e Event) (Behind, bool) {
	is, ok := e.Event.(stream.Custom)
	if !ok || is.Name != "behind" {
		return Behind{}, false
	}
	var out Behind
	err := json.Unmarshal(is.Value, &out)
	return out, err == nil && out.N > 0
}

// Resumed is whether an event is that another worker of the server took a run up. What went
// on behind it is over then.
func Resumed(e Event) bool {
	is, ok := e.Event.(stream.Custom)
	return ok && is.Name == "resumed"
}

// Stop asks a run to stop. One that is over already is as good.
func (c *Client) Stop(ctx context.Context, run string) error {
	return c.stops(ctx, map[string]any{"run_id": run})
}

// StopBehind is that for one thing behind a run, by its number. The run goes on.
func (c *Client) StopBehind(ctx context.Context, run string, n int32) error {
	return c.stops(ctx, map[string]any{"run_id": run, "behind": n})
}

func (c *Client) stops(ctx context.Context, what map[string]any) error {
	err := c.call(ctx, http.MethodPost, "/device/stop", what, nil)
	if no := new(RefusedError); errors.As(err, &no) && no.Status == http.StatusConflict {
		return nil
	}
	return err
}
