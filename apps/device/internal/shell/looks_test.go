package shell

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

func (l looksAt) notes() (all []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.now.Talk {
		all = append(all, strings.TrimSpace(e.Title+" "+e.Text))
	}
	return all
}

// It looks only where agents may, and says once why it cannot, where that does not end by itself.
//
//nolint:paralleltest // where the home folder is is the process's
func TestWhereItLooks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	film := []screen.Item{{Kind: screen.Window, Name: "Film", Parent: -1, Enabled: true}, {Kind: screen.Text, Value: "Export finished", Enabled: true}}
	mac := pretend.New(
		&pretend.Program{App: act.App{PID: 1, Name: "Notes"}},
		&pretend.Program{App: act.App{PID: 2, Name: "Video Editor"}, Draw: func() []screen.Item { return film }},
		&pretend.Program{App: act.App{PID: 3, Name: "Drawing"}, Draw: func() []screen.Item { return film[:1] }},
	)
	s := New(Options{System: &dana{}, Hands: mac, Show: func(Shows) {}, Called: "Mac"})
	s.now.Linked, s.now.May, s.now.Allowed = &Linked{}, true, true
	l := s.looksAt()
	window := func(id, app string) agents.Watcher {
		return agents.Watcher{ID: id, Name: "W" + id, Source: "window", Place: app}
	}

	if got, err := l.Look(t.Context(), window("1", "Video Editor")); err == nil {
		t.Errorf("nobody let agents use it, and it reads %q", got)
	}
	for range 3 {
		_, _ = l.Look(t.Context(), window("1", "Video Editor"))
	}
	for app, yes := range map[string]bool{"Video Editor": true, "Drawing": true} {
		if err := s.choices.set(app, yes); err != nil {
			t.Fatal(err)
		}
	}
	if e := s.now.Talk[0]; e.Do != DoApp || e.Of != "Video Editor" {
		t.Errorf("they are offered %q of %q, want to allow it", e.Do, e.Of)
	}
	if got, err := l.Look(t.Context(), window("1", "Video Editor")); err != nil || !slices.Equal(got, []string{"Film", "Export finished"}) {
		t.Errorf("it reads %q, %v", got, err)
	}
	if _, err := l.Look(t.Context(), window("2", "Mail")); !errors.Is(err, act.ErrClosed) {
		t.Errorf("one that is closed: %v", err)
	}
	if _, err := l.Look(t.Context(), window("3", "Drawing")); !errors.Is(err, act.ErrMute) {
		t.Errorf("one that names nothing: %v", err)
	}
	if _, err := l.Look(t.Context(), agents.Watcher{ID: "4", Name: "W4", Source: "smell", Place: "kitchen"}); err == nil {
		t.Error("it looks at what it does not know")
	}
	at := filepath.Join(home, "Downloads")
	if err := os.Mkdir(at, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(at, "a.pdf"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(at, "a.pdf"), time.Time{}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	folder := agents.Watcher{ID: "5", Name: "W5", Source: "folder", Place: at}
	if got, err := l.Look(t.Context(), folder); err != nil || len(got) != 1 || !strings.HasPrefix(got[0], "a.pdf, 0 bytes, ") {
		t.Errorf("the folder is %q, %v", got, err)
	}
	want := []string{
		"“W1” cannot look Agents may not use Video Editor.",
		"“W3” cannot look Drawing: its window does not say what is in it.",
		"“W4” cannot look This version of the app cannot look at such a thing yet.",
	}
	if got := l.notes(); !slices.Equal(got, want) {
		t.Errorf("they are told %q, want %q", got, want)
	}
	for _, yes := range []bool{false, true, false} { // they took it back, and once more
		if err := s.choices.set("Video Editor", yes); err != nil {
			t.Fatal(err)
		}
		_, _ = l.Look(t.Context(), window("1", "Video Editor"))
	}
	if got := l.notes(); !slices.Equal(got, append(want, want[0], want[0])) {
		t.Errorf("each time that it ends they are told: %q", got)
	}
	_, _ = l.Look(t.Context(), window("1", "Video Editor"))
	if l.May(window("1", "Video Editor")) || !l.May(folder) {
		t.Error("they took it back, and what was seen there is told still, or of a folder is not")
	}
	s.now.May = false
	if l.May(folder) {
		t.Error("agents may not use this computer, and what was seen is told still")
	}
	for _, w := range []agents.Watcher{window("1", "Video Editor"), folder} {
		if got, err := l.Look(t.Context(), w); !errors.Is(err, errNotLent) || got != nil {
			t.Errorf("agents may not use this computer, and it reads %q, %v", got, err)
		}
	}
}

// A window that is locked says nothing, and that is no change, nor a reason to tell them of. A folder is there all
// the same.
//
//nolint:paralleltest // where the home folder is is the process's
func TestALockedComputerShowsNoWindow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.Mkdir(filepath.Join(home, "Downloads"), 0o700); err != nil {
		t.Fatal(err)
	}
	d, reads := &dana{}, 0
	locks := false // while it is read
	mac := pretend.New(&pretend.Program{App: act.App{PID: 3, Name: "Drawing"}, Draw: func() []screen.Item {
		reads++
		if locks {
			d.locked.Store(true)
		}
		return []screen.Item{{Kind: screen.Window, Name: "Plan", Parent: -1, Enabled: true}, {Kind: screen.Text, Value: "Draft", Enabled: true}}
	}})
	s := New(Options{System: d, Hands: mac, Show: func(Shows) {}, Called: "Mac"})
	s.now.Linked, s.now.May, s.now.Allowed = &Linked{}, true, true
	if err := s.choices.set("Drawing", true); err != nil {
		t.Fatal(err)
	}
	l := s.looksAt()
	w := agents.Watcher{ID: "1", Name: "W1", Source: "window", Place: "Drawing", Every: 60}
	l.Knows([]agents.Watcher{w})
	stands := func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.now.Alone.Watches[0].Text
	}

	d.locked.Store(true)
	before := reads
	if got, err := l.Look(t.Context(), w); !errors.Is(err, errLocked) || got != nil || reads != before {
		t.Errorf("it is locked, and it reads %q, %v, after %d looks", got, err, reads-before)
	}
	if got := stands(); got != "Drawing, every minute, waits until you unlock" {
		t.Errorf("it stands as %q", got)
	}
	if _, err := l.Look(t.Context(), agents.Watcher{ID: "2", Source: "folder", Place: "~/Downloads"}); err != nil {
		t.Errorf("a folder: %v", err)
	}
	d.locked.Store(false)
	if got, err := l.Look(t.Context(), w); err != nil || !slices.Equal(got, []string{"Plan", "Draft"}) {
		t.Errorf("they are back, and it reads %q, %v", got, err)
	}
	if got := stands(); !strings.Contains(got, "last look ") {
		t.Errorf("they are back, and it stands as %q", got)
	}
	locks = true
	if got, err := l.Look(t.Context(), w); !errors.Is(err, errLocked) || got != nil {
		t.Errorf("it was locked meanwhile, and it reads %q, %v", got, err)
	}
	if got := l.notes(); len(got) != 0 {
		t.Errorf("they are told %q", got)
	}
}

// What is judged is the names in a folder, and with nobody to judge all of it is told. They see what was found,
// and who looks into it, or why nobody does.
func TestWhatItFinds(t *testing.T) {
	t.Parallel()
	at, _ := atDesk()
	l := at.looksAt()
	w := agents.Watcher{ID: "1", Name: "Invoices", Agent: "Max", Source: "folder", Place: "~/Downloads", Objective: "Each time an invoice comes in"}
	line := "a.pdf, 1.5 KB, changed 1 Jan 2027 11:00"
	if !l.Matters(t.Context(), w, []string{line}, nil) {
		t.Error("nobody can judge it, and it is held back")
	}
	var asked []string
	l.o.Wanted = func(_ context.Context, wants, place string, came, went []string) bool {
		asked = append(append(append(asked, wants, place), came...), went...)
		return false
	}
	if l.Matters(t.Context(), w, []string{line}, []string{"b.pdf, 1.5 KB, changed 1 Jan 2027 11:00"}) {
		t.Error("it is no, and told all the same")
	}
	w.Source, w.Place = "window", "Mail"
	_ = l.Matters(t.Context(), w, []string{line}, nil)
	if want := []string{w.Objective, "~/Downloads", "a.pdf", "b.pdf", w.Objective, "Mail", line}; !slices.Equal(asked, want) {
		t.Errorf("it is judged by %q, want %q", asked, want)
	}
	l.Found(w, "New there: “a.pdf”", agents.Begun{Run: "r", Outcome: "changed"}, nil)
	l.Found(w, "New there: “a.pdf”", agents.Begun{Outcome: "skipped_cap"}, nil)
	l.Found(w, "New there: “a.pdf”", agents.Begun{}, &agents.RefusedError{Status: 400, Why: "it is too long"})
	want := []string{
		"“Invoices” found something. Max looks into it New there: “a.pdf”",
		"“Invoices” found something, but nothing began Your team’s agents have done as much as they may in an hour. It is tried again every few minutes.",
		"“Invoices” found something, but nothing began It is too long.",
	}
	if got := l.notes(); !slices.Equal(got, want) {
		t.Errorf("they are told %q, want %q", got, want)
	}
}

// A computer that is linked looks for what the team's server has for it, and they hear of what it cannot see.
//
//nolint:paralleltest // the key store is the process's
func TestALinkedComputerLooks(t *testing.T) {
	s := newTeam(t, func(*run) {})
	none := filepath.Join(t.TempDir(), "none")
	s.looksFor = []agents.Watcher{
		{ID: "p", Name: "Paused", Source: "folder", Place: none, Every: 60, Paused: true},
		{ID: "w", Name: "Invoices", Agent: "Max", Source: "folder", Place: none, Every: 60},
	}
	a := starts(t, s, nil)
	now := a.until("it looked", says("There is no folder "+none+"."))
	if says("“Paused” cannot look")(now) {
		t.Error("it looks for what is paused")
	}
}

// A window that is too slow now and then is nothing to tell them of. One that always is they hear of, once. An app
// that they closed since may be told of still.
func TestASlowWindow(t *testing.T) {
	t.Parallel()
	slow := true
	busy := &pretend.Program{App: act.App{PID: 3, Name: "Busy"}, Draw: func() []screen.Item {
		return []screen.Item{{Kind: screen.Window, Name: "Plan", Parent: -1, Enabled: true, Cut: slow}, {Kind: screen.Text, Value: "Draft", Enabled: true}}
	}}
	s := New(Options{System: &dana{}, Hands: pretend.New(busy), Show: func(Shows) {}, Called: "Mac"})
	s.now.Linked, s.now.May, s.now.Allowed = &Linked{}, true, true
	if err := s.choices.set("Busy", true); err != nil {
		t.Fatal(err)
	}
	l := s.looksAt()
	w := agents.Watcher{ID: "1", Name: "W1", Source: "window", Place: "Busy"}
	looks := func(n int) {
		for range n {
			_, _ = l.Look(t.Context(), w)
		}
	}
	looks(slowMost - 1)
	slow = false
	looks(1)
	slow = true
	looks(slowMost - 1)
	if got := l.notes(); len(got) != 0 {
		t.Errorf("they are told %q", got)
	}
	looks(3)
	if got := l.notes(); !slices.Equal(got, []string{"“W1” cannot look Busy: its window is too slow to say what is in it."}) {
		t.Errorf("they are told %q", got)
	}
	if !l.May(w) {
		t.Error("what was seen may not be told")
	}
}
