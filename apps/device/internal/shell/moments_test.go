package shell

import (
	"bytes"
	"image/jpeg"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/reel"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

var told = regexp.MustCompile(`(\d\d:\d\d:\d\d\.\d), (?:for|briefly)[^\n]*came “No space left”`)

// An error comes and goes between two looks. An agent hears of it where they switched that on, and never of an
// app that agents may not see.
//
//nolint:paralleltest // the key store is the process's
func TestAnAgentHearsWhatCameAndWent(t *testing.T) {
	for name, on := range map[string]bool{"switched on": true, "as it comes": false} {
		folder := t.TempDir()
		hour, err := reel.New(filepath.Join(folder, "hour"))
		if err != nil {
			t.Fatal(err)
		}
		text := func(s string) screen.Item { return screen.Item{Kind: screen.Text, Value: s, Enabled: true} }
		d := pretend.NewDrawing()
		d.Items = []screen.Item{text("Saving")}
		mac := pretend.New(&d.Program)
		var then string
		var before []agents.Moment
		s, m := newTeam(t, func(r *run) {
			_ = r.sees()
			time.Sleep(1200 * time.Millisecond) // how it was by then is kept
			mac.Change(func() { d.Items = append(d.Items, text("No space left")); d.Shapes[0].X = 200 })
			time.Sleep(1500 * time.Millisecond)
			mac.Change(func() { d.Items = d.Items[:1]; d.Shapes[0].X = 40 })
			time.Sleep(1500 * time.Millisecond)
			if got := r.sees(); got.Screen != nil {
				then = *got.Screen
			}
			if at := told.FindStringSubmatch(then); at != nil {
				before = r.asks(agents.Asked{At: at[1:]}).Moments
			}
			r.writes("1", "Seen.\n")
		}), &mic{}
		a := starts(t, s, func(o *Options) { o.Microphone, o.Ear, o.Hands, o.Folder, o.Reel = m, m, mac, folder, hour })
		a.does(Does{Do: DoApp, Text: "Blender", Yes: true})
		a.does(Does{Do: DoSees, Text: "Blender", Yes: true})
		if a.until("it begins", func(now Shows) bool { return now.Hour != nil }).Hour.Moments {
			t.Errorf("%s: it is on, and nobody asked for it", name)
		}
		if on {
			a.does(Does{Do: DoMoments, Yes: true})
			a.until("it is shown as on", func(now Shows) bool { return now.Hour.Moments })
		}
		a.does(Does{Do: DoHear, Yes: true})
		a.does(Does{Do: DoSay, Text: "save it"})
		a.until("it is over", func(now Shows) bool { return !now.Busy && says("Seen.")(now) })
		if got := strings.Contains(then, "came “No space left”"); got != on || then == "" {
			t.Errorf("%s: its agent is shown\n%s", name, then)
		}
		if (len(before) == 1) != on {
			t.Fatalf("%s: it is shown %d pictures of when that came, after\n%s", name, len(before), then)
		} else if on {
			a.until("they see that it has a picture", func(now Shows) bool {
				return slices.ContainsFunc(now.Talk, func(e Entry) bool { return e.Text == "Took a picture of before for your agent" && e.In == "Blender" })
			})
			if m, err := jpeg.Decode(bytes.NewReader(before[0].Picture)); err != nil || max(m.Bounds().Dx(), m.Bounds().Dy()) > thenSide || !strings.Contains(then, before[0].At) {
				t.Errorf("the picture of %s is none as it is sent: %v", before[0].At, err)
			}
		}
		if loadChoices(folder).moments() != on {
			t.Errorf("%s: the next time it is %v", name, !on)
		}
		if is, app := (moments{a.Shell}), (act.App{Name: "Blender"}); on {
			if got, said := is.Since(app, time.Time{}, time.Now().Add(-time.Minute)); len(got) == 0 || !said {
				t.Error("it knows of nothing")
			}
			back := agents.Asked{At: []string{before[0].At}}
			if len(is.Then(app, time.Time{}, back)) != 1 {
				t.Error("it has no picture any more, so what follows shows nothing")
			}
			if got := is.Then(app, time.Now(), back); len(got) > 0 {
				t.Errorf("of before its work began it shows %d pictures", len(got))
			}
			a.does(Does{Do: DoMoments})
			a.until("it is shown as off", func(now Shows) bool { return !now.Hour.Moments })
			if got := is.Then(app, time.Time{}, back); len(got) > 0 {
				t.Errorf("switched off it shows %d pictures", len(got))
			}
			a.does(Does{Do: DoMoments, Yes: true})
			a.until("it is shown as on again", func(now Shows) bool { return now.Hour.Moments })
			if got := is.Then(app, time.Time{}, back); len(got) > 0 {
				t.Errorf("of before they switched it on it shows %d pictures", len(got))
			}
			if got, _ := is.Since(app, time.Time{}, time.Now().Add(-time.Minute)); len(got) > 0 {
				t.Errorf("of before they switched it on it tells %q", got)
			}
			a.choices.mu.Lock()
			a.choices.momentsOn = time.Time{}
			a.choices.mu.Unlock()
			a.does(Does{Do: DoHear})
			a.until("it is muted", func(now Shows) bool { return !now.Voice.On })
			if got, _ := is.Since(app, time.Time{}, time.Now().Add(-time.Minute)); got != nil {
				t.Errorf("while it is muted it tells %q", got)
			}
			if got := is.Then(app, time.Time{}, back); got != nil {
				t.Errorf("while it is muted it shows %d pictures", len(got))
			}
			a.does(Does{Do: DoHear, Yes: true})
			a.until("it hears them again", func(now Shows) bool { return now.Voice.On })
			a.does(Does{Do: DoSees, Text: "Blender"})
			if got, _ := is.Since(app, time.Time{}, time.Now().Add(-time.Minute)); got != nil {
				t.Errorf("of an app that agents may not see any more it tells %q", got)
			}
			if got := is.Then(app, time.Time{}, back); got != nil {
				t.Errorf("of an app that agents may not see any more it shows %d pictures", len(got))
			}
		}
		a.does(Does{Do: DoHear})
	}
}
