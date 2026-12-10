// Package sandboxtest is a sandbox provider for tests: Rooms whose rooms are
// real HTTP servers. Each answers /healthz and /mcp as the shim in apps/sandbox
// does, and demands the bearer token it was created with, so a test of the
// code that makes rooms drives real requests rather than a stub. Only tests
// import it.
//
// The apps share no code, so this is a small fake of the shim, not the shim:
// it is as faithful as the contract the brain relies on, which is the three
// things above.
package sandboxtest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
)

// ProviderHeader is the header every room's endpoint carries, as a real
// provider's carries its own token.
const ProviderHeader = "X-Sandboxtest-Provider"

// Ask is how a Stop or a Delete was asked: whether the context it came on
// was already done, and how long it had left.
type Ask struct {
	Op, ID string
	// Done is the context's error when the call came, nil while it was live.
	Done error
	// Left is the time to the context's deadline; zero with none.
	Left time.Duration
}

// ask records an op on a room with its context's state as the call came.
func ask(ctx context.Context, op, id string) Ask {
	a := Ask{Op: op, ID: id, Done: ctx.Err()}
	if d, ok := ctx.Deadline(); ok {
		a.Left = time.Until(d)
	}
	return a
}

// Rooms is a provider whose rooms are httptest servers.
type Rooms struct {
	// TokenEnv is the variable a room reads its bearer token from.
	TokenEnv string

	mu      sync.Mutex
	rooms   map[string]*room
	seq     int
	created []sandbox.Spec
	deleted []string
	starts  [][]string
	stops   []string
	resumes []string
	asked   []Ask

	// CreateErr, StartErr, DeleteErr, StopErr and ResumeErr fail those calls.
	CreateErr, StartErr, DeleteErr, StopErr, ResumeErr error
	// NeverHealthy makes rooms that are started and never answer /healthz.
	NeverHealthy bool
	// Contract is the room contract version /healthz says, as the sandbox's
	// shim and workspace say it; empty says nothing, as an image from before
	// the header does. Set it before the first call, or with SetContract.
	Contract string
	// Exit makes rooms whose command exits as it starts or resumes, so:
	// they never answer, and Exited says how they ended.
	Exit *sandbox.Exit
	// ExitedErr fails Exited.
	ExitedErr error
	// exitedAsks counts the calls of Exited.
	exitedAsks int
	// CreateDelay holds Create, so concurrent callers overlap.
	CreateDelay time.Duration

	t *testing.T
}

type room struct {
	id      string
	token   string
	argv    []string
	started bool
	stopped bool          // a stopped room answers nothing until it is resumed
	exit    *sandbox.Exit // how its command ended, when it has
	srv     *httptest.Server
	rooms   *Rooms
}

var _ sandbox.Rooms = (*Rooms)(nil)

// New is a provider. Its rooms stop with the test.
func New(t *testing.T, tokenEnv string) *Rooms {
	t.Helper()
	r := &Rooms{TokenEnv: tokenEnv, rooms: map[string]*room{}, t: t}
	t.Cleanup(func() {
		for _, id := range r.IDs() {
			r.Lose(id)
		}
	})
	return r
}

func (r *Rooms) Create(ctx context.Context, s sandbox.Spec) (string, error) {
	if r.CreateDelay > 0 {
		select {
		case <-time.After(r.CreateDelay):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.CreateErr != nil {
		return "", r.CreateErr
	}
	r.seq++
	rm := &room{id: fmt.Sprintf("room-%d", r.seq), token: s.Env[r.TokenEnv], rooms: r}
	rm.srv = httptest.NewServer(rm)
	r.rooms[rm.id] = rm
	r.created = append(r.created, s)
	return rm.id, nil
}

func (r *Rooms) Start(_ context.Context, id string, argv []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.StartErr != nil {
		return r.StartErr
	}
	rm, ok := r.rooms[id]
	if !ok {
		return sandbox.ErrNotFound
	}
	rm.started, rm.argv, rm.exit = true, argv, r.Exit
	r.starts = append(r.starts, argv)
	return nil
}

// Exited is how the room's command ended, if it has.
func (r *Rooms) Exited(_ context.Context, id string) (*sandbox.Exit, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.exitedAsks++
	if r.ExitedErr != nil {
		return nil, r.ExitedErr
	}
	rm, ok := r.rooms[id]
	if !ok {
		return nil, sandbox.ErrNotFound
	}
	return rm.exit, nil
}

// ExitedAsks is how many times Exited was called.
func (r *Rooms) ExitedAsks() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.exitedAsks
}

func (r *Rooms) URL(_ context.Context, id string, _ int) (sandbox.Endpoint, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rm, ok := r.rooms[id]
	if !ok {
		return sandbox.Endpoint{}, sandbox.ErrNotFound
	}
	return sandbox.Endpoint{URL: rm.srv.URL, Header: http.Header{ProviderHeader: {"1"}}}, nil
}

func (r *Rooms) Delete(ctx context.Context, id string) error {
	r.mu.Lock()
	r.asked = append(r.asked, ask(ctx, "delete", id))
	if r.DeleteErr != nil {
		err := r.DeleteErr
		r.mu.Unlock()
		return err
	}
	rm, ok := r.rooms[id]
	if ok {
		delete(r.rooms, id)
		r.deleted = append(r.deleted, id)
	}
	r.mu.Unlock()

	// Closed with the lock released: Close waits for requests in flight, and
	// a request takes the lock.
	if ok {
		rm.srv.Close()
	}
	return nil
}

// Stop stops the room: it answers nothing until it is resumed.
func (r *Rooms) Stop(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, ask(ctx, "stop", id))
	if r.StopErr != nil {
		return r.StopErr
	}
	rm, ok := r.rooms[id]
	if !ok {
		return sandbox.ErrNotFound
	}
	rm.stopped = true
	r.stops = append(r.stops, id)
	return nil
}

// Resume starts a stopped room again, as its provider would, with the
// command it had: argv is recorded but not needed.
func (r *Rooms) Resume(_ context.Context, id string, _ []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ResumeErr != nil {
		return r.ResumeErr
	}
	rm, ok := r.rooms[id]
	if !ok {
		return sandbox.ErrNotFound
	}
	rm.stopped, rm.exit = false, r.Exit
	r.resumes = append(r.resumes, id)
	return nil
}

// Stops and Resumes are the ids of every room stopped and resumed, in order.
func (r *Rooms) Stops() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.stops...)
}

// Asked is every Stop and Delete, in order, with its context's state.
func (r *Rooms) Asked() []Ask {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Ask(nil), r.asked...)
}

func (r *Rooms) Resumes() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.resumes...)
}

// IsStopped is whether a room is stopped.
func (r *Rooms) IsStopped(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	rm, ok := r.rooms[id]
	return ok && rm.stopped
}

// SetContract changes what every room's /healthz says from now on, as an
// image rebuilt under the same rooms would: for a test that calls already.
func (r *Rooms) SetContract(v string) {
	r.mu.Lock()
	r.Contract = v
	r.mu.Unlock()
}

// ServeHTTP is the room: what the shim answers.
func (rm *room) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	rm.rooms.mu.Lock()
	up := rm.started && !rm.rooms.NeverHealthy && rm.exit == nil
	token, stopped, contract := rm.token, rm.stopped, rm.rooms.Contract
	rm.rooms.mu.Unlock()
	if stopped {
		http.Error(w, "the room is stopped", http.StatusBadGateway)
		return
	}

	switch req.URL.Path {
	case "/healthz":
		if contract != "" {
			w.Header().Set(sandbox.RoomContractHeader, contract)
		}
		if !up {
			http.Error(w, "starting", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	case "/mcp":
		if req.Header.Get("Authorization") != "Bearer "+token || token == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	default:
		http.NotFound(w, req)
	}
}

// Live is how many rooms exist.
func (r *Rooms) Live() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.rooms)
}

// Created is every spec a room was made with, in order.
func (r *Rooms) Created() []sandbox.Spec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]sandbox.Spec(nil), r.created...)
}

// Starts is the argv of every command started, in order.
func (r *Rooms) Starts() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]string(nil), r.starts...)
}

// Deleted is the id of every room deleted, in order.
func (r *Rooms) Deleted() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.deleted...)
}

// Has is whether a room exists.
func (r *Rooms) Has(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.rooms[id]
	return ok
}

// Lose removes a room as a provider loses one: without a Delete from the brain.
func (r *Rooms) Lose(id string) {
	r.mu.Lock()
	rm, ok := r.rooms[id]
	delete(r.rooms, id)
	r.mu.Unlock()
	if ok {
		rm.srv.Close()
	}
}

// Break makes a room's command exit, as a crashed server does: the room is
// there and does not answer.
func (r *Rooms) Break(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rm, ok := r.rooms[id]; ok {
		rm.started = false
	}
}

// IDs are the ids of the rooms that exist, oldest first is not promised.
func (r *Rooms) IDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.rooms))
	for id := range r.rooms {
		out = append(out, id)
	}
	return out
}
