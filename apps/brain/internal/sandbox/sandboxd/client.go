// Package sandboxd is the brain's client for sandboxd, the self-hosted
// sandbox provider in apps/sandbox. It speaks sandboxd's HTTP API and nothing
// else: the brain and sandboxd share no code, only that API.
package sandboxd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
)

// maxReply bounds what is read of any answer: sandboxd's are a line long.
const maxReply = 1 << 20

// Client is sandbox.Rooms against one sandboxd.
type Client struct {
	base   string
	token  string
	client *http.Client
}

var _ sandbox.Rooms = (*Client)(nil)

// New returns a client for the sandboxd at baseURL, authenticating with
// token. The http.Client is the caller's, so the caller decides what it may
// dial; a nil one panics.
func New(baseURL, token string, client *http.Client) *Client {
	if client == nil {
		panic("sandboxd: a nil http client")
	}
	return &Client{base: strings.TrimRight(baseURL, "/"), token: token, client: client}
}

type egressBody struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type createBody struct {
	Image  string            `json:"image"`
	Env    map[string]string `json:"env"`
	Egress []egressBody      `json:"egress"`
	Labels map[string]string `json:"labels"`
	// sandboxd serves a public room through its proxy, and gives a
	// workspace room its /workspace and its size.
	Network   string        `json:"network,omitempty"`
	Workspace bool          `json:"workspace,omitempty"`
	Size      *sandbox.Size `json:"size,omitempty"`
}

func (c *Client) Create(ctx context.Context, s sandbox.Spec) (string, error) {
	body := createBody{
		Image:  s.Image,
		Env:    nonNil(s.Env),
		Egress: make([]egressBody, 0, len(s.Egress)),
		Labels: nonNil(s.Labels),

		Network:   string(s.Network),
		Workspace: s.Workspace,
		Size:      s.Size,
	}
	for _, e := range s.Egress {
		body.Egress = append(body.Egress, egressBody{Host: e.Host, Port: e.Port})
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/rooms", body, http.StatusCreated, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("sandboxd made a room and named no id")
	}
	return out.ID, nil
}

func (c *Client) Start(ctx context.Context, room string, argv []string) error {
	body := struct {
		Argv []string `json:"argv"`
	}{Argv: argv}
	return c.do(ctx, http.MethodPost, roomPath(room)+"/start", body, http.StatusNoContent, nil)
}

func (c *Client) URL(ctx context.Context, room string, port int) (sandbox.Endpoint, error) {
	var out struct {
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	}
	path := roomPath(room) + "/ports/" + strconv.Itoa(port)
	if err := c.do(ctx, http.MethodGet, path, nil, http.StatusOK, &out); err != nil {
		return sandbox.Endpoint{}, err
	}
	if out.URL == "" {
		return sandbox.Endpoint{}, errors.New("sandboxd named no url for the port")
	}
	h := http.Header{}
	for k, v := range out.Headers {
		h.Set(k, v)
	}
	return sandbox.Endpoint{URL: out.URL, Header: h}, nil
}

// Delete treats a room that is already gone as deleted.
func (c *Client) Delete(ctx context.Context, room string) error {
	err := c.do(ctx, http.MethodDelete, roomPath(room), nil, http.StatusNoContent, nil)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	return err
}

// Stop stops the room; sandboxd keeps a workspace's files on its volume.
func (c *Client) Stop(ctx context.Context, room string) error {
	err := c.do(ctx, http.MethodPost, roomPath(room)+"/stop", nil, http.StatusNoContent, nil)
	if isNotStarted(err) {
		// never started: there is nothing running to stop
		return nil
	}
	return err
}

// Resume starts the room again. Docker starts the room's container with its
// own command, so argv is not sent.
func (c *Client) Resume(ctx context.Context, room string, _ []string) error {
	err := c.do(ctx, http.MethodPost, roomPath(room)+"/resume", nil, http.StatusNoContent, nil)
	if isNotStarted(err) {
		// Its container is gone (pruned, or never made): there is nothing
		// to resume, and the keeper replaces it.
		return fmt.Errorf("%w: %w", sandbox.ErrNotFound, err)
	}
	return err
}

// Exited asks sandboxd how the room's command is doing. One from before it
// could say has no such route, which Go's router answers with 405: it
// cannot tell.
func (c *Client) Exited(ctx context.Context, room string) (*sandbox.Exit, error) {
	var out struct {
		State       string `json:"state"`
		ExitCode    int    `json:"exit_code"`
		OutOfMemory bool   `json:"out_of_memory"`
		Output      string `json:"output"`
	}
	err := c.do(ctx, http.MethodGet, roomPath(room), nil, http.StatusOK, &out)
	var a *answered
	switch {
	case errors.As(err, &a) && a.status == http.StatusMethodNotAllowed:
		return nil, nil
	case err != nil:
		return nil, err
	case out.State != "exited":
		return nil, nil
	}
	return &sandbox.Exit{Code: out.ExitCode, OutOfMemory: out.OutOfMemory, Output: out.Output}, nil
}

func roomPath(room string) string { return "/v1/rooms/" + url.PathEscape(room) }

func nonNil(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// do sends one request and checks its status. A request body holds secrets
// (the room's env), so no error here carries it.
func (c *Client) do(ctx context.Context, method, path string, in any, want int, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("encoding the request to sandboxd: %w", err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return fmt.Errorf("building the request to sandboxd: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return sandbox.Unanswered(ctx, fmt.Errorf("sandboxd %s %s: %w", method, path, err))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	if err != nil {
		return fmt.Errorf("reading sandboxd's answer: %w", err)
	}
	if resp.StatusCode != want {
		return statusError(resp.StatusCode, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decoding sandboxd's answer: %w", err)
		}
	}
	return nil
}

func statusError(status int, raw []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	switch status {
	case http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %s", sandbox.ErrRefused, e.Error)
	case http.StatusNotFound:
		return sandbox.ErrNotFound
	case http.StatusServiceUnavailable:
		// sandboxd says why after its prefix; an older one says only that.
		if strings.HasPrefix(e.Error, "the sandbox is busy") {
			if reason := strings.TrimPrefix(e.Error, "the sandbox is busy"); reason != "" {
				return fmt.Errorf("%w%s", sandbox.ErrFull, reason)
			}
			return sandbox.ErrFull
		}
	case http.StatusConflict:
		return &conflict{msg: e.Error}
	}
	err := &answered{status: status, msg: e.Error}
	// A gateway's answer, not sandboxd's: sandboxd says why it refuses, and
	// what it says (an image it cannot pull) is not ended by waiting.
	if sandbox.Down(status) && e.Error == "" {
		return fmt.Errorf("%w: %w", sandbox.ErrUnavailable, err)
	}
	return err
}

// answered is any other status sandboxd, or a gateway in front of it, gave,
// with what it said; a caller that knows what one means reads its status.
type answered struct {
	status int
	msg    string
}

func (a *answered) Error() string {
	if a.msg == "" {
		return fmt.Sprintf("sandboxd answered %d", a.status)
	}
	return fmt.Sprintf("sandboxd answered %d: %s", a.status, a.msg)
}

// conflict is sandboxd's 409: a room started twice, or one not started yet.
type conflict struct{ msg string }

func (c *conflict) Error() string { return "sandboxd answered 409: " + c.msg }

func isNotStarted(err error) bool {
	var c *conflict
	return errors.As(err, &c) && strings.Contains(c.msg, "has not started")
}
