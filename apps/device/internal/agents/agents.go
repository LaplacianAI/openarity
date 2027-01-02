// Package agents talks to a team's agents from the person's own computer. What
// they say goes out once, however often it has to be sent, and the answer is
// heard as it is written.
package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/sdk/stream"
)

// Client is this computer, linked to one team on one server.
type Client struct {
	// Lost, when set, is told that the server is not there, and why. It is
	// tried again all the same. Back is told once it is there again, also
	// where nothing new came in the chat. Neither may call this client.
	Lost func(error)
	Back func()

	mu   sync.Mutex // held while either is told, so that the last one told is how it is
	away bool

	server, key string
	http        *http.Client
	// quiet is how long a stream may say nothing before it is taken for cut:
	// the brain sends a sign of life every 15 seconds.
	quiet time.Duration
	// steady is how long one has to give signs of life to count as one that was
	// there: a server that restarts now and then is not lost.
	steady time.Duration
	// stays is how long one has to be open before its server counts as back, where nothing
	// new comes: one that is cut at once, again and again, is no server that is there.
	stays time.Duration
	// again is how long to wait before a cut stream is opened again, longer
	// each time.
	again func(try int) time.Duration
}

// New is a client with the key this computer was given when it was linked.
func New(server, key string) *Client {
	return &Client{
		server: server, key: key, http: client(), quiet: 45 * time.Second, steady: time.Minute, stays: time.Second,
		again: func(try int) time.Duration { return min(time.Second<<min(try, 5)/2, 15*time.Second) },
	}
}

func client() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone() //nolint:errcheck,forcetypeassert // it is one
	t.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{
		Transport: t,
		// A key goes to the server it is for, and to nowhere that names.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// tellLost is that the server is not there, which is told once until it is back.
func (c *Client) tellLost(why error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.away && c.Lost != nil {
		c.Lost(why)
	}
	c.away = true
}

// tellBack is that the server is there, whichever stream it was that lost it.
func (c *Client) tellBack() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.away && c.Back != nil {
		c.Back()
	}
	c.away = false
}

// Server is the address a person gives a server by, as the app keeps it. It has
// to be https, but for one on this very computer: a key goes to it with every
// call.
func Server(address string) (string, error) {
	address = strings.TrimSpace(address)
	if !strings.Contains(address, "://") {
		if local(hostOf(address)) {
			address = "http://" + address
		} else {
			address = "https://" + address
		}
	}
	u, err := url.Parse(address)
	if err == nil && strings.HasPrefix(u.Path+"/", "/ui/") { // any page of the dashboard, as it stands in their browser
		u.Path, u.RawQuery, u.Fragment = "", "", ""
	}
	switch {
	case err != nil || u.Hostname() == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "":
		return "", fmt.Errorf("%q is no address of a server alone, such as openarity.example.com", address)
	case u.Scheme == "http" && !local(u.Hostname()), u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("%s has to be https: this computer's key goes to it", u.Host)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

func hostOf(address string) string {
	u, err := url.Parse("//" + address)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// local is whether a host is this computer itself.
func local(host string) bool {
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

// SignedOutError is that this computer's key opens nothing any more.
type SignedOutError struct {
	At time.Time // when it was signed out; none for a key the server never knew
	By string    // who did it, by name; nobody when its person left the team
}

func (e *SignedOutError) Error() string {
	if e.At.IsZero() {
		return "this computer is not linked"
	}
	if e.By == "" {
		return "this computer was signed out"
	}
	return "this computer was signed out by " + e.By
}

// RefusedError is the server's own word on why it did not do something.
type RefusedError struct {
	Status int
	Why    string
}

func (e *RefusedError) Error() string { return e.Why }

// Linked is a computer that was just linked. Key is told this once.
type Linked struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Team string `json:"team"`
	Key  string `json:"key"`
}

// String leaves the key out, so that no log gets one by mistake.
func (l Linked) String() string { return l.Name + ", linked to " + l.Team }

// GoString is the same for %#v.
func (l Linked) GoString() string { return l.String() }

// LogValue is the same for a log that writes each field.
func (l Linked) LogValue() slog.Value { return slog.StringValue(l.String()) }

// Claim trades the pass a browser brought, with the secret behind the link, for
// this computer's key.
func Claim(ctx context.Context, server, pass, verifier, version string) (Linked, error) {
	var out Linked
	c := &Client{server: server, http: client()}
	err := c.call(ctx, http.MethodPost, "/device/claim", map[string]string{"pass": pass, "verifier": verifier, "app_version": version}, &out)
	if err == nil && (out.Key == "" || out.Team == "") {
		err = errors.New("the server's answer holds no key")
	}
	return out, err
}

// Self is what the server knows of this computer: whose it is, and whom it may
// call.
type Self struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Person string `json:"person"`
	Team   struct {
		Name string `json:"name"`
	} `json:"team"`
	Bots []Bot `json:"bots"`
}

// Bot is an agent, and the word people call it by. The one with none goes by
// its own name, and hears what is for nobody else.
type Bot struct {
	ID    string `json:"id"`
	Agent string `json:"agent"`
	Word  string `json:"word"`
}

// Self asks the server about this computer.
func (c *Client) Self(ctx context.Context) (Self, error) {
	var out Self
	return out, c.call(ctx, http.MethodGet, "/device", nil, &out)
}

// SignOut gives the key up. One that opens nothing already is as good.
func (c *Client) SignOut(ctx context.Context) error {
	err := c.call(ctx, http.MethodDelete, "/device", nil, nil)
	if out := new(SignedOutError); errors.As(err, &out) {
		return nil
	}
	return err
}

// callIn is how long a call with a short answer may take.
const callIn = 30 * time.Second

// call makes one call and reads its answer into out, which may be nil.
func (c *Client) call(ctx context.Context, method, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callIn)
	defer cancel()
	resp, err := c.open(ctx, method, path, body, stream.Start)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, answerMost)).Decode(out); err != nil {
		return fmt.Errorf("the server's answer makes no sense: %w", err)
	}
	return nil
}

const (
	answerMost = 1 << 20 // bytes of an answer that is no stream
	whyMost    = 500     // bytes of why something was refused
)

// open makes one request. Its response is good, and its body open; any other
// answer is an error. after is the last event heard, for a stream that goes on
// from there; stream.Start is none.
func (c *Client) open(ctx context.Context, method, path string, body any, after int64) (*http.Response, error) {
	var send io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		send = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.server+path, send)
	if err != nil {
		return nil, err
	}
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if after != stream.Start {
		req.Header.Set("Last-Event-ID", fmt.Sprint(after))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the server cannot be reached: %w", unwrap(err))
	}
	if resp.StatusCode/100 == 2 {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	return nil, refused(resp, c.key != "")
}

// unwrap leaves out the address of a request, which may hold what nobody
// should read out.
func unwrap(err error) error {
	if u := new(url.Error); errors.As(err, &u) {
		return u.Err
	}
	return err
}

// refused is what an answer that is not good means. keyed is whether the
// request had this computer's key.
func refused(resp *http.Response, keyed bool) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, whyMost))
	// Something between here and the server may ask for a sign-in of its own,
	// which says nothing of this key.
	servers := strings.Contains(resp.Header.Get("WWW-Authenticate"), `realm="openarity device"`)
	if resp.StatusCode == http.StatusUnauthorized && keyed && servers {
		var out struct {
			At time.Time `json:"signed_out_at"`
			By string    `json:"signed_out_by"`
		}
		_ = json.Unmarshal(b, &out) // any other answer is a key it never knew
		return &SignedOutError{At: out.At, By: out.By}
	}
	why := strings.TrimSpace(string(b))
	if why == "" || strings.HasPrefix(why, "<") || resp.StatusCode >= 500 {
		why = fmt.Sprintf("the server answered %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	if resp.StatusCode == http.StatusUnauthorized && keyed {
		why = "something on the way to the server wants a sign-in of its own: " + why
	}
	return &RefusedError{Status: resp.StatusCode, Why: why}
}
