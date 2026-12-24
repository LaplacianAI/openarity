package agents

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"net/http"
	"net/url"
	"time"

	"github.com/LaplacianAI/openarity/sdk/stream"
)

// Event is one thing that happened in a chat.
type Event struct {
	stream.Envelope
	// Agent is whose run it is; none for what no run did.
	Agent string
	// Part is that the run does a part for another agent. What it writes is for
	// that one, and not for the person.
	Part bool
}

// Heard is what comes of a chat, one event after the other, and the error that
// ended it, if one did.
type Heard = iter.Seq2[Event, error]

// Say says something to the team's agents, and gives what comes of it until
// everyone who was asked has answered or waits for the person. When the
// connection is lost it says the same under the same key, which the server
// takes for the same, and goes on from what was heard.
func (c *Client) Say(ctx context.Context, text string) Heard {
	body := map[string]string{"key": rand.Text(), "text": text}
	return c.joined(ctx, true, func(ctx context.Context, _ int64) (*http.Response, error) {
		return c.open(ctx, http.MethodPost, "/device/say", body, 0)
	})
}

// Decide answers what an agent asked leave for, and gives what it does next.
// after is the last event heard. When the connection is lost it answers the
// same again, which the server takes for the same.
func (c *Client) Decide(ctx context.Context, approval string, after int64, yes bool, reason string) Heard {
	body := map[string]any{"approve": yes, "reason": reason}
	return c.joined(ctx, true, func(ctx context.Context, last int64) (*http.Response, error) {
		return c.open(ctx, http.MethodPost, "/device/approvals/"+url.PathEscape(approval), body, max(after, last))
	})
}

// Listen gives what comes with nothing asked, such as a schedule's answer or a
// late one: all since the event after, or what is new when that is 0. It ends
// with its context, or with the key.
func (c *Client) Listen(ctx context.Context, after int64) Heard {
	return c.joined(ctx, false, func(ctx context.Context, last int64) (*http.Response, error) {
		return c.open(ctx, http.MethodGet, "/device/events", nil, max(after, last))
	})
}

// The names of the server's own events: who has what was said, who was at work
// when a stream began, and that an answer is over. Two agents may have been
// asked, or one may have handed the work on, so nothing else tells: a stream
// that ends without it broke off.
const (
	Delivered = "delivered"
	atWork    = "at_work"
	over      = "over"
)

// Taken is what one agent does with what was said. Unanswered is why it does
// nothing.
type Taken struct {
	Agent      string `json:"agent"`
	RunID      string `json:"run_id"`
	Unanswered string `json:"unanswered"`
}

// To is who has what was said, from the event that says so.
func To(e stream.Custom) []Taken {
	var out struct {
		To []Taken `json:"to"`
	}
	_ = json.Unmarshal(e.Value, &out) // one that makes no sense names nobody
	return out.To
}

// cast is whose each run of a chat is, as far as it was said.
type cast map[string]run

type run struct {
	agent string
	part  bool
}

// of is an event with whose it is, which it may be the one to say.
func (c cast) of(env stream.Envelope) Event {
	switch e := env.Event.(type) {
	case stream.RunStarted:
		c[env.RunID] = run{e.Agent, e.ParentRunID != ""}
	case stream.Custom:
		switch e.Name {
		case Delivered:
			for _, t := range To(e) {
				if t.RunID != "" {
					c[t.RunID] = run{agent: t.Agent}
				}
			}
		case atWork:
			var at struct {
				Runs []struct {
					RunID  string `json:"run_id"`
					Agent  string `json:"agent"`
					Parent string `json:"parent_run_id"`
				} `json:"runs"`
			}
			_ = json.Unmarshal(e.Value, &at) // one that makes no sense names nobody
			for _, r := range at.Runs {
				c[r.RunID] = run{r.Agent, r.Parent != ""}
			}
		}
	}
	whose := c[env.RunID]
	return Event{Envelope: env, Agent: whose.agent, Part: whose.part}
}

// giveUp is how many times in a row an answer's stream is opened with nothing
// new to hear before it is given up.
const giveUp = 8

// joined gives the streams that open opens, one after the other, as one:
// without what was heard before, and opened again where it broke off. answers is
// whether it is an answer, which is over at some time; what is not goes on for
// as long as it is listened to.
func (c *Client) joined(ctx context.Context, answers bool, open func(ctx context.Context, after int64) (*http.Response, error)) Heard {
	return func(yield func(Event, error) bool) {
		var last int64
		whose, begun := cast{}, false
		for try := 0; ; {
			first, news, whole, more := !begun, false, false, true
			err := c.hear(ctx, last, open, func(env stream.Envelope) bool {
				e := whose.of(env) // whatever it is: the last stream may have been cut before it
				is, servers := env.Event.(stream.Custom)
				if servers && is.Name == over {
					whole = true
					return false
				}
				// What the server says first bears the number of what came before.
				if env.Seq < last || env.Seq == last && (!first || !servers) {
					return true // heard before
				}
				begun, news, last = true, true, env.Seq
				more = yield(e, nil)
				return more
			})
			switch {
			case !more || whole:
				return
			case ctx.Err() != nil:
				yield(Event{}, ctx.Err())
				return
			case err != nil && !passes(err):
				yield(Event{}, err)
				return
			}
			if news {
				try = 0
			}
			switch try++; {
			case answers && try > giveUp:
				yield(Event{}, cutErr(err))
				return
			case try == 2 && c.Lost != nil: // once may be a server that restarts
				c.Lost(cutErr(err))
			}
			if pause(ctx, c.again(try)) != nil {
				yield(Event{}, ctx.Err())
				return
			}
		}
	}
}

var errCut = errors.New("the answer broke off")

func cutErr(err error) error {
	if err == nil {
		return errCut
	}
	return err
}

// passes is whether something may work if it is tried again: the network, or a
// server that restarts or has too much to do. One that cannot show that it is
// who it says is not talked to.
func passes(err error) bool {
	if out := new(SignedOutError); errors.As(err, &out) {
		return false
	}
	if other := new(tls.CertificateVerificationError); errors.As(err, &other) {
		return false
	}
	no := new(RefusedError)
	return !errors.As(err, &no) || no.Status >= 500 || no.Status == http.StatusTooManyRequests || no.Status == http.StatusRequestTimeout
}

// hear opens one stream and gives each of its events until it ends, which is
// no error, or breaks. One that says nothing for too long is broken: a computer
// that slept, or changed its network, is never told.
func (c *Client) hear(ctx context.Context, after int64, open func(context.Context, int64) (*http.Response, error), each func(stream.Envelope) bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	resp, err := open(ctx, after)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	silent := time.AfterFunc(c.quiet, cancel)
	defer silent.Stop()
	r := stream.NewReader(awake{resp.Body, func() { silent.Reset(c.quiet) }})
	for {
		env, err := r.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if !each(env) {
			return nil
		}
	}
}

// awake tells of every sign of life of a stream.
type awake struct {
	r   io.Reader
	yes func()
}

func (a awake) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 {
		a.yes()
	}
	return n, err
}

func pause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
