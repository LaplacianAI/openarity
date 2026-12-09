// Package sandbox is the brain's view of a sandbox provider: somewhere that
// makes rooms, runs a command in one, and gives the address of a port in it.
// A team chooses its provider in settings; each has a client of its own in a
// package below this one, and nothing else in the brain knows which is used.
//
// A command MCP server runs in a room behind the shim (apps/sandbox), which
// serves it over Streamable HTTP, so the brain reaches it like a URL server.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
)

type Provider string

const (
	None     Provider = "none"
	E2B      Provider = "e2b"
	Daytona  Provider = "daytona"
	Sandboxd Provider = "sandboxd"
)

// An Image is which room image a team's rooms start from: one of the brain's,
// or the team's own. The team chooses it beside its provider; the brain
// resolves it to a reference each provider takes. What differs between the
// images is said here, by its methods, and nowhere else.
type Image string

const (
	// Lite is Node, Python and uv: the image every room started from before
	// a team could choose.
	Lite Image = "lite"
	// Standard is Lite with a browser, the office and PDF tools, and Go.
	Standard Image = "standard"
	// Own is the team's own image, built FROM one of the brain's with the
	// programs its skills call. The team names its reference; the brain knows
	// nothing of what is in it, and checks only that its rooms speak the
	// contract (RoomContract) the brain does.
	Own Image = "own"
)

// MinMemoryMBStandard is the least memory a standard room is sized at: what
// its heaviest load (a cold browser page, a 20-slide render) was measured to
// fit, rounded up. The team_settings_sandbox_room_image_memory CHECK holds
// the same number.
const MinMemoryMBStandard = 768

// ImageChoices names the images as an error message lists them.
var ImageChoices = string(Lite) + ", " + string(Standard) + " or " + string(Own)

// Valid is whether i names one of the images.
func (i Image) Valid() bool { return i == Lite || i == Standard || i == Own }

// MinMemoryMB is the least memory a room of the image is sized at; Lite has
// no floor of its own, and the team sizes its own image's rooms.
func (i Image) MinMemoryMB() int {
	if i == Standard {
		return MinMemoryMBStandard
	}
	return 0
}

// Suffix is what the image adds to the names it is published and built
// under: nothing for Lite, whose names are the ones from before a team could
// choose, so what was published and built then still matches.
func (i Image) Suffix() string {
	switch i {
	case Standard:
		return "-standard"
	case Own:
		return "-own"
	case Lite:
	}
	return ""
}

// RoomContractHeader is where a room's shim and workspace say, on every
// /healthz answer, the version of the API they speak to the brain; the
// sandbox module's internal/contract sets it. RoomContract is the least
// version this brain speaks to: a team's own image built FROM an older tag
// says less, or nothing (read as 0), and its rooms are refused.
const (
	RoomContractHeader = "Openarity-Room-Contract"
	RoomContract       = 1
)

// ShimPort is where the shim listens in every room.
const ShimPort = 8080

// ShimExitFileEnv names where a room's shim leaves its exit code and last
// output when it fails, and ShimExitFile is that place: read by a provider
// that keeps nothing of a command once it ends. An older shim ignores it.
const (
	ShimExitFileEnv = "SHIM_EXIT_FILE"
	ShimExitFile    = "/tmp/openarity-shim-exit.json"
)

// A HostPort is one place a room may connect to. It is stored as a command
// MCP server's egress, in this shape.
type HostPort struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// A Spec is what a room is made with. Env holds values, secrets among them:
// a client sends it to its provider and never logs it.
type Spec struct {
	// Image is the provider's own name for what a room starts from: an E2B
	// template, a Daytona image or snapshot, a sandboxd image.
	Image  string
	Env    map[string]string
	Egress []HostPort
	// Network is what the room may reach: NetworkListed, its Egress and
	// nothing else; or NetworkPublic, every public address and no private,
	// loopback or link-local one, with Egress empty. A provider that cannot
	// keep a public room off private addresses refuses it with ErrRefused,
	// rather than make a room that reaches them.
	Network Network
	// Workspace is a room an agent works in, which needs a writable
	// /workspace and room to build and run things. The room image has the
	// directory; a provider that sizes rooms per request sizes this one for
	// work, and one whose template sets the size leaves it to the template.
	Workspace bool
	// Size is the team's own size for a workspace room; nil is the
	// provider's. A provider refuses, with ErrRefused, a size past what it
	// allows; one whose template sets the size is given a template built at
	// it.
	Size *Size
	// Labels find a room again; a provider without labels keeps them as
	// metadata or ignores them.
	Labels map[string]string
}

// Size is a workspace room's memory, CPUs and disk.
type Size struct {
	MemoryMB int `json:"memory_mb"`
	CPUs     int `json:"cpus"`
	DiskMB   int `json:"disk_mb"`
}

// A Shape is what a room is made of: the image it starts from and its size,
// nil for the provider's own. An E2B template is built at one shape.
type Shape struct {
	Image Image
	// OwnRef is the team's own image's reference, when Image is Own.
	OwnRef string
	Size   *Size
}

// A Network is what a room may reach.
type Network string

const (
	// NetworkListed is the zero value: the room's Egress, and nothing else.
	NetworkListed Network = ""
	// NetworkPublic is the public internet and nothing private.
	NetworkPublic Network = "public"
)

// PrivateNetworks are the ranges a public room must never reach, for a
// provider that takes them as a deny list: private, carrier-grade NAT,
// loopback, link-local (cloud metadata among it), and their IPv6 kin.
var PrivateNetworks = []string{
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.0.0.0/24", "192.168.0.0/16", "198.18.0.0/15",
	"::1/128", "fc00::/7", "fe80::/10",
}

// An Endpoint reaches a port in a room: its base URL, and the headers the
// provider wants on every request to it.
type Endpoint struct {
	URL    string
	Header http.Header
}

// Rooms are one provider's rooms, as one team's credentials reach them.
type Rooms interface {
	// Create makes a room and returns its id. It refuses, with ErrRefused, a
	// spec the provider cannot honour, such as an egress port it cannot
	// allow; nothing is left behind.
	Create(ctx context.Context, s Spec) (string, error)
	// Start runs argv in the room in the background: it returns once the
	// command is started, not when it ends.
	Start(ctx context.Context, room string, argv []string) error
	// URL is the address of port in the room.
	URL(ctx context.Context, room string, port int) (Endpoint, error)
	// Delete removes the room; a room already gone is not an error.
	Delete(ctx context.Context, room string) error
	// Stop stops the room, keeping its files: a stopped room holds none of
	// the provider's memory. One already stopped is not an error; one gone
	// is ErrNotFound.
	Stop(ctx context.Context, room string) error
	// Resume starts a stopped room again, its files as they were, with argv
	// running in it as Start runs it; a provider whose rooms keep their
	// process across a stop ignores argv. One that runs is not an error, one
	// gone is ErrNotFound, and one the provider has no room for now is
	// ErrFull.
	Resume(ctx context.Context, room string, argv []string) error
	// Exited is how the room's command ended, if the provider can tell it
	// has: nil while it runs, and from a provider that cannot tell. A room
	// stopped by Stop reads as exited, so it is asked only of a room just
	// started or resumed.
	Exited(ctx context.Context, room string) (*Exit, error)
}

// Exit is how a room's command ended.
type Exit struct {
	// Code is its exit code, unless NoCode: the provider no longer knew it.
	// OutOfMemory says it was killed for using more memory than the room
	// has.
	Code        int
	NoCode      bool
	OutOfMemory bool
	// Output is its last lines, as the provider read them. It may hold
	// what the command printed of its environment, so it is told only once
	// the room's secrets are blanked from it.
	Output string
}

// ExitError is a room whose command exited before it answered: waiting
// longer would not help, so it is said at once. The room is deleted.
type ExitError struct {
	Exit
}

// Error says how the command ended, never what it printed: an error reaches
// whoever its caller tells, a run's guests among them.
func (e *ExitError) Error() string {
	var b strings.Builder
	b.WriteString(ErrExited.Error())
	if e.OutOfMemory {
		b.WriteString(", out of memory")
	}
	if !e.NoCode {
		fmt.Fprintf(&b, " (exit code %d)", e.Code)
	}
	return b.String()
}

// Detail is Error and the command's last output, its secrets blanked, for
// the team that set the command up: discovery tells it, and stores it as
// the server's last error, which any member of the team reads.
func (e *ExitError) Detail() string {
	if e.Output == "" {
		return e.Error()
	}
	return e.Error() + ". Its last output:\n" + e.Output
}

func (e *ExitError) Is(target error) bool { return target == ErrExited }

var (
	// ErrNotFound is a room the provider no longer has.
	ErrNotFound = errors.New("the sandbox has no such room")
	// ErrRefused is a spec the provider cannot honour.
	ErrRefused = errors.New("the sandbox provider cannot make that room")
	// ErrNoProvider is a team that has chosen no sandbox: nothing can be run
	// for it until it chooses one in Settings.
	ErrNoProvider = errors.New("the team has no sandbox: choose one in Settings to run command MCP servers")
	// ErrNotReady is a room that was made and did not answer in time. The
	// room is deleted, and the next call starts another.
	ErrNotReady = errors.New("the sandbox room did not start in time")
	// ErrExited is a room whose command exited as it started; an ExitError
	// says how.
	ErrExited = errors.New("the command in the sandbox room exited as it started")
	// ErrReplaced is a workspace room that could not be used as it was (it
	// was lost, did not come back from a stop, or was made at another size)
	// and was replaced by a fresh one, without its files. The call that found
	// it did not run, so the model hears its earlier files are gone; the next
	// call uses the fresh room.
	ErrReplaced = errors.New("the workspace could not be brought back as it was, so a fresh one was " +
		"started; what was in it before is not there. Nothing ran: call again")
	// ErrFull is a room the provider has no room for now: every share of its
	// memory or disk is in use. A later call may find one.
	ErrFull = errors.New("the team's sandbox is full: every room's share is in use. Nothing ran; " +
		"try again once another conversation's workspace is idle")
	// ErrNoRoom is an owner with no room running now: none was made, and
	// none is started to find a file, as a fresh room holds none of the old
	// one's.
	ErrNoRoom = errors.New("no room is running for it")
	// ErrPreparing is a room that cannot be made yet, because what it starts
	// from is still being built: an E2B team's template, the first time and
	// after an upgrade. Nothing was made; a later call can be.
	ErrPreparing = errors.New("the team's sandbox is still being prepared, which takes a few minutes " +
		"the first time, after an upgrade and after its size changes. Nothing ran. Tell the person it " +
		"is being prepared and will be ready in a few minutes, rather than calling again now")
	// ErrUnavailable is a provider that did not answer: unreachable, or a
	// gateway in front of it saying it is down, as during its deploy.
	// Nothing was made; a later call may be.
	ErrUnavailable = errors.New("the team's sandbox provider did not answer. Nothing ran; try again in a few minutes")
)

// Waitable is a refusal that waiting can end: the provider has no room now,
// is still preparing what rooms start from, or did not answer. Nothing ran
// for it, so the same call can be made again once there is room. A room that
// was made and did not start (ErrNotReady) is not, whatever it wraps: it is
// deleted, and the next call starts another at once.
func Waitable(err error) bool {
	if errors.Is(err, ErrNotReady) {
		return false
	}
	return errors.Is(err, ErrFull) || errors.Is(err, ErrPreparing) || errors.Is(err, ErrUnavailable)
}

// Unanswered is a request to a provider that got no answer, as
// ErrUnavailable: it could not connect, timed out, or the connection closed
// before an answer. One whose context ended is the caller giving up, and any
// other failure (a certificate it refused, an address it cannot parse) is a
// setting to fix, which waiting would only hide; both stay as they are.
func Unanswered(ctx context.Context, err error) error {
	if ctx.Err() != nil || !noAnswer(err) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

func noAnswer(err error) bool {
	if dns, ok := errors.AsType[*net.DNSError](err); ok && dns.IsNotFound {
		return false // a host that does not exist is configured wrong, not down
	}
	var op *net.OpError
	var ne net.Error
	return errors.As(err, &op) || (errors.As(err, &ne) && ne.Timeout()) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// Down is a status a gateway in front of a provider answers with when the
// provider is not there behind it.
func Down(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable ||
		status == http.StatusGatewayTimeout
}

// A Build is one build of an E2B team's room template, as E2B names it.
type Build struct {
	TemplateID string `json:"templateID"`
	BuildID    string `json:"buildID"`
}

// BuildState is where a template's build is.
type BuildState string

const (
	BuildRunning BuildState = "building"
	BuildReady   BuildState = "ready"
	BuildFailed  BuildState = "failed"
)
