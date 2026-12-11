package rooms

import (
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

func images(refs ...string) []docker.Image {
	out := make([]docker.Image, 0, len(refs))
	for _, r := range refs {
		out = append(out, docker.Image{ID: "id-" + r, Tags: []string{r}, Size: 4 << 30})
	}
	return out
}

func TestAPullRemovesAnOlderRoomImageNoRoomNames(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = images("room:old")
	e.absent = map[string]bool{"room:new": true}
	id, err := s.Create(t.Context(), Spec{Image: "room:new"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(t.Context(), id, []string{"shim"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Equal(removed(e), []string{"room:old"}) {
		if time.Now().After(deadline) {
			t.Fatalf("after the pull, removed %v, want room:old", removed(e))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := held(e); !slices.Equal(got, []string{"room:new"}) {
		t.Fatalf("held %v, want only the image the room names", got)
	}
}

func TestAFailedPullPrunesNothing(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = images("room:old")
	e.absent = map[string]bool{"room:new": true}
	e.pullErr = errors.New("registry down")
	e.listed = make(chan struct{}, 1)
	id, _ := s.Create(t.Context(), Spec{Image: "room:new"})
	if err := s.Start(t.Context(), id, []string{"shim"}); err == nil {
		t.Fatal("a start whose pull failed succeeded")
	}
	select {
	case <-e.listed:
		t.Fatal("a failed pull started a prune")
	case <-time.After(300 * time.Millisecond):
	}
	if got := held(e); !slices.Equal(got, []string{"room:old"}) {
		t.Fatalf("held %v", got)
	}
}

// Every rule that keeps an image, each with an image only it keeps, beside
// one that nothing keeps.
func TestAPruneKeepsWhatAnyRoomWarmListOrPullNeeds(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = images("room:stopped", "room:made", "room:warm", "room:pulling", "room:old")
	s.warm = []string{"room:warm"}
	stopped, _ := s.Create(t.Context(), Spec{Image: "room:stopped"})
	if err := s.Start(t.Context(), stopped, []string{"shim"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Stop(t.Context(), stopped); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(t.Context(), Spec{Image: "room:made"}); err != nil {
		t.Fatal(err)
	}
	// A pull that has just finished, its waiters not yet told.
	s.pulls["room:pulling"] = &pull{done: make(chan struct{})}

	s.pruneImages(t.Context())
	if got := removed(e); !slices.Equal(got, []string{"room:old"}) {
		t.Fatalf("removed %v, want only room:old", got)
	}
}

// A room names its image as it was asked for; the daemon may hold it under
// another name, so what a room needs is matched by the image's ID.
func TestAPruneKeepsAnImageARoomNamesByAnotherReference(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = []docker.Image{{ID: "id-1", Tags: []string{"room:1", "room:also"}, Digests: []string{"room@sha256:aa"}}}
	if _, err := s.Create(t.Context(), Spec{Image: "room@sha256:aa"}); err != nil {
		t.Fatal(err)
	}
	s.pruneImages(t.Context())
	if got := removed(e); len(got) != 0 {
		t.Fatalf("removed %v, an image a room names", got)
	}
}

func TestAPruneNeverTouchesAnImageOutsideTheAllowedRepositories(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = images("openarity-sandboxd:latest", "room-evil:1", "roomx:1", "room:old")
	// one image under both an allowed and another repository: only the
	// allowed tag goes, which leaves the image
	e.images = append(e.images, docker.Image{ID: "id-both", Tags: []string{"room:both", "mine:1"}})
	s.pruneImages(t.Context())
	if got := removed(e); !slices.Equal(got, []string{"room:both", "room:old"}) {
		t.Fatalf("removed %v", got)
	}
	want := []string{"mine:1", "openarity-sandboxd:latest", "room-evil:1", "roomx:1"}
	if got := held(e); !slices.Equal(got, want) {
		t.Fatalf("held %v, want %v", got, want)
	}
}

func TestAPruneRemovesAnUntaggedRoomImageByItsDigest(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	e.images = []docker.Image{
		{ID: "id-a", Digests: []string{"room@sha256:aa"}},
		{ID: "id-b", Digests: []string{"other@sha256:bb"}},
	}
	s.pruneImages(t.Context())
	if got := removed(e); !slices.Equal(got, []string{"room@sha256:aa"}) {
		t.Fatalf("removed %v", got)
	}
}

func TestAnImageAContainerWasMadeFromIsSkippedAndTheRestStillGo(t *testing.T) {
	t.Parallel()
	var log lockedLog
	s, e, _ := service(DefaultLimits())
	s.logger = slog.New(slog.NewTextHandler(&log, nil))
	e.images = images("room:a", "room:b", "room:c")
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
	for name, spoil := range map[string]func(*fakeEngine){
		"images not listed":   func(e *fakeEngine) { e.imagesErr = errors.New("daemon down") },
		"rooms not listed":    func(e *fakeEngine) { e.listErr = errors.New("daemon down") },
		"an image not looked": func(e *fakeEngine) { e.imageIDErr = errors.New("daemon down") },
		"a spec unreadable": func(e *fakeEngine) {
			e.networks["oa-sb-bad"] = &docker.Network{Name: "oa-sb-bad", Labels: map[string]string{roomLabel: "bad", specLabel: "{"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, e, _ := service(DefaultLimits())
			e.images = images("room:old")
			// a room, so its image is looked up
			if _, err := s.Create(t.Context(), Spec{Image: "room:old"}); err != nil {
				t.Fatal(err)
			}
			e.images = append(e.images, images("room:older")...)
			spoil(e)
			s.pruneImages(t.Context())
			if got := removed(e); len(got) != 0 {
				t.Fatalf("removed %v", got)
			}
		})
	}
}

func TestWarmPrunesOnceItIsDone(t *testing.T) {
	t.Parallel()
	s, e, _ := service(DefaultLimits())
	// The warm image is there already, so nothing is pulled and only Warm's
	// own prune can remove room:old.
	e.images = images("room:old", "room:warm")
	s.warm = []string{"room:warm"}
	s.Warm(t.Context())
	if got := held(e); !slices.Equal(got, []string{"room:warm"}) {
		t.Fatalf("held %v after Warm", got)
	}
}
