package reel

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// kept is a reel of an hour whose time stands still, and goes on by a call.
func kept(t *testing.T) (r *Reel, passes func(time.Duration), folder string) {
	t.Helper()
	folder = filepath.Join(t.TempDir(), "hour")
	r, err := New(folder)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 29, 17, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	if err := r.Keeps(time.Hour); err != nil {
		t.Fatal(err)
	}
	return r, func(d time.Duration) { now = now.Add(d) }, folder
}

func files(t *testing.T, folder string) int {
	t.Helper()
	all, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	return len(all)
}

// What was on the screen is there for an hour, and not on the disk after that.
func TestTheLastHourAndNoMore(t *testing.T) {
	t.Parallel()
	r, passes, folder := kept(t)
	for i := range 4 {
		if err := r.Add(Shot{App: "Board"}, []byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
		passes(25 * time.Minute)
	}
	if n, _ := r.Has(); n != 2 || files(t, folder) != 2 { // those of 50 and 25 minutes ago
		t.Errorf("%d are kept, and %d files", n, files(t, folder))
	}
	if b, err := r.Picture(4); err != nil || !bytes.Equal(b, []byte{3}) {
		t.Errorf("the last one is %v, %v", b, err)
	}
	if _, err := r.Picture(1); !errors.Is(err, ErrGone) {
		t.Errorf("the first one: %v", err)
	}
	passes(time.Hour)
	if _, err := r.Picture(4); !errors.Is(err, ErrGone) || files(t, folder) != 0 {
		t.Errorf("an hour later: %v, with %d files", err, files(t, folder))
	}
}

// Nobody reads it but this app while it runs: not from the disk, and not the next one. A file that
// was changed, or put in place of another one, is none.
func TestItIsLocked(t *testing.T) {
	t.Parallel()
	r, _, folder := kept(t)
	secret := bytes.Repeat([]byte("the rent is due "), 20)
	for range 2 {
		if err := r.Add(Shot{}, secret); err != nil {
			t.Fatal(err)
		}
	}
	first, err := os.ReadFile(r.path(1))
	if err != nil || bytes.Contains(first, []byte("rent")) {
		t.Fatalf("it can be read on the disk: %v", err)
	}
	if info, err := os.Stat(r.path(1)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("others may open it: %v, %v", info.Mode(), err)
	}
	if err := os.WriteFile(r.path(2), first, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Picture(2); !errors.Is(err, ErrGone) {
		t.Errorf("one passes for another: %v", err)
	}
	if err := os.WriteFile(r.path(1), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Picture(1); !errors.Is(err, ErrGone) {
		t.Errorf("half of one is read: %v", err)
	}
	if err := os.WriteFile(filepath.Join(folder, "notes.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(folder); err != nil || files(t, folder) != 1 {
		t.Errorf("the next one begins with %d files, %v; want the one that is not its own", files(t, folder), err)
	}
}

// They keep less of it, none, or have it forgotten.
func TestTheyKeepLess(t *testing.T) {
	t.Parallel()
	r, passes, folder := kept(t)
	add := func() {
		if err := r.Add(Shot{}, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	add()
	passes(20 * time.Minute)
	add()
	if err := r.Keeps(10 * time.Minute); err != nil || files(t, folder) != 1 {
		t.Errorf("of ten minutes there are %d, %v", files(t, folder), err)
	}
	if err := r.Forget(); err != nil || files(t, folder) != 0 || !r.On() {
		t.Errorf("forgotten, there are %d, and it goes on: %v, %v", files(t, folder), r.On(), err)
	}
	add()
	if n, size := r.Has(); n != 1 || size < 2 {
		t.Errorf("it goes on with %d of %d bytes", n, size)
	}
	if err := r.Keeps(0); err != nil || files(t, folder) != 0 || r.On() {
		t.Errorf("of nothing there are %d, and it is on: %v, %v", files(t, folder), r.On(), err)
	}
	r.folder = filepath.Join(folder, "nowhere") // which nothing can be written to
	if err := r.Add(Shot{}, []byte("x")); err != nil {
		t.Errorf("it is written all the same: %v", err)
	}
}

// The disk is not filled, however much there is in an hour.
func TestItTakesNoMoreThanItMay(t *testing.T) {
	t.Parallel()
	r, _, folder := kept(t)
	for range 3 {
		if err := r.Add(Shot{}, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	r.shots[1].bytes += bytesMost - 40
	r.bytes += bytesMost - 40
	if n, size := r.Has(); n != 1 || size > bytesMost || files(t, folder) != 1 {
		t.Errorf("%d are left, of %d bytes", n, size)
	}
	r.shots = append(make([]Shot, most, most+1), r.shots...)
	for i := range r.shots {
		r.shots[i].At, r.shots[i].Until = r.now(), r.now()
	}
	if n, _ := r.Has(); n != most {
		t.Errorf("%d are left, want %d", n, most)
	}
}

// What they speak of is found by its words and its time, one of each window.
func TestWhatIsFound(t *testing.T) {
	t.Parallel()
	r, passes, _ := kept(t)
	start := r.now()
	for _, s := range []Shot{
		{App: "Browser", Title: "Prices", Says: "Basic plan, Plus plan"},
		{App: "Browser", Title: "Prices", Says: "Basic plan, Plus plan"},
		{App: "Builder", Title: "Export", Says: "Error: the disk is full"},
		{App: "Notes", Title: "Shopping", Says: "Milk and bread"},
	} {
		if err := r.Add(s, []byte("x")); err != nil {
			t.Fatal(err)
		}
		passes(time.Minute)
	}
	ids := func(all []Shot) (ids []int) {
		for _, s := range all {
			ids = append(ids, s.ID)
		}
		return ids
	}
	for name, c := range map[string]struct {
		said string
		at   time.Time
		n    int
		want []int
	}{
		"the newest":            {"what was that", time.Time{}, 2, []int{4, 3}},
		"by its words":          {"go back to the prices", time.Time{}, 1, []int{2}},
		"by what it says":       {"what was that error about the disk", time.Time{}, 1, []int{3}},
		"by the time":           {"what was that", start, 2, []int{1, 3}},
		"no more than there is": {"what was that", time.Time{}, 9, []int{4, 3, 2}},
	} {
		if got := ids(r.Around(c.said, c.at, c.n)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
