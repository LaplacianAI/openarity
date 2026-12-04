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
	// The shim's exit file goes first: one a run before left would be read
	// as this one's until the shim, once running, removes it.
	msg, err := json.Marshal(startRequest{Process: processConfig{
		Cmd:  "/bin/bash",
		Args: []string{"-l", "-c", "rm -f " + shellJoin([]string{sandbox.ShimExitFile}) + "; exec " + shellJoin(argv)},
	}, Tag: processTag})
	if err != nil {
		return fmt.Errorf("e2b: encode the start request: %w", err)
	}
	// A command is a few hundred bytes; the bound keeps the frame's length
	// field, and the allocation, from ever overflowing.
	if len(msg) > maxStartRequest {
		return fmt.Errorf("%w: the command is %d bytes, over %d", sandbox.ErrRefused, len(msg), maxStartRequest)
	}
	// Dropping the stream is how Start returns; cancelling it ends the read.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	e := c.envdOf(r, token)
	resp, err := e.call(ctx, "start the command", "/process.Process/Start", connectJSON, connectFrame(msg))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	for {
		flags, payload, err := readEnvelope(resp.Body)
		if err != nil {
			return fmt.Errorf("e2b: the command's stream ended before it started: %w", err)
		}
		if flags&flagEndStream != 0 {
			if st := endStatus(payload); st != nil {
				return connectErrorText(st.Code, st.Message, e.secrets())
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
				cut(scrub(ev.Event.End.Status, e.secrets())), exitDetail(ev.Event.End.Error, e.secrets()))
		}
		// A keepalive, or data: keep reading for the start.
	}
}

// connectJSON is a Connect stream of JSON messages; a unary call is plain
// application/json.
const connectJSON = "application/connect+json"

// connectFrame is msg as the one envelope of a Connect stream's request: a
// flag byte, a 4-byte big-endian length, the message. msg is bounded by its
// caller: a start request by maxStartRequest, anything else is a few bytes.
func connectFrame(msg []byte) []byte {
	frame := make([]byte, 5, 5+len(msg))
	binary.BigEndian.PutUint32(frame[1:], uint32(len(msg))) //nolint:gosec // G115: bounded by every caller
	return append(frame, msg...)
}

// envd is envd in one room, reached with its token.
type envd struct {
	c     *Client
	r     room
	token string
}

func (c *Client) envdOf(r room, token string) envd { return envd{c: c, r: r, token: token} }

// secrets are what no error from envd may carry.
func (e envd) secrets() []string { return []string{e.c.apiKey, e.token, e.r.Traffic} }

// call sends one request to envd as E2B's SDKs send one: the room's token,
// and the default user as HTTP Basic with no password. A body is a POST of
// contentType, a Connect call; none is a GET. Anything but a 200 is an
// *envdError, worded for doing what; the caller closes a 200's body.
func (e envd) call(ctx context.Context, doing, path, contentType string, body []byte) (*http.Response, error) {
	method, rd := http.MethodGet, io.Reader(http.NoBody)
	if body != nil {
		method, rd = http.MethodPost, bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://"+host(e.r, envdPort)+path, rd)
	if err != nil {
		return nil, fmt.Errorf("e2b: %s: %w", doing, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Connect-Protocol-Version", "1")
	}
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(defaultUser+":")))
	req.Header.Set("X-Access-Token", e.token)
	resp, err := e.c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("e2b: %s: %w", doing, scrubErr(err, e.secrets()))
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		var st connectStatus
		_ = json.Unmarshal(raw, &st)
		return nil, &envdError{code: st.Code, err: connectError(doing, resp.StatusCode, raw, e.secrets())}
	}
	return resp, nil
}

// maxErrorBody bounds what is read of an error's body.
const maxErrorBody = 1 << 16

// connectStatus is a Connect error: sent as an HTTP error's body, or in the
// message that ends a stream.
type connectStatus struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// endStatus is the error the message ending a stream carries, nil for none.
func endStatus(payload []byte) *connectStatus {
	var end struct {
		Error *connectStatus `json:"error"`
	}
	_ = json.Unmarshal(payload, &end)
	return end.Error
}

// envdError is envd's answer to a call that failed: its Connect code, and
// the error as connectError words it.
type envdError struct {
	code string
	err  error
}

func (e *envdError) Error() string { return e.err.Error() }
func (e *envdError) Unwrap() error { return e.err }

// codeNotFound is envd's Connect code for a process it does not know.
const codeNotFound = "not_found"

// anyProcess is whether envd lists a process running in the room.
func (e envd) anyProcess(ctx context.Context) (bool, error) {
	resp, err := e.call(ctx, "list the room's processes", "/process.Process/List", "application/json", []byte(`{}`))
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	var out struct {
		Processes []json.RawMessage `json:"processes"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxEnvelope)).Decode(&out); err != nil {
		return false, errors.New("e2b: envd listed the processes in something not JSON")
	}
	return len(out.Processes) > 0, nil
}

// processState is what envd says of the room's tagged process.
type processState int

const (
	processRunning   processState = iota + 1 // its events still come
	processEnded                             // ended, with its exit code
	processForgotten                         // ended too long ago, or never tagged
)

// stateOf connects to the room's process by its tag and reads the first
// message: an end event, an end of stream, or any event of a process that
// runs. envd keeps an ended process's end event for a while (30 seconds) and
// answers not_found after.
func (e envd) stateOf(ctx context.Context) (processState, int, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	resp, err := e.call(ctx, "connect to the room's process", "/process.Process/Connect", connectJSON,
		connectFrame([]byte(`{"process":{"tag":"`+processTag+`"}}`)))
	var ee *envdError
	if errors.As(err, &ee) && ee.code == codeNotFound {
		return processForgotten, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()

	flags, payload, err := readEnvelope(resp.Body)
	if err != nil {
		return 0, 0, fmt.Errorf("e2b: the process's stream ended before it said anything: %w", err)
	}
	if flags&flagEndStream != 0 {
		st := endStatus(payload)
		if st == nil || st.Code == codeNotFound {
			return processForgotten, 0, nil
		}
		return 0, 0, fmt.Errorf("e2b: connect to the room's process: %w", connectErrorText(st.Code, st.Message, e.secrets()))
	}
	var ev processEvent
	if err := json.Unmarshal(payload, &ev); err != nil {
		return 0, 0, errors.New("e2b: envd sent a message that is not JSON")
	}
	if ev.Event.End != nil {
		return processEnded, ev.Event.End.ExitCode, nil
	}
	return processRunning, 0, nil
}

// shimExit is the shim's exit file. The shim writes it (apps/sandbox,
// cmd/sandbox/exitfile.go, exitRecord): the two are kept to the same JSON by
// a test on each side reading the same example.
type shimExit struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
}

// maxExitFile bounds what is read of the exit file: the shim writes at most
// ExitOutputBytes of output, and JSON writes a byte as up to six.
const maxExitFile = 6*sandbox.ExitOutputBytes + 4096

// exitFile reads the shim's exit file through envd's files API: nil when
// there is none, as in a room the shim does not run in, or one an older shim
// runs in. An empty one, as a shim that could not remove an earlier one
// leaves it, is an error, and Exited tells the exit without it. Its output
// is cut as every provider's is.
func (e envd) exitFile(ctx context.Context) (*shimExit, error) {
	q := url.Values{"path": {sandbox.ShimExitFile}, "username": {defaultUser}}
	resp, err := e.call(ctx, "read the exit file", "/files?"+q.Encode(), "", nil)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var rec shimExit
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxExitFile)).Decode(&rec); err != nil {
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
