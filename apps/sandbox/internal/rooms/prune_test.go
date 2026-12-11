package rooms

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/sandbox/internal/docker"
)

// held is what the fake daemon holds: every tag and digest of every image.
func held(e *fakeEngine) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, img := range e.images {
		out = append(out, img.Tags...)
		out = append(out, img.Digests...)
	}
	slices.Sort(out)
	return out
}

func removed(e *fakeEngine) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := slices.Clone(e.removedImages)
	slices.Sort(out)
	return out
}

// tagged are images of 4 GiB, each with one tag and the ID "id-<tag>".
func tagged(refs ...string) []docker.Image {
	out := make([]docker.Image, 0, len(refs))
	for _, r := range refs {
		out = append(out, docker.Image{ID: "id-" + r, Tags: []string{r}, Size: 4 << 30})
	}
	return out
}

// pruneAsked reports whether a prune was asked for, and takes the request.
func pruneAsked(s *Service) bool {
	select {
	case <-s.pruneWanted:
		return true
	default:
		return false
	}
}

func mustCreate(t *testing.T, s *Service, sp Spec) string {
	t.Helper()
	id, err := s.Create(t.Context(), sp)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAPullAsksForAPruneThatRemovesAnOlderRoomImage(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = tagged("room:old")
	e.absent = map[string]bool{"room:new": true}
	id := mustCreate(t, s, Spec{Image: "room:new"})
	if err := s.Start(t.Context(), id, []string{"shim"}); err != nil {
		t.Fatal(err)
	}
	if !pruneAsked(s) {
		t.Fatal("a successful pull asked for no prune")
	}
	s.pruneImages(t.Context())
	if got := held(e); !slices.Equal(got, []string{"room:new"}) {
		t.Fatalf("held %v, want only the image the room names", got)
	}
}

func TestAFailedPullAsksForNoPrune(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.absent = map[string]bool{"room:new": true}
	e.pullErr = errors.New("registry down")
	id := mustCreate(t, s, Spec{Image: "room:new"})
	if err := s.Start(t.Context(), id, []string{"shim"}); err == nil {
		t.Fatal("a start whose pull failed succeeded")
	}
	if pruneAsked(s) {
		t.Fatal("a failed pull asked for a prune")
	}
}

func TestAnImageAlreadyHeldAsksForNoPrune(t *testing.T) {
	t.Parallel()
	s, _, _ := service(DefaultLimits())
	id := mustCreate(t, s, Spec{Image: "room:1"})
	if err := s.Start(t.Context(), id, []string{"shim"}); err != nil {
		t.Fatal(err)
	}
	if pruneAsked(s) {
		t.Fatal("a start that pulled nothing asked for a prune")
	}
}

func TestWarmAsksForAPruneOnceItIsDone(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = tagged("room:old", "room:warm")
	s.warm = []string{"room:warm"}
	s.Warm(t.Context())
	if !pruneAsked(s) {
		t.Fatal("Warm asked for no prune")
	}
	s.pruneImages(t.Context())
	if got := held(e); !slices.Equal(got, []string{"room:warm"}) {
		t.Fatalf("held %v after Warm's prune", got)
	}
}

// Many asks while a prune waits are one prune, and Prunes stops with its
// context.
func TestPrunesRunsOnePruneForAsksThatWaitAndEndsWithItsContext(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = tagged("room:old")
	e.listed = make(chan struct{}, 10)
	for range 3 {
		s.wantPrune()
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { s.Prunes(ctx); close(done) }()
	select {
	case <-e.listed:
	case <-time.After(5 * time.Second):
		t.Fatal("no prune ran")
	}
	// The prune must end before the context does: one that sees it ended
	// stops before it removes anything.
	for deadline := time.Now().Add(5 * time.Second); len(removed(e)) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the prune removed nothing")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Prunes did not end with its context")
	}
	if n := len(e.listed); n != 0 {
		t.Fatalf("%d more prunes ran for asks that waited together", n)
	}
	if got := held(e); len(got) != 0 {
		t.Fatalf("held %v", got)
	}
}

func TestAPruneOnAnEndedContextDoesNothing(t *testing.T) {
	t.Parallel()
	var log lockedLog
	s, e, _ := service(DefaultLimits())
	s.logger = slog.New(slog.NewTextHandler(&log, nil))
	e.images = tagged("room:old")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.pruneImages(ctx)
	if e.calls != 0 || log.String() != "" {
		t.Fatalf("an ended prune made %d calls and logged:\n%s", e.calls, log.String())
	}
}

// Every rule that keeps an image, each with an image only it keeps, beside
// ones that nothing keeps.
func TestAPruneKeepsWhatAnyRoomWarmListOrPullNeeds(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = tagged("room:stopped", "room:made", "room:warm", "room:pulling", "room:recent", "room:stale", "room:old")
	s.warm = []string{"room:warm"}
	stopped := mustCreate(t, s, Spec{Image: "room:stopped"})
	if err := s.Start(t.Context(), stopped, []string{"shim"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Stop(t.Context(), stopped); err != nil {
		t.Fatal(err)
	}
	// its start marked the image used: only its spec is to keep it here
	delete(s.lastUsed, "room:stopped")
	mustCreate(t, s, Spec{Image: "room:made"})
	// A pull that has just finished, its waiters not yet told.
	s.pulls["room:pulling"] = &pull{done: make(chan struct{})}
	s.lastUsed["room:recent"] = time.Now().Add(-keepUsed + time.Minute)
	s.lastUsed["room:stale"] = time.Now().Add(-keepUsed - time.Minute)

	s.pruneImages(t.Context())
	if got := removed(e); !slices.Equal(got, []string{"room:old", "room:stale"}) {
		t.Fatalf("removed %v, want room:old and room:stale", got)
	}
	if _, ok := s.lastUsed["room:stale"]; ok {
		t.Error("a use past keepUsed is still remembered")
	}
}

// A room names its image as it was asked for; the daemon may hold it under
// another name, so what a room needs is matched by the image's ID.
func TestAPruneKeepsAnImageARoomNamesByAnotherReference(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = []docker.Image{{ID: "id-1", Tags: []string{"room:1", "room:also"}, Digests: []string{"room@sha256:aa"}}}
	mustCreate(t, s, Spec{Image: "room@sha256:aa"})
	s.pruneImages(t.Context())
	if got := removed(e); len(got) != 0 {
		t.Fatalf("removed %v, an image a room names", got)
	}
}

func TestAPruneNeverTouchesAnImageOutsideTheAllowedRepositories(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = tagged("openarity-sandboxd:latest", "room-evil:1", "roomx:1", "room:old")
	s.pruneImages(t.Context())
	if got := removed(e); !slices.Equal(got, []string{"room:old"}) {
		t.Fatalf("removed %v", got)
	}
	want := []string{"openarity-sandboxd:latest", "room-evil:1", "roomx:1"}
	if got := held(e); !slices.Equal(got, want) {
		t.Fatalf("held %v, want %v", got, want)
	}
}

func TestPrunableTakesADigestOnlyWhenNothingOfTheImageIsForeign(t *testing.T) {
	t.Parallel()
	allowed := []string{"room"}
	for _, tc := range []struct {
		name   string
		img    docker.Image
		needed bool
		want   []string
	}{
		{"an allowed tag", docker.Image{ID: "a", Tags: []string{"room:1"}}, false, []string{"room:1"}},
		{"needed", docker.Image{ID: "a", Tags: []string{"room:1"}}, true, nil},
		{"two allowed tags", docker.Image{ID: "a", Tags: []string{"room:1", "room:2"}}, false, []string{"room:1", "room:2"}},
		// the other tag keeps the image; its digest is not touched, since
		// the daemon deletes the whole image by a digest
		{"an allowed and another tag, and a digest", docker.Image{ID: "a", Tags: []string{"room:1", "mine:1"}, Digests: []string{"room@sha256:aa"}}, false, []string{"room:1"}},
		{"another tag and an allowed digest", docker.Image{ID: "a", Tags: []string{"mine:1"}, Digests: []string{"room@sha256:aa"}}, false, nil},
		{"an allowed tag and digest: both, the tag first", docker.Image{ID: "a", Tags: []string{"room:1"}, Digests: []string{"room@sha256:aa"}}, false, []string{"room:1", "room@sha256:aa"}},
		{"an allowed tag and a foreign digest", docker.Image{ID: "a", Tags: []string{"room:1"}, Digests: []string{"other@sha256:aa"}}, false, []string{"room:1"}},
		{"no tag, an allowed digest", docker.Image{ID: "a", Digests: []string{"room@sha256:aa"}}, false, []string{"room@sha256:aa"}},
		{"no tag, an allowed and a foreign digest", docker.Image{ID: "a", Digests: []string{"room@sha256:aa", "other@sha256:aa"}}, false, nil},
		{"needed, with an allowed digest", docker.Image{ID: "a", Tags: []string{"room:1"}, Digests: []string{"room@sha256:aa"}}, true, nil},
		{"no tag, no digest", docker.Image{ID: "a"}, false, nil},
		{"outside", docker.Image{ID: "a", Tags: []string{"roomx:1", "room-evil:1"}}, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, r := range prunable([]docker.Image{tc.img}, map[string]bool{"a": tc.needed}, allowed) {
				got = append(got, r.ref)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("prunable = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAnImageAContainerWasMadeFromIsSkippedAndTheRestStillGo(t *testing.T) {
	t.Parallel()
	var log lockedLog
	s, e, _ := service(DefaultLimits())
	s.logger = slog.New(slog.NewTextHandler(&log, nil))
	e.images = tagged("room:a", "room:b", "room:c")
	e.inUse = map[string]bool{"room:a": true}
	s.pruneImages(t.Context())
	if got := removed(e); !slices.Equal(got, []string{"room:b", "room:c"}) {
		t.Fatalf("removed %v", got)
	}
	if strings.Contains(log.String(), "failed") {
		t.Fatalf("an image in use was logged as a failure:\n%s", log.String())
	}
}

func TestAPruneRemovesNothingWhenWhatIsNeededCannotBeTold(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		spoil func(*fakeEngine)
		level string
	}{
		{"images not listed", func(e *fakeEngine) { e.imagesErr = errors.New("daemon down") }, "WARN"},
		{"rooms not listed", func(e *fakeEngine) { e.listErr = errors.New("daemon down") }, "WARN"},
		{"an image not looked up", func(e *fakeEngine) { e.imageIDErr = errors.New("daemon down") }, "WARN"},
		{"a spec unreadable", func(e *fakeEngine) {
			e.networks["oa-sb-bad"] = &docker.Network{Name: "oa-sb-bad", Labels: map[string]string{roomLabel: "bad", specLabel: "{"}}
		}, "ERROR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var log lockedLog
			s, e, _ := service(DefaultLimits())
			s.logger = slog.New(slog.NewTextHandler(&log, nil))
			e.images = tagged("room:old")
			// a room, so its image is looked up
			mustCreate(t, s, Spec{Image: "room:old"})
			e.images = append(e.images, tagged("room:older")...)
			tc.spoil(e)
			s.pruneImages(t.Context())
			if got := removed(e); len(got) != 0 {
				t.Fatalf("removed %v", got)
			}
			if !strings.Contains(log.String(), "level="+tc.level) || !strings.Contains(log.String(), "not pruned") {
				t.Fatalf("want a %s saying so:\n%s", tc.level, log.String())
			}
		})
	}
}

// The race a prune leaves: a room made after it read what is needed, whose
// start found the image just before the prune removed it.
func TestAStartWhoseImageAPruneRemovedPullsItAgainAndCreatesOnceMore(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	id := mustCreate(t, s, Spec{Image: "room:1"})
	e.createErrs = []error{&docker.Error{Status: 404, Message: "No such image: room:1"}}
	if err := s.Start(t.Context(), id, []string{"shim"}); err != nil {
		t.Fatal(err)
	}
	if e.creates != 2 || !slices.Equal(e.pulled, []string{"room:1"}) {
		t.Fatalf("%d creates, pulled %v; want 2 and room:1 once", e.creates, e.pulled)
	}
}

func TestAStartRetriesItsCreateOnceAndOnlyForAMissingImage(t *testing.T) {
	t.Parallel()
	gone := &docker.Error{Status: 404, Message: "No such image"}
	for _, tc := range []struct {
		name    string
		errs    []error
		creates int
		pulls   int
	}{
		{"missing twice", []error{gone, gone}, 2, 1},
		{"another failure", []error{errors.New("daemon down")}, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, e, _ := service(DefaultLimits())
			id := mustCreate(t, s, Spec{Image: "x", Network: NetworkPublic, Workspace: true})
			e.createErrs = tc.errs
			if err := s.Start(t.Context(), id, []string{"sandbox", "workspace"}); err == nil {
				t.Fatal("the start succeeded")
			}
			if e.creates != tc.creates || len(e.pulled) != tc.pulls {
				t.Fatalf("%d creates, pulled %v; want %d and %d pulls", e.creates, e.pulled, tc.creates, tc.pulls)
			}
			if _, ok := e.volumes[volumeName(id)]; ok {
				t.Fatal("the failed start left its volume")
			}
		})
	}
}

// The brain asks for a commit's standard and lite images alike: a room's
// pull must not let the next prune take the other, still to be wanted, once
// its own room is gone.
func TestAnImageThisProcessUsedIsKeptAfterItsRoomIsGone(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.absent = map[string]bool{"room:lite": true}
	id := mustCreate(t, s, Spec{Image: "room:lite"})
	if err := s.Start(t.Context(), id, []string{"shim"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	e.images = append(e.images, tagged("room:old")...)
	s.pruneImages(t.Context())
	if got := held(e); !slices.Equal(got, []string{"room:lite"}) {
		t.Fatalf("held %v, want the image pulled minutes ago", got)
	}
}

func TestAFailedRemovalIsLoggedAndOneGoneMeanwhileIsNot(t *testing.T) {
	t.Parallel()
	var log lockedLog
	s, e, _ := service(DefaultLimits())
	s.logger = slog.New(slog.NewTextHandler(&log, nil))
	e.images = tagged("room:a", "room:b", "room:c")
	e.removeErrs = map[string]error{
		"room:a": &docker.Error{Status: 500, Message: "boom"},
		"room:b": &docker.Error{Status: 404, Message: "No such image"},
	}
	s.pruneImages(t.Context())
	if got := removed(e); !slices.Equal(got, []string{"room:c"}) {
		t.Fatalf("removed %v: a failure stopped the rest", got)
	}
	out := log.String()
	if strings.Count(out, "removing a room image failed") != 1 || !strings.Contains(out, "room:a") || strings.Contains(out, "image=room:b") {
		t.Fatalf("want one failure, room:a's, and nothing of room:b:\n%s", out)
	}
}

func TestAPruneWhoseContextEndsStopsBetweenRemovalsSaying(t *testing.T) {
	t.Parallel()
	var log lockedLog
	s, e, _ := service(DefaultLimits())
	s.logger = slog.New(slog.NewTextHandler(&log, nil))
	e.images = tagged("room:a", "room:b", "room:c")
	ctx, cancel := context.WithCancel(t.Context())
	e.onRemoveImage = cancel
	s.pruneImages(ctx)
	if got := removed(e); len(got) != 1 {
		t.Fatalf("removed %v, want the one under way when the context ended", got)
	}
	if strings.Contains(log.String(), "level=WARN") {
		t.Fatalf("an ended prune warned:\n%s", log.String())
	}
}

// An ask while a prune runs is one more prune after it, and no more.
func TestAnAskWhileAPruneRunsIsOnePruneAfterIt(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	gate := make(chan struct{})
	e.listGate = gate
	e.listed = make(chan struct{}, 10)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go s.Prunes(ctx)
	s.wantPrune()
	// the first prune is under way once it has taken the ask
	for deadline := time.Now().Add(5 * time.Second); len(s.pruneWanted) != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no prune took the ask")
		}
	}
	s.wantPrune()
	s.wantPrune()
	close(gate)
	for i := range 2 {
		select {
		case <-e.listed:
		case <-time.After(5 * time.Second):
			t.Fatalf("prune %d did not run", i+1)
		}
	}
	if len(s.pruneWanted) != 0 {
		t.Fatal("a third prune is waiting")
	}
	select {
	case <-e.listed:
		t.Fatal("a third prune ran")
	case <-time.After(50 * time.Millisecond):
	}
}

// After a restart nothing remembers what was used, so a sibling image only
// a use kept is removed by the first prune; the next room start that needs
// it pulls it again.
func TestAfterARestartOnlyWhatIsNamedIsKept(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = tagged("room:sha-x", "room:sha-x-standard")
	s.warm = []string{"room:sha-x"}
	s.pruneImages(t.Context())
	if got := held(e); !slices.Equal(got, []string{"room:sha-x"}) {
		t.Fatalf("held %v", got)
	}
}

func TestAStartThatFindsItsImageMarksItUsed(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = tagged("room:1")
	id := mustCreate(t, s, Spec{Image: "room:1"})
	if err := s.Start(t.Context(), id, []string{"shim"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	s.pruneImages(t.Context())
	if got := held(e); !slices.Equal(got, []string{"room:1"}) {
		t.Fatalf("held %v, want the image a start used minutes ago", got)
	}
}
