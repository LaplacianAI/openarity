package agents

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/LaplacianAI/openarity/sdk/stream"
)

// Computer is leave for an agent to work this computer, given with each thing
// that is said, and the window in front as the list its steps go by. It may be
// left out where the words are not about it: the agent looks if they are.
type Computer struct {
	Screen string `json:"screen,omitempty"`
	// Picture is that window as a JPEG, where they let agents see it.
	Picture []byte `json:"picture,omitempty"`
}

// Asked is what an agent asks of one computer of the person's: to Do a step, in
// the words that steps.Parse reads, or, by its name, a Look, which is to tell what
// became of the steps before it and to show the window as it is now, with a Picture of it
// where the agent wants one.
type Asked struct {
	DeviceID string `json:"device_id"`
	Do       string `json:"do"`
	Look     string `json:"look"`
	Picture  bool   `json:"picture"`
	// At are times that it was told of, to be shown how the window looked then, and From and To a while to
	// be shown some of.
	At   []string `json:"at"`
	From string   `json:"from"`
	To   string   `json:"to"`
	// Unasked is that no words of theirs led to this work, but a time or a find did. Only the server knows, as it
	// has who handed what to whom. None is a server that does not tell.
	Unasked *bool `json:"unasked"`
}

// ForNobody is whether they may have asked nobody for it: where that is not known they may not have.
func (a Asked) ForNobody() bool { return a.Unasked == nil || *a.Unasked }

// Before is whether a look asks for how the window looked before it.
func (a Asked) Before() bool { return len(a.At) > 0 || a.From != "" }

// AskedIn is what an event asks of a computer, if it does.
func AskedIn(e Event) (Asked, bool) {
	is, ok := e.Event.(stream.Custom)
	if !ok || is.Name != "device" {
		return Asked{}, false
	}
	var out Asked
	err := json.Unmarshal(is.Value, &out)
	return out, err == nil && (out.Do != "" || out.Look != "")
}

// Still is why a look has no answer yet: the steps go on, or the person is asked
// something here first. The agent waits half a minute after the first, and five
// after the second.
type Still string

const (
	Working Still = "working"
	Asking  Still = "asking"
)

// Answer is what this computer says to a look of a run: that it is Still at it,
// with what holds that up in Problem, if the person does, or what was done since the last one, a line for each step, why the steps
// stopped if they did, and the window as it is now. No screen is none to show.
type Answer struct {
	Run     string   `json:"run_id"`
	Still   Still    `json:"still,omitempty"`
	Done    []string `json:"done,omitempty"`
	Problem string   `json:"problem,omitempty"`
	Screen  *string  `json:"screen,omitempty"`
	Picture []byte   `json:"picture,omitempty"` // of it, as a JPEG
	// Moments are how it looked before, at the times that the look asked for: MomentsMost at most, of
	// MomentMost bytes each.
	Moments []Moment `json:"moments,omitempty"`
}

// Moment is a window as it looked at a time, as a JPEG.
type Moment struct {
	At      string `json:"at"` // as 22:08:21.4
	Picture []byte `json:"picture"`
}

const (
	MomentsMost = 6
	MomentMost  = 160 << 10
)

// answerTries is how often an answer is sent before it is given up: the agent
// waits no longer than that takes.
const answerTries = 4

// Answer answers a look. It is sent again while the server cannot be reached,
// since the same answer twice is one.
func (c *Client) Answer(ctx context.Context, look string, a Answer) error {
	for try := 1; ; try++ {
		err := c.call(ctx, http.MethodPost, "/device/looks/"+url.PathEscape(look), a, nil)
		if err == nil || try == answerTries || !passes(err) {
			return err
		}
		if err := pause(ctx, c.again(try)); err != nil {
			return err
		}
	}
}
