package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// looks is what the computer answers to a look that wants a picture.
func (r *run) looks() agents.Answer {
	got := make(chan agents.Answer, 1)
	r.t.change(func() {
		id := fmt.Sprintf("look%d", len(r.t.looks))
		r.t.looks[id] = got
		is, _ := json.Marshal(agents.Asked{DeviceID: "d1", Look: id, Picture: true, Unasked: new(bool)})
		r.t.put(r.id, stream.Custom{Name: "device", Value: is})
	})
	return <-got
}

// "Click the red ball", in an app that names nothing. One question covers its use and the picture.
// The agent gets that, and clicks with their mouse, which they see.
//
//nolint:paralleltest // the key store is the process's
func TestADrawingAppIsWorked(t *testing.T) {
	d := pretend.NewDrawing()
	on := pretend.New(&d.Program)
	var seen, then agents.Answer
	s := newTeam(t, func(r *run) {
		seen = r.sees()
		r.does(`click 200,200 "the red ball"`, `click 600,400 "Publish"`)
		then = r.sees()
		r.writes("1", "It is picked.\n")
	})
	a := starts(t, s, func(o *Options) { o.Hands, o.Judge = on, harmless{} })
	a.does(Does{Do: DoSay, Text: "Click the red ball"})
	ask := a.asked("Let agents use Blender?")
	if !strings.Contains(ask.Body[0].Text, "work by a picture of it, which goes along with what you say and with each look, and with your mouse") || !strings.Contains(ask.Small, "deletes it some minutes after they are done") {
		t.Errorf("they are asked %+v", ask)
	}
	a.does(Does{Do: DoAnswer, Ask: ask.ID, Yes: true, MS: 900})
	aim := a.until("a ring shows where", func(now Shows) bool { return now.Aim != nil }).Aim
	if aim.X != 150.25 || aim.Y != 140.25 || aim.ID == 0 {
		t.Errorf("the ring is at %+v", aim)
	}
	ask = a.asked("Click “Publish” in Blender?")
	if len(ask.Spot) == 0 || ask.Yes != "Click it" || !strings.Contains(ask.Small, "by this picture alone") {
		t.Errorf("they are asked %+v", ask)
	}
	a.does(Does{Do: DoAnswer, Ask: ask.ID, MS: 900})
	now := a.until("it is over", func(now Shows) bool { return !now.Busy && says("It is picked.")(now) && now.Aim == nil })
	if len(seen.Picture) == 0 || !strings.Contains(*seen.Screen, "A picture of this window comes with it") || !slices.Equal(then.Done, []string{"Clicked “the red ball”"}) {
		t.Errorf("its agent sees %d bytes, and is told %q", len(seen.Picture), then.Done)
	}
	if app := now.Apps[0]; !app.May || !app.Sees || !app.Seen || len(a.asks("Let agents see Blender?")) != 0 {
		t.Errorf("then it is %+v", app)
	}
	a.does(Does{Do: DoSees, Text: "Blender"})
	a.until("they may see it no more", func(now Shows) bool { return now.Apps[0].May && !now.Apps[0].Sees && now.Apps[0].Seen })
}

// harmless is a judge to whom all is.
type harmless struct{ act.Judge }

func (harmless) RiskyAt(context.Context, act.App, []byte) (bool, error) { return false, nil }

// In an app that has names they are asked for a picture by itself, once, whatever they say. Where the
// system has to allow it first they are shown where.
//
//nolint:paralleltest // the key store is the process's
func TestAPictureIsAskedForByItself(t *testing.T) {
	for _, yes := range []bool{false, true} {
		t.Run(fmt.Sprint(yes), func(t *testing.T) {
			d := pretend.NewDrawing()
			d.Items = []screen.Item{{Kind: screen.Button, Name: "Layers"}, {Kind: screen.Button, Name: "Assets"}, {Kind: screen.Button, Name: "Pages"}}
			on := pretend.New(&d.Program)
			on.Leave(false)
			var got [2]agents.Answer
			s := newTeam(t, func(r *run) { got = [2]agents.Answer{r.looks(), r.looks()}; r.writes("1", "Done.\n") })
			dana := &dana{}
			a := starts(t, s, func(o *Options) { o.Hands, o.System = on, dana })
			a.does(Does{Do: DoSay, Text: "What is on the board"})
			ask := a.asked("Let agents use Blender?")
			if strings.Contains(ask.Body[0].Text, "picture") {
				t.Errorf("an app with names is asked for as %+v", ask)
			}
			a.does(Does{Do: DoAnswer, Ask: ask.ID, Yes: true, MS: 900})
			ask = a.asked("Let agents see Blender?")
			if ask.Yes != "Let them see it" || !strings.HasPrefix(ask.Body[0].Text, "Max needs more than the names") {
				t.Errorf("they are asked %+v", ask)
			}
			a.does(Does{Do: DoAnswer, Ask: ask.ID, Yes: yes, MS: 900})
			now := a.until("it is over", func(now Shows) bool { return !now.Busy && says("Done.")(now) })
			if n := len(a.asks("Let agents see Blender?")); n != 1 || now.Apps[0].Sees != yes || !now.Apps[0].Seen {
				t.Errorf("they are asked %d times, and it is %+v", n, now.Apps[0])
			}
			if notes := strings.Count(strings.Join(lines(now), " "), "The system has to allow pictures too"); (notes == 1) != yes || got[1].Picture != nil || !strings.Contains(*got[1].Screen, "No picture: ") {
				t.Errorf("they are told %d times that the system has to allow it, and the agent %q", notes, *got[1].Screen)
			}
			if yes {
				a.does(Does{Do: DoPictures})
				a.until("that is noted", func(now Shows) bool { return !says("has to allow pictures")(now) })
				s.until(t, "they are shown where", func() bool { return dana.allowed.Load() == 100 })
			}
		})
	}
}

// They have the mouse, and are told who goes on once they leave it alone.
//
//nolint:paralleltest // the key store is the process's
func TestTheyHaveTheMouse(t *testing.T) {
	d := pretend.NewDrawing()
	on := pretend.New(&d.Program)
	s := newTeam(t, func(r *run) {
		_ = r.sees()
		on.Touch()
		r.does(`click 200,200 "the red ball"`)
		_ = r.sees()
		r.writes("1", "Done.\n")
	})
	var mu sync.Mutex
	took := map[string]time.Duration{}
	a := starts(t, s, func(o *Options) {
		o.Hands, o.Judge = on, harmless{}
		o.Took = func(what string, d time.Duration) { mu.Lock(); defer mu.Unlock(); took[what] = d }
	})
	a.does(Does{Do: DoSay, Text: "Click the red ball"})
	a.does(Does{Do: DoAnswer, Ask: a.asked("Let agents use Blender?").ID, Yes: true, MS: 900})
	began := time.Now()
	if w := a.until("they have the mouse", func(now Shows) bool { return now.Waits != nil }).Waits; *w != (Waits{Who: "Max", App: "Blender"}) {
		t.Errorf("they are told %+v", w)
	}
	a.until("it goes on", func(now Shows) bool { return now.Waits == nil && now.Aim != nil })
	if took := time.Since(began); took < 1500*time.Millisecond {
		t.Errorf("it goes on after %s", took)
	}
	a.until("it is over", func(now Shows) bool { return !now.Busy && says("Done.")(now) })
	mu.Lock()
	defer mu.Unlock()
	if _, begun := took["it waits until they leave the computer to it"]; !begun || took["it waited for that"] < time.Second {
		t.Errorf("the log has %v", took)
	}
}
