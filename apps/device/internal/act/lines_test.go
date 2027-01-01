package act_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// What a window says is read behind others, of an app that agents may use, and nothing is done for it. Of what
// nobody shall see, or cannot, nothing is told, and why is known.
func TestTheLinesOfAWindow(t *testing.T) {
	t.Parallel()
	window := func(title string, more ...screen.Item) func() []screen.Item {
		return func() []screen.Item {
			return append([]screen.Item{{Kind: screen.Window, Name: title, Parent: -1, Enabled: true}}, more...)
		}
	}
	text := screen.Item{Kind: screen.Text, Value: "Rendering, 40 of 200", Enabled: true}
	mac := pretend.New(
		&pretend.Program{App: act.App{PID: 1, Name: "Notes"}, Draw: window("Note")},
		&pretend.Program{App: act.App{PID: 2, Name: "Video Editor 2027"}, Draw: window("Film", text, text,
			screen.Item{Kind: screen.Checkbox, Name: "Sound", State: screen.On, Enabled: true},
			screen.Item{Kind: screen.Field, Name: "Name", Value: "film.mov", Lines: "film.mov", Enabled: true},
			screen.Item{Kind: screen.Password, Name: "Code", Value: "hunter2", Lines: "hunter2", Enabled: true},
			screen.Item{Kind: screen.Group, Name: "a box", Enabled: true})},
		&pretend.Program{App: act.App{PID: 3, Name: "Browser"}, Draw: window("News (Private Browsing)", text)},
		&pretend.Program{App: act.App{PID: 4, Name: "Settings", Kind: act.Locked}, Draw: window("Settings", text)},
		&pretend.Program{App: act.App{PID: 5, Name: "Refused"}, Draw: window("Refused", text)},
		&pretend.Program{App: act.App{PID: 6, Name: "Drawing"}, Draw: window("Drawing")},
		&pretend.Program{App: act.App{PID: 7, Name: "Busy"}, Draw: func() []screen.Item {
			return []screen.Item{{Kind: screen.Window, Name: "Half of it", Parent: -1, Enabled: true, Cut: true}, text}
		}},
	)
	uses := func(a act.App) bool { return a.Name != "Refused" }
	want := []string{"Film", "Rendering, 40 of 200", "Rendering, 40 of 200", "Sound, on", "Name: film.mov", "Code"}
	for _, name := range []string{"Video Editor 2027", "video editor"} {
		if _, got, err := act.Lines(t.Context(), mac, name, uses); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s says %q, %v, want %q", name, got, err, want)
		}
	}
	for name, c := range map[string]struct {
		is       error
		unusable bool
		reads    int
	}{
		"Refused": {unusable: true}, "Settings": {unusable: true}, "1Password": {unusable: true},
		"Browser": {reads: 1}, "Drawing": {is: act.ErrMute, reads: 1}, "Mail": {is: act.ErrClosed}, "Busy": {is: act.ErrSlow, reads: 1},
	} {
		_, got, err := act.Lines(t.Context(), mac, name, uses)
		if err == nil || got != nil || act.Unusable(err) != c.unusable || c.is != nil && !errors.Is(err, c.is) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
		if mac.Reads(name) != c.reads {
			t.Errorf("%s was read %d times", name, mac.Reads(name))
		}
	}
	if did := mac.Did(); len(did) != 0 {
		t.Errorf("to look it did %q", did)
	}
	asked := 0 // they say no while it is read
	if _, got, err := act.Lines(t.Context(), mac, "Notes", func(act.App) bool { asked++; return asked == 1 }); got != nil || !act.Unusable(err) {
		t.Errorf("refused meanwhile: %q, %v", got, err)
	}
}
