package agents

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"math"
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
	// Whole is the run that it does a part of the work of, in the end, or itself where
	// it does its own. What one writes that does a part is for the one that asked for
	// it, and not for the person.
	Whole string
	// Own is that the server says it of this stream, and it is no part of the
	// chat: it bears the number of what came before it.
	Own bool
	// Late is how long ago it was as it was heard, by the server's clock.
	Late time.Duration
}

// Heard is what comes of a chat, one event after the other, and the error that
// ended it, if one did.
type Heard = iter.Seq2[Event, error]

// NewKey is a key to say something under.
func NewKey() string { return rand.Text() }

// Words are what a person says, under the key it goes by. Computer is leave for
// the agent to work this computer for it; none is no leave.
type Words struct {
	Key  string `json:"key"`
	Text string `json:"text"`
	// BotID is the bot they are for, whoever they call. With is the one they are
	// said to where they call nobody, as in answer to what it asked.
	BotID string `json:"bot_id,omitempty"`
	With  string `json:"with,omitempty"`
	// Notice is that no person says them: this computer tells BotID something. They
	// answer nothing that it asked, and give up nothing that it waits for.
	Notice bool `json:"notice,omitempty"`
	// Unasked is that a Notice has work go on that no words of theirs led to. They said yes to one step of it, and
	// were asked for no more than that.
	Unasked bool `json:"unasked,omitempty"`
	// OnlyAtWork is that it is for a run at work alone: nobody begins one for it.
	OnlyAtWork bool      `json:"only_at_work,omitempty"`
	Computer   *Computer `json:"computer,omitempty"`
}

// Say says something to the team's agents, and gives what comes of it until
// everyone who was asked has answered or waits for the person: from after the
// event after, also where that is before the words, or from the words on where it
// is stream.Start. Under one key it is said once: said again, as when the
// connection is lost, it only gives the rest.
func (c *Client) Say(ctx context.Context, w Words, after int64) Heard {
	return c.joined(ctx, after, giveUp, func(ctx context.Context, last int64) (*http.Response, error) {
		return c.open(ctx, http.MethodPost, "/device/say", w, last)
	})
}

// Decide answers what an agent asked leave for, and gives what comes in the
// chat after the event after until that agent is done, or waits for the person
// again. The same answer again is the same, so it can be given again for the
// rest.
func (c *Client) Decide(ctx context.Context, approval string, after int64, yes bool, reason string) Heard {
	body := map[string]any{"approve": yes, "reason": reason}
	return c.joined(ctx, after, giveUp, func(ctx context.Context, last int64) (*http.Response, error) {
		return c.open(ctx, http.MethodPost, "/device/approvals/"+url.PathEscape(approval), body, last)
	})
}

// Listen gives what comes with nothing asked, such as a schedule's answer or a
// late one: all since the event after, or what is new when that is
// stream.Start. It ends with its context, or with the key.
func (c *Client) Listen(ctx context.Context, after int64) Heard {
	return c.joined(ctx, after, never, func(ctx context.Context, last int64) (*http.Response, error) {
		return c.open(ctx, http.MethodGet, "/device/events", nil, last)
	})
}

// The names of the server's own events: who has what was said, what became of an
// answer to a request, who was at work when a stream began, and that an answer is
// over. Two agents may have been
// asked, or one may have handed the work on, so nothing else tells: a stream
// that ends without it broke off.
const (
	Delivered = "delivered"
	decided   = "decided"
	atWork    = "at_work"
	over      = "over"
)

// Reach is whom something said went to, and its message's id in the chat.
type Reach struct {
	MessageID string  `json:"message_id"`
	To        []Taken `json:"to"`
}

// Taken is what one agent does with what was said. Steered is that it was at work
// already, in this run, and reads it there, or has, where it Answers what the run
// asked. Unanswered is why it does nothing. With neither that nor a run, this was
// said before, and what came of it is in the chat alone.
type Taken struct {
	BotID      string `json:"bot_id"`
	Agent      string `json:"agent"`
	RunID      string `json:"run_id"`
	Steered    bool   `json:"steered"`
	Answers    bool   `json:"answers"`
	Unanswered string `json:"unanswered"`
}

// ReachOf is that, from the event that says it, which is named Delivered.
func ReachOf(e stream.Custom) Reach {
	var out Reach
	_ = json.Unmarshal(e.Value, &out) // one that makes no sense names nobody
	return out
}

// cast is whose each run of a chat is, as far as it was said.
type cast map[string]run

type run struct {
	agent string
	of    string // the run it does a part for
}

// of is an event with whose it is, which it may be the one to say.
func (c cast) of(env stream.Envelope) Event {
	switch e := env.Event.(type) {
	case stream.RunStarted:
		c[env.RunID] = run{e.Agent, e.ParentRunID}
	case stream.Custom:
		switch e.Name {
		case Delivered:
			for _, t := range ReachOf(e).To {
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
				c[r.RunID] = run{r.Agent, r.Parent}
			}
		}
	}
	whose, out := c[env.RunID], Event{Envelope: env}
	out.Agent, out.Whole = whose.agent, env.RunID
	for range len(c) { // however they are said to be parts of each other
		of := c[out.Whole].of
		if of == "" {
			break
		}
		out.Whole = of
	}
	if e, ok := env.Event.(stream.Custom); ok && env.RunID == "" {
		out.Own = e.Name == Delivered || e.Name == decided || e.Name == atWork
	}
	return out
}

// giveUp is how many times in a row an answer's stream is opened for nothing
// before it is given up. What is no answer is over at no time, and never is.
const (
	giveUp = 8
	never  = math.MaxInt
)

// joined gives the streams that open opens, one after the other, as one: from
// after the event after, and opened again where it broke off, most times in a
// row at most.
func (c *Client) joined(ctx context.Context, after int64, most int, open func(ctx context.Context, after int64) (*http.Response, error)) Heard {
	return func(yield func(Event, error) bool) {
		last := after
		whose, begun, told := cast{}, false, false // told is that this one said that it is lost, since it was there last
		for try := 0; ; {
			first, news, whole, more := !begun, false, false, true
			opened, ahead := false, time.Duration(0) // how far the server's clock is
			alive, stood, err := c.hear(ctx, last, open, func(env stream.Envelope) bool {
				e := whose.of(env) // whatever it is: the last stream may have been cut before it
				if !opened {
					opened, ahead = true, time.Until(env.At) // what a stream begins with is of now
				}
				e.Late = ahead - time.Until(env.At)
				is, servers := env.Event.(stream.Custom)
				if servers && is.Name == over {
					c.tellBack()
					whole = true
					return false
				}
				// What the server says first bears the number of what came before.
				if env.Seq < last || env.Seq == last && (!first || !servers) {
					return true // heard before
				}
				begun, last = true, env.Seq
				// Who is at work begins each stream, also one that is cut at once: that is no news,
				// and no sign that the server is back. That a stream stays open is, for a quiet one.
				if !servers || is.Name != atWork {
					news = true
					c.tellBack()
				}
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
			if news || alive > c.steady {
				try = 0
			}
			told = told && !news && !stood
			switch try++; {
			case try > most:
				yield(Event{}, fmt.Errorf("given up: %w", cutErr(err)))
				return
			// Once may be a server that restarts, and one that stood was there just now. What listens
			// says it each time, as something said may have got through since: tellLost tells it once.
			case try > 1 && !stood && (!told || most == never):
				told = true
				c.tellLost(cutErr(err))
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
// that slept, or changed its network, is never told. alive is for how long it
// gave signs of life, and stood is that it was open long enough for its server to be there.
func (c *Client) hear(ctx context.Context, after int64, open func(context.Context, int64) (*http.Response, error), each func(stream.Envelope) bool) (alive time.Duration, stood bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	resp, err := open(ctx, after)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	opened := time.Now()
	stays := time.AfterFunc(c.stays, c.tellBack)
	defer func() { stood = !stays.Stop() }()
	silent := time.AfterFunc(c.quiet, cancel)
	defer silent.Stop()
	r := stream.NewReader(awake{resp.Body, func() {
		silent.Reset(c.quiet)
		if alive = time.Since(opened); alive > c.stays { // another may have lost it meanwhile
			c.tellBack()
		}
	}})
	for {
		env, err := r.Next()
		if errors.Is(err, io.EOF) {
			return alive, false, nil
		}
		if err != nil {
			return alive, false, err
		}
		if !each(env) {
			return alive, false, nil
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
