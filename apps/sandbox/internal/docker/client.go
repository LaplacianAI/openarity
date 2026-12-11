// Package docker is the small part of the Docker Engine API sandboxd uses,
// spoken over the daemon's unix socket with net/http. The moby client would
// bring a few dozen modules for six calls.
package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// apiVersion is the oldest Engine API a current daemon still serves.
const apiVersion = "v1.44"

// Error is the daemon refusing a call.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("docker answered %d: %s", e.Status, e.Message) }

// IsNotFound reports whether err is the daemon saying a thing does not exist.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// IsConflict reports whether err is the daemon refusing because of what
// else uses the thing: an image a container was made from.
func IsConflict(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusConflict
}

// PullStall is how long a pull may go without a word from the daemon before
// it is given up. The daemon reports a layer's download and extraction as
// they go, many times a minute, so a pull this quiet is stuck, not slow.
const PullStall = 3 * time.Minute

// ErrStalled is a pull given up because the daemon went PullStall without
// a word.
var ErrStalled = errors.New("the pull stalled")

// Client talks to one daemon.
type Client struct {
	http *http.Client
	// pull has no overall timeout: a pull is as long as the image is large,
	// and ends with its context, or when it stalls.
	pull *http.Client
	// stall is how long a pull may be silent: PullStall but in tests.
	stall time.Duration
}

// New returns a client for the daemon listening on the unix socket.
func New(socket string) *Client {
	d := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.DialContext(ctx, "unix", socket)
		},
	}
	return &Client{
		http:  &http.Client{Timeout: 2 * time.Minute, Transport: tr},
		pull:  &http.Client{Transport: tr},
		stall: PullStall,
	}
}

// Container is the part of a container's configuration the daemon is given.
// sandboxd builds every one itself, so there are no fields a request could
// reach: this is the whole of what can be set.
type Container struct {
	Image      string
	Entrypoint []string
	Env        []string
	Labels     map[string]string
	User       string
	HostConfig HostConfig
}

// HostConfig is the hardening.
type HostConfig struct {
	ReadonlyRootfs bool
	Privileged     bool
	Tmpfs          map[string]string
	CapDrop        []string
	SecurityOpt    []string
	PidsLimit      int64
	Memory         int64
	MemorySwap     int64
	NanoCPUs       int64
	NetworkMode    string
	ExtraHosts     []string
	RestartPolicy  RestartPolicy
	// Mounts are named volumes, by the path they are mounted at: a
	// workspace's files, which outlive the container being stopped.
	Mounts map[string]string
}

type RestartPolicy struct{ Name string }

// Network is a network as the daemon reports it.
type Network struct {
	ID         string
	Name       string
	Labels     map[string]string
	Internal   bool
	Containers map[string]Member // by container id
	// Created is when the daemon made it: for a room, when it was created.
	Created time.Time
}

// Member is a container on a network.
type Member struct {
	Name string
	IPv4 string // an address, without the prefix length
}

// CreateNetwork makes an internal bridge network: containers on it reach
// each other and nothing outside.
func (c *Client) CreateNetwork(ctx context.Context, name string, labels map[string]string) error {
	body := map[string]any{"Name": name, "Driver": "bridge", "Internal": true, "Labels": labels, "CheckDuplicate": true}
	return c.do(ctx, http.MethodPost, "/networks/create", nil, body, nil)
}

func (c *Client) InspectNetwork(ctx context.Context, name string) (Network, error) {
	var raw networkJSON
	if err := c.do(ctx, http.MethodGet, "/networks/"+url.PathEscape(name), nil, nil, &raw); err != nil {
		return Network{}, err
	}
	return raw.network(), nil
}

// ListNetworks returns the networks carrying every one of the labels.
func (c *Client) ListNetworks(ctx context.Context, label string) ([]Network, error) {
	f, _ := json.Marshal(map[string][]string{"label": {label}})
	var raw []networkJSON
	if err := c.do(ctx, http.MethodGet, "/networks", url.Values{"filters": {string(f)}}, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]Network, 0, len(raw))
	for _, r := range raw {
		out = append(out, r.network())
	}
	return out, nil
}

func (c *Client) ConnectNetwork(ctx context.Context, network, container string) error {
	body := map[string]any{"Container": container}
	err := c.do(ctx, http.MethodPost, "/networks/"+url.PathEscape(network)+"/connect", nil, body, nil)
	var e *Error
	if errors.As(err, &e) && e.Status == http.StatusForbidden && strings.Contains(e.Message, "already exists") {
		return nil
	}
	return err
}

func (c *Client) DisconnectNetwork(ctx context.Context, network, container string) error {
	body := map[string]any{"Container": container, "Force": true}
	return c.do(ctx, http.MethodPost, "/networks/"+url.PathEscape(network)+"/disconnect", nil, body, nil)
}

func (c *Client) RemoveNetwork(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/networks/"+url.PathEscape(name), nil, nil, nil)
}

// CreateContainer returns the new container's id.
func (c *Client) CreateContainer(ctx context.Context, name string, ct Container) (string, error) {
	var out struct{ Id string } //nolint:revive,staticcheck // the daemon's spelling
	err := c.do(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, ct.json(), &out)
	return out.Id, err
}

func (c *Client) StartContainer(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(name)+"/start", nil, nil, nil)
}

// ContainerID resolves a name, or a short id, to the full id.
func (c *Client) ContainerID(ctx context.Context, nameOrID string) (string, error) {
	var out struct{ Id string } //nolint:revive,staticcheck // the daemon's spelling
	err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(nameOrID)+"/json", nil, nil, &out)
	return out.Id, err
}

// RemoveContainer stops and removes it; a container already gone is an
// IsNotFound error.
func (c *Client) RemoveContainer(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/containers/"+url.PathEscape(name), url.Values{"force": {"1"}, "v": {"1"}}, nil, nil)
}

// SplitRef splits an image reference into the repository and the tag or
// digest the Engine API takes apart: "host:5000/a/b:t" is "host:5000/a/b" and
// "t"; "a/b@sha256:..." is "a/b" and "sha256:..."; no tag means "latest",
// because an empty tag would pull every tag of the repository.
func SplitRef(ref string) (repo, tag string) {
	if r, d, ok := strings.Cut(ref, "@"); ok {
		// the digest decides; a tag beside it is dropped
		repo, _ = SplitRef(r)
		return repo, d
	}
	// A colon is a tag's only after the last slash: before it, it is the
	// registry's port.
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i], ref[i+1:]
	}
	return ref, "latest"
}

func imagePath(ref string) string {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return "/images/" + strings.Join(parts, "/")
}

// Image is an image the daemon holds: its ID, the references that name it,
// and its size on disk.
type Image struct {
	ID      string
	Tags    []string // repo:tag
	Digests []string // repo@sha256:…, what it was pulled by
	Size    int64
}

// ListImages lists the images the daemon holds, intermediate layers left out.
func (c *Client) ListImages(ctx context.Context) ([]Image, error) {
	var out []struct {
		ID          string `json:"Id"`
		RepoTags    []string
		RepoDigests []string
		Size        int64
	}
	if err := c.do(ctx, http.MethodGet, "/images/json", nil, nil, &out); err != nil {
		return nil, err
	}
	images := make([]Image, 0, len(out))
	for _, o := range out {
		images = append(images, Image{ID: o.ID, Tags: named(o.RepoTags), Digests: named(o.RepoDigests), Size: o.Size})
	}
	return images, nil
}

// named drops the daemon's placeholders for an image with no tag or no
// digest, "<none>:<none>" and "<none>@<none>".
func named(refs []string) []string {
	var out []string
	for _, r := range refs {
		if !strings.HasPrefix(r, "<none>") {
			out = append(out, r)
		}
	}
	return out
}

// ImageID is the ID of the image ref names; one the daemon lacks is an
// IsNotFound error.
func (c *Client) ImageID(ctx context.Context, ref string) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	err := c.do(ctx, http.MethodGet, imagePath(ref)+"/json", nil, nil, &out)
	return out.ID, err
}

// RemoveImage removes the reference ref, and the image once nothing else
// names it. It never forces: an image a container was made from, running or
// stopped, is an IsConflict error.
func (c *Client) RemoveImage(ctx context.Context, ref string) error {
	return c.do(ctx, http.MethodDelete, imagePath(ref), nil, nil, nil)
}

// HasImage reports whether the daemon holds the image.
func (c *Client) HasImage(ctx context.Context, ref string) (bool, error) {
	err := c.do(ctx, http.MethodGet, imagePath(ref)+"/json", nil, nil, nil)
	if IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// PullImage pulls the image and reads the progress to its end. The daemon
// answers 200 as soon as the pull starts and reports a failure after that as
// a message in the stream, so a 200 alone says nothing: the stream is the
// answer. A failure before the stream starts (the repository does not
// exist) is a plain error status. A pull has no overall time limit, only a
// stall limit: it is given up when the daemon goes PullStall without a word.
func (c *Client) PullImage(ctx context.Context, ref string) error {
	// Every message from the daemon is progress, and puts the stall off.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := time.AfterFunc(c.stall, func() { cancel(ErrStalled) })
	defer idle.Stop()
	err := c.pullImage(ctx, ref, func() { idle.Reset(c.stall) })
	// Only the pull's own ending is the stall: an error the daemon sent, or
	// the caller's context ending, is said as it is. The transport reports
	// the ending as the cause or as context.Canceled, depending on where the
	// read was.
	stalled := errors.Is(err, ErrStalled) || errors.Is(err, context.Canceled)
	if stalled && errors.Is(context.Cause(ctx), ErrStalled) {
		return fmt.Errorf("%w: the daemon reported no progress for %s", ErrStalled, c.stall)
	}
	return err
}

func (c *Client) pullImage(ctx context.Context, ref string, progress func()) error {
	repo, tag := SplitRef(ref)
	u := "http://docker/" + apiVersion + "/images/create?" + url.Values{"fromImage": {repo}, "tag": {tag}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.pull.Do(req)
	if err != nil {
		return fmt.Errorf("docker POST /images/create: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return apiError(resp)
	}
	dec := json.NewDecoder(resp.Body)
	for {
		var m struct {
			Error       string
			ErrorDetail struct{ Message string }
		}
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("reading the pull's progress: %w", err)
		}
		progress()
		if m.Error != "" || m.ErrorDetail.Message != "" {
			msg := m.ErrorDetail.Message
			if msg == "" {
				msg = m.Error
			}
			return &Error{Status: http.StatusOK, Message: msg}
		}
	}
}

// Ping fails unless the daemon answers.
func (c *Client) Ping(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, "/_ping", nil, nil, nil)
}

func (c *Client) do(ctx context.Context, method, path string, q url.Values, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	u := "http://docker/" + apiVersion + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("docker %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return apiError(resp)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// apiError is the daemon's refusal: the message it gave, or its body.
func apiError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var e struct{ Message string }
	_ = json.Unmarshal(raw, &e)
	if e.Message == "" {
		e.Message = strings.TrimSpace(string(raw))
	}
	return &Error{Status: resp.StatusCode, Message: e.Message}
}

type networkJSON struct {
	ID         string
	Name       string
	Labels     map[string]string
	Internal   bool
	Created    time.Time
	Containers map[string]struct {
		Name        string
		IPv4Address string
	}
}

func (n networkJSON) network() Network {
	out := Network{ID: n.ID, Name: n.Name, Labels: n.Labels, Internal: n.Internal, Created: n.Created, Containers: map[string]Member{}}
	for id, m := range n.Containers {
		ip, _, _ := strings.Cut(m.IPv4Address, "/")
		out.Containers[id] = Member{Name: m.Name, IPv4: ip}
	}
	return out
}

// json is the create body. Field names are the daemon's.
func (ct Container) json() map[string]any {
	h := ct.HostConfig
	return map[string]any{
		"Image":      ct.Image,
		"Entrypoint": ct.Entrypoint,
		"Cmd":        []string{},
		"Env":        ct.Env,
		"Labels":     ct.Labels,
		"User":       ct.User,
		"HostConfig": map[string]any{
			"ReadonlyRootfs": h.ReadonlyRootfs,
			"Privileged":     h.Privileged,
			"Tmpfs":          h.Tmpfs,
			"CapDrop":        h.CapDrop,
			"SecurityOpt":    h.SecurityOpt,
			"PidsLimit":      h.PidsLimit,
			"Memory":         h.Memory,
			"MemorySwap":     h.MemorySwap,
			"NanoCpus":       h.NanoCPUs,
			"NetworkMode":    h.NetworkMode,
			"ExtraHosts":     h.ExtraHosts,
			"RestartPolicy":  map[string]string{"Name": h.RestartPolicy.Name},
			"Mounts":         mounts(h.Mounts),
		},
		"NetworkingConfig": map[string]any{},
	}
}

// mounts is the daemon's form of named volumes, sorted so a body is the same
// every time.
func mounts(m map[string]string) []map[string]any {
	paths := make([]string, 0, len(m))
	for p := range m {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := make([]map[string]any, 0, len(m))
	for _, p := range paths {
		out = append(out, map[string]any{"Type": "volume", "Source": m[p], "Target": p})
	}
	return out
}

// CreateVolume makes a named volume on the local driver.
func (c *Client) CreateVolume(ctx context.Context, name string, labels map[string]string) error {
	return c.do(ctx, http.MethodPost, "/volumes/create", nil, map[string]any{"Name": name, "Driver": "local", "Labels": labels}, nil)
}

// RemoveVolume removes it; one already gone is an IsNotFound error.
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(name), url.Values{"force": {"1"}}, nil, nil)
}

// StopContainer stops it, killing it after grace; one already stopped is not
// an error.
func (c *Client) StopContainer(ctx context.Context, name string, grace time.Duration) error {
	err := c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(name)+"/stop",
		url.Values{"t": {strconv.Itoa(int(grace / time.Second))}}, nil, nil)
	var e *Error
	if errors.As(err, &e) && e.Status == http.StatusNotModified {
		return nil
	}
	return err
}

// ContainerRunning reports whether the container is running; one that does
// not exist is an IsNotFound error.
func (c *Client) ContainerRunning(ctx context.Context, name string) (bool, error) {
	var out struct{ State struct{ Running bool } }
	err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(name)+"/json", nil, nil, &out)
	return out.State.Running, err
}

// ContainerState reports whether the container is running and when it last
// stopped. A container that never ran has the daemon's zero time, which is
// returned as the zero time.Time. One that does not exist is an IsNotFound
// error.
func (c *Client) ContainerState(ctx context.Context, name string) (running bool, finishedAt time.Time, err error) {
	var out struct {
		State struct {
			Running    bool
			FinishedAt string
		}
	}
	if err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(name)+"/json", nil, nil, &out); err != nil {
		return false, time.Time{}, err
	}
	if out.State.FinishedAt == "" {
		return out.State.Running, time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, out.State.FinishedAt)
	if err != nil {
		return false, time.Time{}, fmt.Errorf("the container's finish time %q: %w", out.State.FinishedAt, err)
	}
	return out.State.Running, t, nil
}

// Exit is how a container's process ended, as the daemon reports it.
type Exit struct {
	Running bool
	// Started is false for a container created and never run.
	Started   bool
	Code      int
	OOMKilled bool
}

// ContainerExit reports whether the container's process runs, and how it
// ended if it does not. One that does not exist is an IsNotFound error.
func (c *Client) ContainerExit(ctx context.Context, name string) (Exit, error) {
	var out struct {
		State struct {
			Running   bool
			ExitCode  int
			OOMKilled bool
			StartedAt string
		}
	}
	if err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(name)+"/json", nil, nil, &out); err != nil {
		return Exit{}, err
	}
	s := out.State
	// A container never started has the daemon's zero time.
	at, err := time.Parse(time.RFC3339Nano, s.StartedAt)
	started := err == nil && !at.IsZero()
	return Exit{Running: s.Running, Started: started, Code: s.ExitCode, OOMKilled: s.OOMKilled}, nil
}

// ContainerLogs is the last lines the container's process wrote, its stdout
// and stderr together: at most lastLines of them, and of those the last
// maxBytes.
func (c *Client) ContainerLogs(ctx context.Context, name string, lastLines, maxBytes int) ([]byte, error) {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "tail": {strconv.Itoa(lastLines)}}
	u := "http://docker/" + apiVersion + "/containers/" + url.PathEscape(name) + "/logs?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker GET /containers/%s/logs: %w", name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return nil, apiError(resp)
	}
	body := io.LimitReader(resp.Body, maxLogStream)
	if resp.Header.Get("Content-Type") == rawStream {
		// A container with a terminal: its output as it was written.
		raw, err := io.ReadAll(body)
		if err != nil {
			return nil, fmt.Errorf("reading the logs: %w", err)
		}
		return tail(raw, maxBytes), nil
	}
	return demux(body, maxBytes)
}

const (
	// maxLogStream bounds how much of a log stream is read, and so one frame.
	maxLogStream = 1 << 20
	// rawStream is the daemon's type for the logs of a container with a
	// terminal, which are not split into frames.
	rawStream = "application/vnd.docker.raw-stream"
)

// demux reads the daemon's log stream of a container with no terminal: each
// frame is a byte naming the stream (0 stdin, 1 stdout, 2 stderr), three
// zero bytes, its length as four big-endian bytes, then the bytes. Only the
// last limit bytes are kept. A frame the read limit cut short is kept as far
// as it goes: the end of the output is what is wanted.
func demux(r io.Reader, limit int) ([]byte, error) {
	var out []byte
	head := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, head); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return out, nil
			}
			return nil, fmt.Errorf("reading the logs: %w", err)
		}
		if head[0] > 2 || head[1] != 0 || head[2] != 0 || head[3] != 0 {
			return nil, errors.New("reading the logs: the daemon's answer is not a stream of frames")
		}
		n := binary.BigEndian.Uint32(head[4:])
		if n > maxLogStream {
			// The stream is read through that limit, so a larger frame
			// cannot be read whole: it is not the daemon's.
			return nil, fmt.Errorf("reading the logs: a frame of %d bytes", n)
		}
		chunk := make([]byte, n)
		got, err := io.ReadFull(r, chunk)
		out = tail(append(out, chunk[:got]...), limit)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return out, nil
			}
			return nil, fmt.Errorf("reading the logs: %w", err)
		}
	}
}

// tail is the last limit bytes of b.
func tail(b []byte, limit int) []byte {
	if len(b) > limit {
		return b[len(b)-limit:]
	}
	return b
}

// VolumeSizes is the bytes each volume carrying the label holds, by name, as
// the daemon measures them. The daemon walks every volume to answer, so it
// is asked rarely.
func (c *Client) VolumeSizes(ctx context.Context, label string) (map[string]int64, error) {
	var out struct {
		Volumes []struct {
			Name      string
			Labels    map[string]string
			UsageData struct{ Size int64 }
		}
	}
	if err := c.do(ctx, http.MethodGet, "/system/df", url.Values{"type": {"volume"}}, nil, &out); err != nil {
		return nil, err
	}
	sizes := map[string]int64{}
	for _, v := range out.Volumes {
		if _, ok := v.Labels[label]; ok {
			sizes[v.Name] = v.UsageData.Size
		}
	}
	return sizes, nil
}
