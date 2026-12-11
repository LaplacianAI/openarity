package rooms

import (
	"context"
	"errors"
	"testing"
	"time"
)

// age makes the room's network look made d ago.
func (f *fakeEngine) age(id string, d time.Duration) {
	f.setCreated(id, time.Now().Add(-d))
}

// setCreated sets when the daemon says the room's network was made; the
// zero time is a daemon that does not say.
func (f *fakeEngine) setCreated(id string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.networks[networkName(id)].Created = at
}

// lose removes the room's container behind sandboxd's back, as a prune of
// stopped containers did on staging on 11 Dec 2026.
func (f *fakeEngine) lose(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.containers, containerName(id))
	delete(f.stopped, containerName(id))
}

func (f *fakeEngine) hasNetwork(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.networks[networkName(id)]
	return ok
}

// oneWorkspace is a service whose budget holds exactly one workspace.
func oneWorkspace() (*Service, *fakeEngine) {
	l := DefaultLimits()
	l.MemoryBudget = l.WorkspaceMemory
	s, e, _ := service(l)
	return s, e
}

// A room whose container is gone, past the grace, holds no share: this is
// what filled staging's budget with eleven rooms that could never run.
func TestARoomWithNoContainerPastTheGraceHoldsNoMemory(t *testing.T) {
	t.Parallel()
	s, e, id := workspace(t)
	if err := s.Stop(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	e.lose(id)
	e.age(id, createGrace+time.Minute)
	if _, err := s.Create(t.Context(), Spec{Image: "x", Workspace: true}); err != nil {
		t.Fatalf("a room with no container still held the budget: %v", err)
	}
}

// Within the grace, a room never started still holds its share, as before.
func TestARoomWithNoContainerWithinTheGraceHoldsItsMemory(t *testing.T) {
	t.Parallel()
	s, e := oneWorkspace()
	id, err := s.Create(t.Context(), Spec{Image: "x", Workspace: true})
	if err != nil {
		t.Fatal(err)
	}
	e.age(id, createGrace-time.Minute)
	if _, err := s.Create(t.Context(), Spec{Image: "x", Workspace: true}); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
}

// startBlocked starts id in the background with its pull held, and returns
// once the pull has begun, with a func that lets the pull finish and waits
// for Start to return.
func startBlocked(t *testing.T, s *Service, e *fakeEngine, id string) func() error {
	t.Helper()
	release := make(chan struct{})
	e.mu.Lock()
	e.pullWait = release
	e.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- s.Start(t.Context(), id, []string{"sandbox", "workspace"}) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		e.mu.Lock()
		n := len(e.pulled)
		e.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the start never began its pull")
		}
		time.Sleep(time.Millisecond)
	}
	return func() error {
		close(release)
		return <-done
	}
}

// A Start pulling its image holds the room's share however long the pull
// runs: a 4 GB pull can outlast the grace.
func TestAStartUnderWayHoldsItsMemoryPastTheGrace(t *testing.T) {
	t.Parallel()
	s, e := oneWorkspace()
	e.absent = map[string]bool{"x": true}
	id, err := s.Create(t.Context(), Spec{Image: "x", Workspace: true})
	if err != nil {
		t.Fatal(err)
	}
	finish := startBlocked(t, s, e, id)
	e.age(id, createGrace+time.Minute)
	if _, err := s.Create(t.Context(), Spec{Image: "x", Workspace: true}); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second workspace during the first one's pull: %v, want ErrBusy", err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	if s.isStarting(id) {
		t.Fatal("the start's mark outlived it")
	}
}

// Watch's tick is what reaps: nothing else calls it.
func TestATickDeletesAnOldRoomWithNoContainerAndItsWorkspace(t *testing.T) {
	t.Parallel()
	s, e, id := workspace(t)
	if err := s.Stop(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	e.lose(id)
	e.age(id, reapAfter+time.Minute)
	s.tick(t.Context())
	if e.hasNetwork(id) {
		t.Fatal("the room's network is still there")
	}
	if _, ok := e.volumes[volumeName(id)]; ok {
		t.Fatal("the room's workspace is still there")
	}
}

// What the reap must leave: a running room, a stopped one, one being started
// and one too young, all old enough otherwise.
func TestReapKeepsEveryRoomThatCanStillRun(t *testing.T) {
	t.Parallel()
	l := DefaultLimits()
	l.MemoryBudget = 10 * l.WorkspaceMemory
	s, e, _ := service(l)
	make1 := func() string {
		id, err := s.Create(t.Context(), Spec{Image: "x", Workspace: true})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	running := make1()
	if err := s.Start(t.Context(), running, []string{"sandbox", "workspace"}); err != nil {
		t.Fatal(err)
	}
	stopped := make1()
	if err := s.Start(t.Context(), stopped, []string{"sandbox", "workspace"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Stop(t.Context(), stopped); err != nil {
		t.Fatal(err)
	}
	young := make1()
	e.absent = map[string]bool{"x": true}
	starting := make1()
	finish := startBlocked(t, s, e, starting)

	for _, id := range []string{running, stopped, starting} {
		e.age(id, reapAfter+time.Minute)
	}
	e.age(young, reapAfter-time.Minute)
	s.reap(t.Context())
	for name, id := range map[string]string{"running": running, "stopped": stopped, "young": young, "starting": starting} {
		if !e.hasNetwork(id) {
			t.Errorf("the %s room was reaped", name)
		}
	}
	if err := finish(); err != nil {
		t.Fatalf("the start the reap left: %v", err)
	}
}

// A Start that comes after its room was reaped finds no room, rather than
// making a container on a network that is gone.
func TestAStartAfterTheReapFindsNoRoom(t *testing.T) {
	t.Parallel()
	s, e := oneWorkspace()
	id, err := s.Create(t.Context(), Spec{Image: "x", Workspace: true})
	if err != nil {
		t.Fatal(err)
	}
	e.age(id, reapAfter+time.Minute)
	s.reap(t.Context())
	if err := s.Start(t.Context(), id, []string{"sandbox", "workspace"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// A daemon that reports no creation time gives no age: the room counts, and
// the reap leaves it, rather than reading it as made in year one.
func TestARoomWithNoCreationTimeCountsAndIsNotReaped(t *testing.T) {
	t.Parallel()
	s, e := oneWorkspace()
	id, err := s.Create(t.Context(), Spec{Image: "x", Workspace: true})
	if err != nil {
		t.Fatal(err)
	}
	e.setCreated(id, time.Time{})
	if _, err := s.Create(t.Context(), Spec{Image: "x", Workspace: true}); !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	s.reap(t.Context())
	if !e.hasNetwork(id) {
		t.Fatal("a room of unknown age was reaped")
	}
}

// A daemon that fails to list or to inspect deletes nothing.
func TestReapDeletesNothingWhenTheDaemonFails(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(*fakeEngine){
		"list":    func(e *fakeEngine) { e.listErr = errors.New("daemon down") },
		"inspect": func(e *fakeEngine) { e.runningErr = errors.New("daemon down") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, e := oneWorkspace()
			id, err := s.Create(t.Context(), Spec{Image: "x", Workspace: true})
			if err != nil {
				t.Fatal(err)
			}
			e.age(id, reapAfter+time.Minute)
			e.mu.Lock()
			set(e)
			e.mu.Unlock()
			s.reap(t.Context())
			if !e.hasNetwork(id) {
				t.Fatalf("a failing %s still reaped the room", name)
			}
		})
	}
}

// A reap whose context ends while it deletes one room deletes no other: the
// first teardown cancels the context, and the second room stays.
func TestReapStopsBetweenRoomsWhenItsContextEnds(t *testing.T) {
	t.Parallel()
	l := DefaultLimits()
	l.MemoryBudget = 2 * l.WorkspaceMemory
	s, e, _ := service(l)
	var ids []string
	for range 2 {
		id, err := s.Create(t.Context(), Spec{Image: "x", Workspace: true})
		if err != nil {
			t.Fatal(err)
		}
		e.age(id, reapAfter+time.Minute)
		ids = append(ids, id)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.mu.Lock()
	e.hookOn, e.onFirstRemove = "container", cancel
	e.mu.Unlock()
	s.reap(ctx)
	left := 0
	for _, id := range ids {
		if e.hasNetwork(id) {
			left++
		}
	}
	if left != 1 {
		t.Fatalf("%d of 2 rooms left, want 1: the reap went on after its context ended", left)
	}
}

// Two Starts of one room overlap: the first to return leaves it marked.
func TestOverlappingStartsKeepTheRoomMarkedUntilBothEnd(t *testing.T) {
	t.Parallel()
	s, _ := oneWorkspace()
	first, second := s.markStarting("r"), s.markStarting("r")
	first()
	if !s.isStarting("r") {
		t.Fatal("one Start's return unmarked the other")
	}
	second()
	if s.isStarting("r") {
		t.Fatal("still marked after both returned")
	}
}
