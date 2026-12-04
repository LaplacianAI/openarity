package e2b

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
)

// envd speaks Connect (connectrpc.com/docs/protocol) with JSON messages. Start
// is a server stream: the body is one envelope, a flag byte and a 4-byte
// big-endian length and the message, and the answer is envelopes back, the
// first of them {"event":{"start":{"pid":N}}}. The last, flagged 0x02, ends
// the stream and may carry an error.
const (
	flagEndStream = 0x02
	// maxEnvelope bounds one message from envd; the first is a few bytes.
	maxEnvelope = 1 << 20
	// defaultUser is who E2B's SDKs run commands as; envd takes it as the
	// user of HTTP Basic, with no password.
	defaultUser = "user"
)

type processConfig struct {
	Cmd  string   `json:"cmd"`
	Args []string `json:"args"`
}

// processTag is the tag Start gives the room's process, by which envd tells
// its exit for a while after it ends.
const processTag = "openarity"

type startRequest struct {
	Process processConfig `json:"process"`
	Tag     string        `json:"tag"`
	// Stdin false: the shim reads none, and a pipe nobody closes is a leak.
	Stdin bool `json:"stdin"`
}

type processEvent struct {
	Event struct {
		Start *struct {
			PID uint32 `json:"pid"`
		} `json:"start"`
		End *struct {
			ExitCode int    `json:"exitCode"`
			Status   string `json:"status"`
			Error    string `json:"error"`
		} `json:"end"`
	} `json:"event"`
}

// maxStartRequest bounds the start request envd is sent.
const maxStartRequest = 1 << 20

// startProcess asks envd to run argv, waits for its start event and lets go of
// the stream. envd keeps the process running when the stream is dropped, as it
// does for E2B's own SDKs' background commands.
func (c *Client) startProcess(ctx context.Context, r room, token string, argv []string) error {
	// exec, so the login shell is replaced by the command rather than left
	// as its parent: a shell kept running would hold the room's environment,
	// its secrets among them, where the command's own children could read it.
	msg, err := json.Marshal(startRequest{Process: processConfig{
		Cmd:  "/bin/bash",
		Args: []string{"-l", "-c", "exec " + shellJoin(argv)},
	}, Tag: processTag})
	if err != nil {
		return fmt.Errorf("e2b: encode the start request: %w", err)
	}
	// A command is a few hundred bytes; the bound keeps the frame's length
	// field, and the allocation, from ever overflowing.
	if len(msg) > maxStartRequest {
		return fmt.Errorf("%w: the command is %d bytes, over %d", sandbox.ErrRefused, len(msg), maxStartRequest)
	}
	frame := make([]byte, 5, 5+len(msg))
	binary.BigEndian.PutUint32(frame[1:], uint32(len(msg))) //nolint:gosec // G115: bounded by maxStartRequest above
	frame = append(frame, msg...)

	// Dropping the stream is how Start returns; cancelling it ends the read.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	req, err := envdRequest(ctx, r, token, "/process.Process/Start", "application/connect+json", frame)
	if err != nil {
		return fmt.Errorf("e2b: build the start request: %w", err)
	}
	secrets := []string{c.apiKey, token, r.Traffic}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("e2b: start the command: %w", scrubErr(err, secrets))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		return connectError("start the command", resp.StatusCode, raw, secrets)
	}
	for {
		flags, payload, err := readEnvelope(resp.Body)
		if err != nil {
			return fmt.Errorf("e2b: the command's stream ended before it started: %w", err)
		}
		if flags&flagEndStream != 0 {
			var end struct {
				Error *struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			_ = json.Unmarshal(payload, &end)
			if end.Error != nil {
				return connectErrorText(end.Error.Code, end.Error.Message, secrets)
			}
			return errors.New("e2b: the command's stream ended before it started")
		}
		var ev processEvent
		if err := json.Unmarshal(payload, &ev); err != nil {
			return errors.New("e2b: envd sent a message that is not JSON")
		}
		switch {
		case ev.Event.Start != nil:
			return nil
		case ev.Event.End != nil:
			// It exited before anyone could ask: a command not found, say.
			return fmt.Errorf("e2b: the command ended at once (%s)%s",
				cut(scrub(ev.Event.End.Status, secrets)), exitDetail(ev.Event.End.Error, secrets))
		}
		// A keepalive, or data: keep reading for the start.
	}
}

// envdRequest is a call to envd in the room, as E2B's SDKs make one: its
// token, and the default user as HTTP Basic with no password. body nil is a
// GET.
func envdRequest(ctx context.Context, r room, token, path, contentType string, body []byte) (*http.Request, error) {
	method, rd := http.MethodGet, io.Reader(http.NoBody)
	if body != nil {
		method, rd = http.MethodPost, bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://"+host(r, envdPort)+path, rd)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Connect-Protocol-Version", "1")
	}
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(defaultUser+":")))
	req.Header.Set("X-Access-Token", token)
	return req, nil
}

// anyProcess is whether envd lists a process running in the room: List, a
// unary Connect call with a JSON body.
func (c *Client) anyProcess(ctx context.Context, r room, token string) (bool, error) {
	req, err := envdRequest(ctx, r, token, "/process.Process/List", "application/json", []byte(`{}`))
	if err != nil {
		return false, fmt.Errorf("e2b: build the list request: %w", err)
	}
	secrets := []string{c.apiKey, token, r.Traffic}
	resp, err := c.http.Do(req)
	if err != nil {
		return false, fmt.Errorf("e2b: list the room's processes: %w", scrubErr(err, secrets))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxEnvelope))
	if resp.StatusCode != http.StatusOK {
		return false, connectError("list the room's processes", resp.StatusCode, raw, secrets)
	}
	var out struct {
		Processes []json.RawMessage `json:"processes"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return false, errors.New("e2b: envd listed the processes in something not JSON")
	}
	return len(out.Processes) > 0, nil
}

// ended is what envd says of the tagged process: running again, its exit
// code, or nothing it still knows.
type ended struct {
	running, known bool
	code           int
}

// endOf connects to the room's process by its tag. envd answers an ended
// one with its end event for a while, and not_found after; a running one
// with its events, of which the first is enough.
func (c *Client) endOf(ctx context.Context, r room, token string) (ended, error) {
	msg := []byte(`{"process":{"tag":"` + processTag + `"}}`)
	frame := make([]byte, 5, 5+len(msg))
	binary.BigEndian.PutUint32(frame[1:], uint32(len(msg))) //nolint:gosec // G115: a constant message of a few bytes
	frame = append(frame, msg...)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := envdRequest(ctx, r, token, "/process.Process/Connect", "application/connect+json", frame)
	if err != nil {
		return ended{}, fmt.Errorf("e2b: build the connect request: %w", err)
	}
	secrets := []string{c.apiKey, token, r.Traffic}
	resp, err := c.http.Do(req)
	if err != nil {
		return ended{}, fmt.Errorf("e2b: connect to the room's process: %w", scrubErr(err, secrets))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		if notFound(raw) {
			return ended{}, nil
		}
		return ended{}, connectError("connect to the room's process", resp.StatusCode, raw, secrets)
	}
	// The first message is enough: an end, the stream's end, or any event
	// of a process that runs.
	flags, payload, err := readEnvelope(resp.Body)
	if err != nil {
		return ended{}, fmt.Errorf("e2b: the process's stream ended before it said anything: %w", err)
	}
	if flags&flagEndStream != 0 {
		if notFound(payload) {
			return ended{}, nil
		}
		var end struct {
			Error *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(payload, &end)
		if end.Error != nil {
			return ended{}, fmt.Errorf("e2b: connect to the room's process: %w", connectErrorText(end.Error.Code, end.Error.Message, secrets))
		}
		return ended{}, nil
	}
	var ev processEvent
	if err := json.Unmarshal(payload, &ev); err != nil {
		return ended{}, errors.New("e2b: envd sent a message that is not JSON")
	}
	if ev.Event.End != nil {
		return ended{known: true, code: ev.Event.End.ExitCode}, nil
	}
	return ended{running: true}, nil
}

// notFound is a Connect error whose code is not_found, sent as an HTTP error
// or as the end of a stream.
func notFound(raw []byte) bool {
	var e struct {
		Code  string `json:"code"`
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	return e.Code == "not_found" || (e.Error != nil && e.Error.Code == "not_found")
}

// shimExit is the shim's exit file (apps/sandbox/cmd/sandbox, exitRecord).
type shimExit struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
}

// exitFile reads the shim's exit file through envd's files API: nil when
// there is none, as in a room the shim does not run in, or an older shim.
// Its output is cut as every provider's is.
func (c *Client) exitFile(ctx context.Context, r room, token string) (*shimExit, error) {
	q := url.Values{"path": {sandbox.ShimExitFile}, "username": {defaultUser}}
	req, err := envdRequest(ctx, r, token, "/files?"+q.Encode(), "", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, scrubErr(err, []string{c.apiKey, token, r.Traffic})
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("e2b: read the exit file: %d", resp.StatusCode)
	}
	var rec shimExit
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4*sandbox.ExitOutputBytes)).Decode(&rec); err != nil {
		return nil, fmt.Errorf("e2b: read the exit file: %w", err)
	}
	rec.Output, err = sandbox.ReadTail(strings.NewReader(rec.Output), sandbox.ExitOutputBytes)
	return &rec, err
}

func exitDetail(e string, secrets []string) string {
	if e == "" {
		return ""
	}
	return ": " + cut(scrub(e, secrets))
}

func readEnvelope(r io.Reader) (byte, []byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > maxEnvelope {
		return 0, nil, errors.New("an envelope is too large")
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return head[0], payload, nil
}

// connectError reads a Connect error sent as a plain HTTP error: JSON with a
// code and a message. A 404 is a sandbox E2B's proxy no longer knows.
func connectError(action string, status int, raw []byte, secrets []string) error {
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &e)
	err := connectErrorText(e.Code, e.Message, secrets)
	text := fmt.Sprintf("e2b: %s: %d", action, status)
	if err != nil {
		text = fmt.Sprintf("%s %s", text, err)
	}
	if status == http.StatusNotFound {
		return fmt.Errorf("%w (%s)", sandbox.ErrNotFound, text)
	}
	return errors.New(text)
}

func connectErrorText(code, message string, secrets []string) error {
	m := cut(scrub(message, secrets))
	switch {
	case code != "" && m != "":
		return fmt.Errorf("%s: %s", code, m)
	case code != "":
		return errors.New(code)
	case m != "":
		return errors.New(m)
	}
	return nil
}

// shellJoin quotes argv into one string for bash -c: each word in single
// quotes, a quote inside one written '\”.
func shellJoin(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(words, " ")
}
