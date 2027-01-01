package watch

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func puts(t *testing.T, path, holds string, at time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(holds), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// A folder is told by what is in it, without opening any of it. A file that is still being written is not there
// yet, and one that was there is as it was, so that nothing begins on half an invoice.
//
//nolint:paralleltest // where the home folder is is the process's
func TestAFolderIsLookedAt(t *testing.T) {
	at := filepath.Join(atHome(t), "Downloads")
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.Local)
	puts(t, filepath.Join(at, "a.pdf"), strings.Repeat("x", 1500), now.Add(-time.Hour))
	puts(t, filepath.Join(at, ".secret"), "x", now.Add(-time.Hour))
	puts(t, filepath.Join(at, "Old", "b.pdf"), "x", now.Add(-time.Hour))
	f := &Folder{}
	is := func(when time.Time, want ...string) {
		t.Helper()
		if got, err := f.Look(at, when); err != nil || !slices.Equal(got, want) {
			t.Errorf("it is %q, %v, want %q", got, err, want)
		}
	}
	const a, old = "a.pdf, 1.5 KB, changed 1 Jan 2027 11:00", "Old, a folder"
	is(now, old, a)
	puts(t, filepath.Join(at, "c.pdf"), "half", now)
	puts(t, filepath.Join(at, "a.pdf"), "again", now)
	is(now.Add(time.Second), old, a)
	is(now.Add(2*time.Second), old, a)                                             // for as long as it is written
	puts(t, filepath.Join(at, "film.mov.crdownload"), "half", now.Add(-time.Hour)) // it has another name once it is there
	puts(t, filepath.Join(at, "song.mp3.Download", "song.mp3"), "half", now.Add(-time.Hour))
	puts(t, filepath.Join(at, "book.epub"), "", now)
	is(now.Add(settles), old, "a.pdf, 5 bytes, changed 1 Jan 2027 12:00", "c.pdf, 4 bytes, changed 1 Jan 2027 12:00")
	is(now.Add(empties), old, "a.pdf, 5 bytes, changed 1 Jan 2027 12:00", "book.epub, 0 bytes, changed 1 Jan 2027 12:00", "c.pdf, 4 bytes, changed 1 Jan 2027 12:00")
}

// atHome is a home folder for this test.
func atHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

// Where nobody shall look, or can, it says why, which is told once: it does not end by itself.
func TestAFolderThatIsNotLookedAt(t *testing.T) {
	home := atHome(t)
	long := time.Now().Add(-time.Hour)
	puts(t, filepath.Join(home, "Downloads", "a.pdf"), "x", long)
	puts(t, filepath.Join(home, ".keys", "id"), "x", long)
	puts(t, filepath.Join(home, "shut", "a"), "x", long)
	puts(t, filepath.Join(home, "Library", "Mail", "a"), "x", long)
	puts(t, filepath.Join(home, "Papers", "Library", "a"), "x", long)
	for link, to := range map[string]string{
		"Friendly": filepath.Join(home, ".keys"), "Loads": filepath.Join(home, "Downloads"), "Theirs": filepath.Join(home, "Library"), "Out": t.TempDir(), "All": home,
	} {
		if err := os.Symlink(to, filepath.Join(home, link)); err != nil {
			t.Skip("no links here: ", err)
		}
	}
	if err := os.Chmod(filepath.Join(home, "shut"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(home, "shut"), 0o700) }) //nolint:gosec // so that it can be cleaned up
	for place, says := range map[string]string{
		"~/Downloads": "", "~/Downloads/": "", "~": "whole home folder", "~/": "whole home folder", "~/All": "whole home folder", "~/Loads": "", "~/Papers/Library": "", filepath.Join(home, "Downloads"): "",
		"~/.keys": "hidden", "~/Friendly": "hidden", "~/.keys/../.keys": "hidden", "Downloads": "where that folder is", "": "where that folder is",
		"~/Library": "programs keep", "~/Library/Mail": "programs keep", "~/Downloads/../Library": "programs keep", "~/Theirs/Mail": "programs keep",
		"/": "not in your home", "~/..": "not in your home", "~/Out": "not in your home", t.TempDir(): "not in your home",
		"~/Out/none/../../Library/Mail": "programs keep",
		"~dana/Downloads":               "where that folder is", "~/None": "no folder", "~/Downloads/a.pdf": "cannot be read", "~/shut": "does not let",
	} {
		got, err := (&Folder{}).Look(place, time.Now())
		is, no := err.(PlaceError) //nolint:errorlint // it is that itself
		if (says == "") != (err == nil) || err != nil && (!no || !strings.Contains(string(is), says)) {
			t.Errorf("%q: %q, %v, want %q", place, got, err, says)
		}
	}
}

// Whoever judges is told names alone: a file that is another by now changed, and did not come and go.
func TestTheNamesInAFolder(t *testing.T) {
	t.Parallel()
	came, went := Names(
		[]string{"plan, v2.pdf, 1.5 KB, changed 1 Jan 2027 11:00", "new.pdf, 12 bytes, changed 1 Jan 2027 11:00", "Old, a folder"},
		[]string{"gone.pdf, 2.0 GB, changed 1 Jan 2027 10:00", "plan, v2.pdf, 1.4 KB, changed 1 Jan 2027 10:00"})
	if !slices.Equal(came, []string{"plan, v2.pdf, changed", "new.pdf", "Old"}) || !slices.Equal(went, []string{"gone.pdf"}) {
		t.Errorf("came %q, went %q", came, went)
	}
}
