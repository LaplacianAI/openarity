package act_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	askeys "github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// drawn is a drawing app in front of a person, and a worker whose agent was shown it. Its picture
// has two dots a point: the red ball is at 200,200 of it, and the blue box at 600,400.
type drawn struct {
	*pretend.Drawing
	on  *pretend.Computer
	sam *person
	w   *act.Worker
}

func drawing(t *testing.T, judge act.Judge, change func(d *drawn)) *drawn {
	t.Helper()
	d := &drawn{Drawing: pretend.NewDrawing(), sam: &person{}}
	d.on = pretend.New(&d.Program, &pretend.NewMail().Program)
	if change != nil {
		change(d)
	}
	d.w = act.New(d.on, d.sam, judge, d.App, "Click the red ball")
	if _, err := d.w.Look(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d *drawn) does(t *testing.T, lines ...string) act.Report {
	t.Helper()
	return d.w.Run(t.Context(), screen.List{}, steps(lines...), nil)
}

// What has no name is worked by a picture. It is sent as one that fits, the click goes to the
// place on the screen, and the person is asked once, in one question.
func TestADrawingIsWorkedBySight(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := drawing(t, &judge{}, nil)
		sight, err := d.w.Look(t.Context(), false)
		if err != nil || sight.Picture == nil || !strings.Contains(sight.String(), "A picture of this window comes with it, 800 dots wide and 600 high.") {
			t.Fatalf("the agent is shown %s (%v)", sight, err)
		}
		b, err := sight.Picture.JPEG()
		if is, err2 := jpeg.DecodeConfig(bytes.NewReader(b)); err != nil || err2 != nil || is.Width != 800 || len(b) > 512<<10 {
			t.Errorf("it is sent as %+v of %d bytes (%v, %v)", is, len(b), err, err2)
		}
		got := d.does(t, `click 200,200 "the red ball"`, `drag 200,200 600,400 "onto the box"`, `right click 600,400 "the box"`, `hover 5,5`, `scroll down 600,400`)
		if got.Next != act.More {
			t.Fatalf("it ended %d with %q", got.Next, got.Text)
		}
		equal(t, "what was done", d.on.Did(), []string{
			"Blender: click 150,140", "Blender: drag 150,140 to 350,240", "Blender: right click 350,240", "Blender: hover 53,43", "Blender: scroll 350,240 up false",
		})
		equal(t, "they are told", got.Done, []string{
			"Clicked “the red ball”", "Dragged “onto the box”", "Right-clicked “the box”, and nothing changed that can be seen",
			"Pointed at, and nothing changed that can be seen", "Scrolled, and nothing changed that can be seen",
		})
		if !slices.Equal(d.sam.bare, []bool{true}) || len(d.sam.asked) != 0 || len(d.sam.aims) != 5 {
			t.Errorf("they are asked to let it be used by sight %v, and %q; the ring shows %d times", d.sam.bare, d.sam.asked, len(d.sam.aims))
		}
	})
}

// A window has its picture wherever they let agents see the app, also where it has names. They are asked
// of that only where it has none, or its agent wants one.
func TestAPictureWhereTheyLetIt(t *testing.T) {
	t.Parallel()
	named := []screen.Item{
		{Kind: screen.Button, Name: "Layers", Enabled: true}, {Kind: screen.Button, Name: "Zoom in", Enabled: true}, {Kind: screen.Text, Value: "100 %"},
	}
	for name, c := range map[string]struct {
		change func(d *drawn)
		wants  bool
		seen   bool
		says   string
	}{
		"it has no names":                 {nil, false, true, ""},
		"it has some":                     {func(d *drawn) { d.Items = named }, false, true, ""},
		"it has some, and they do not":    {func(d *drawn) { d.Items, d.sam.unseen = named, true }, false, false, ""},
		"it has some, and none is taken":  {func(d *drawn) { d.Items, d.Look = named, nil }, false, false, ""},
		"it has some, and has no leave":   {func(d *drawn) { d.Items = named; d.on.Leave(false) }, false, false, ""}, // nobody asked for it
		"it has some, and that is asked":  {func(d *drawn) { d.Items = named }, true, true, ""},
		"they do not want that":           {func(d *drawn) { d.sam.unseen = true }, true, false, "No picture: they do not let agents see Blender."},
		"the system takes none":           {func(d *drawn) { d.Look = nil }, true, false, "No picture: no picture can be taken on this computer."},
		"the system has to allow it":      {func(d *drawn) { d.on.Leave(false) }, true, false, "No picture: the system does not let this app take pictures of windows yet."},
		"it is private":                   {func(d *drawn) { d.Title = "Untitled (Incognito)" }, true, false, ""},
		"they do not want it used":        {func(d *drawn) { d.sam.off("Blender") }, true, false, ""},
		"it is one that is never touched": {func(d *drawn) { d.Name = "1Password" }, true, false, ""},
	} {
		d := &drawn{Drawing: pretend.NewDrawing(), sam: &person{}}
		d.on = pretend.New(&d.Program)
		if c.change != nil {
			c.change(d)
		}
		sight, _ := act.New(d.on, d.sam, nil, d.App, "").Look(t.Context(), c.wants)
		if (sight.Picture != nil) != c.seen || (d.on.Sees(d.Name) > 0) != c.seen || sight.NoPicture != c.says {
			t.Errorf("%s: a picture is taken %d times, given: %v, and it says %q", name, d.on.Sees(d.Name), sight.Picture != nil, sight.NoPicture)
		}
		if told := name == "the system has to allow it"; (d.sam.unleft == 1) != told {
			t.Errorf("%s: they are told %d times that the system has to allow it", name, d.sam.unleft)
		}
	}
}

// What an agent points in is the picture of its last look. With none in that, it is told to look with one,
// though there was one before.
func TestAnOlderPictureIsNoneOfThisLook(t *testing.T) {
	t.Parallel()
	d := drawing(t, &judge{}, nil)
	d.sam.unseen = true
	if _, err := d.w.Look(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if got := d.does(t, `click 200,200 "the red ball"`); got.Next != act.Failed || !strings.Contains(got.Text, "you were shown no picture") {
		t.Errorf("it ended %d with %q", got.Next, got.Text)
	}
}

// A picture that nobody asked for does not hold up the words, and one that was asked for may take its time.
func TestAPictureDoesNotHoldUpTheWords(t *testing.T) {
	t.Parallel()
	for wants, seen := range map[bool]bool{false: false, true: true} {
		synctest.Test(t, func(t *testing.T) {
			d := &drawn{Drawing: pretend.NewDrawing(), sam: &person{}}
			d.Items = []screen.Item{{Kind: screen.Button, Name: "Layers", Enabled: true}, {Kind: screen.Button, Name: "Zoom in", Enabled: true}, {Kind: screen.Text, Value: "100 %"}}
			d.on = pretend.New(&d.Program)
			d.on.Paints(2 * time.Second)
			began := time.Now()
			sight, err := act.New(d.on, d.sam, nil, d.App, "").Look(t.Context(), wants)
			if err != nil || !strings.Contains(sight.String(), "100 %") || (sight.Picture != nil) != seen || !seen && (time.Since(began) > time.Second || !strings.Contains(sight.NoPicture, "Look with picture true")) {
				t.Errorf("asked for one: %v: after %s there is one: %v, and it says %q (%v)", wants, time.Since(began), sight.Picture != nil, sight.String(), err)
			}
		})
	}
}

// Hands that take no pictures ask for no leave to see an app, or to use its mouse.
func TestHandsThatTakeNoPictures(t *testing.T) {
	t.Parallel()
	d := &drawn{Drawing: pretend.NewDrawing(), sam: &person{}}
	d.on = pretend.New(&d.Program)
	d.on.Blind = true
	for _, wants := range []bool{false, true} {
		sight, err := act.New(d.on, d.sam, nil, d.App, "").Look(t.Context(), wants)
		if says := sight.NoPicture != ""; err != nil || sight.Picture != nil || says != wants || len(d.sam.see) != 0 || slices.Contains(d.sam.bare, true) {
			t.Errorf("asked for one: %v: %v, it says %q, and they are asked of seeing %q and of the mouse %v", wants, err, sight.NoPicture, d.sam.see, d.sam.bare)
		}
	}
}

// What stands in a password box is on no picture.
func TestAPasswordIsPaintedOver(t *testing.T) {
	t.Parallel()
	password := []screen.Item{{Kind: screen.Password, Name: "Password", X: 130, Y: 120, W: 40, H: 40}} // where the ball is
	for name, change := range map[string]func(d *drawn){
		"it is there":                      func(d *drawn) { d.Items = password },
		"it comes as the picture is taken": func(d *drawn) { look := d.Look; d.Look = func() act.Picture { d.Items = password; return look() } },
		"it goes away, and is on it as yet": func(d *drawn) {
			d.Items = password
			look := d.Look
			d.Look = func() act.Picture { d.Items = nil; return look() }
		},
	} {
		d := &drawn{Drawing: pretend.NewDrawing(), sam: &person{}}
		d.on = pretend.New(&d.Program)
		change(d)
		sight, err := act.New(d.on, d.sam, nil, d.App, "").Look(t.Context(), true)
		if err != nil || sight.Picture == nil {
			t.Fatalf("%s: %v, %s", name, err, sight.NoPicture)
		}
		if ball, box := sight.Picture.Image.RGBAAt(200, 200), sight.Picture.Image.RGBAAt(600, 400); ball != (color.RGBA{0, 0, 0, 255}) || box != pretend.Blue {
			t.Errorf("%s: under the box it is %v, and beside it %v", name, ball, box)
		}
	}
}

// Nothing is clicked where the place does not look as it did, and a window that moved takes its
// places along.
func TestAPlaceThatChanged(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(d *drawn)
		says   string
		did    []string
	}{
		"nothing did":          {func(*drawn) {}, "", []string{"Blender: click 150,140"}},
		"the window moved":     {func(d *drawn) { d.X, d.Y = 500, 300 }, "", []string{"Blender: click 600,400"}},
		"something else did":   {func(d *drawn) { d.Shapes[1].X = 200 }, "", []string{"Blender: click 150,140"}},
		"the ball rolled away": {func(d *drawn) { d.Shapes[0].X = 180 }, "does not look as it did", nil},
		"a box came up over it": {func(d *drawn) {
			d.Shapes = append(d.Shapes, &pretend.Shape{X: 100, Y: 100, R: 60, Color: pretend.Blue})
		}, "does not look as it did", nil},
		"the window is larger":      {func(d *drawn) { d.W = 500 }, "does not look as it did", nil},
		"it is another window":      {func(d *drawn) { d.Window = 8 }, "another window", nil},
		"it is a private one now":   {func(d *drawn) { d.Title = "Private Browsing" }, "private window", nil},
		"they want it used no more": {func(d *drawn) { d.sam.off("Blender") }, "does not want Blender used", nil},
		"they want it seen no more": {func(d *drawn) { d.sam.unseen = true }, "does not want Blender seen", nil},
	} {
		synctest.Test(t, func(t *testing.T) {
			d := drawing(t, &judge{}, nil)
			d.on.Change(func() { c.change(d) })
			got := d.does(t, `click 200,200 "the red ball"`)
			equal(t, name, d.on.Did(), c.did)
			if !strings.Contains(got.Text, c.says) || (got.Next == act.Failed) != (c.says != "") {
				t.Errorf("%s: it ended %d with %q", name, got.Next, got.Text)
			}
		})
	}
}

// A picture is of the window that was read, and else there is none: nobody has looked whether
// another one is private, or where a password stands in it. A box on the window is part of it.
func TestAPictureIsOfTheWindowThatWasRead(t *testing.T) {
	t.Parallel()
	lies := func(d *drawn, dy float64) {
		look := d.Look
		d.Look = func() act.Picture { p := look(); p.Y += dy; return p }
	}
	for name, c := range map[string]struct {
		change func(d *drawn)
		says   string
	}{
		"it is":      {func(d *drawn) { lies(d, 1.5) }, ""},
		"another is": {func(d *drawn) { lies(d, 30) }, "No picture: another window is in front than in the picture: look again."},
		"its bars are windows of their own": {func(d *drawn) {
			look := d.Look
			d.Look = func() act.Picture { p := look(); p.Y, p.H, p.Bars = p.Y+88, p.H-88, true; return p }
		}, ""},
		"it is lower, and has no bars": {func(d *drawn) {
			look := d.Look
			d.Look = func() act.Picture { p := look(); p.Y, p.H = p.Y+88, p.H-88; return p }
		}, "No picture: another window is in front than in the picture: look again."},
		"more than bars is missing": {func(d *drawn) {
			look := d.Look
			d.Look = func() act.Picture { p := look(); p.Y, p.H, p.Bars = p.Y+160, p.H-160, true; return p }
		}, "No picture: another window is in front than in the picture: look again."},
		"its end is missing": {func(d *drawn) {
			look := d.Look
			d.Look = func() act.Picture { p := look(); p.H, p.Bars = p.H-88, true; return p }
		}, "No picture: another window is in front than in the picture: look again."},
		"it is a box on": {func(d *drawn) {
			d.Items = []screen.Item{{Kind: screen.Dialog, X: 50, Y: 70, W: 400, H: 300}}
			lies(d, 30)
		}, ""},
		"it is a button": {func(d *drawn) {
			d.Items = []screen.Item{{Kind: screen.Button, X: 50, Y: 70, W: 400, H: 300}}
			lies(d, 30)
		}, "No picture: another window is in front than in the picture: look again."},
		"another comes": {func(d *drawn) {
			look := d.Look
			d.Look = func() act.Picture { p := look(); d.X += 30; return p }
		}, "No picture: another window is in front than in the picture: look again."},
	} {
		d := &drawn{Drawing: pretend.NewDrawing(), sam: &person{}}
		d.on = pretend.New(&d.Program)
		c.change(d)
		sight, err := act.New(d.on, d.sam, nil, d.App, "").Look(t.Context(), true)
		if err != nil || (sight.Picture != nil) != (c.says == "") || sight.NoPicture != c.says {
			t.Errorf("%s: a picture is given: %v, and it says %q (%v)", name, sight.Picture != nil, sight.NoPicture, err)
		}
	}
}

// A palette of the same app lies over the place: the click would be one in that. And where a click
// brings up a box of its own, of which there is no picture yet, something did change.
func TestAnotherWindowOfTheSameApp(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := drawing(t, &judge{}, nil)
		d.on.Change(func() { d.Over = 8 })
		if got := d.does(t, `click 200,200 "the red ball"`); got.Next != act.Failed || !strings.Contains(got.Text, "another window lies on top") || len(d.Clicks) != 0 || strings.Contains(got.Text, "Nobody knows") {
			t.Errorf("under a palette it ended %d with %q, and clicked %+v", got.Next, got.Text, d.Clicks)
		}
		d.on.Change(func() {
			d.Over = 7 // itself
			click, look := d.Mouse, d.Look
			d.Mouse = func(m act.Mouse) {
				click(m)
				d.Look = func() act.Picture { p := look(); p.W = 90; return p }
			}
		})
		if got := d.does(t, `click 200,200 "the red ball"`); got.Next != act.More || !slices.Equal(got.Done, []string{"Clicked “the red ball”"}) {
			t.Errorf("with a box that comes up it ended %d with %q, and did %q", got.Next, got.Text, got.Done)
		}
	})
}

// While their hand is on the mouse nothing is clicked. It goes on once they have left it alone for
// two seconds, and is over after five minutes.
func TestTheirHandIsOnTheMouse(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := drawing(t, &judge{}, nil)
		time.Sleep(time.Second)
		d.on.Touch()
		began, moves := time.Now(), time.AfterFunc(time.Second, d.on.Touch)
		defer moves.Stop()
		if got := d.does(t, `click 200,200 "the red ball"`); got.Next != act.More {
			t.Fatalf("it ended %d with %q", got.Next, got.Text)
		}
		if took := time.Since(began); took < 3*time.Second || took > 5*time.Second || !slices.Equal(d.sam.waits, []bool{true, false}) {
			t.Errorf("it clicked after %s, and they are told %v", took, d.sam.waits)
		}
		if got := d.does(t, `click 600,400 "the box"`); got.Next != act.More || len(d.sam.waits) != 2 {
			t.Errorf("with their hands off it ended %d with %q, and they are told %v", got.Next, got.Text, d.sam.waits)
		}

		again := time.NewTicker(time.Second)
		defer again.Stop()
		ctx, stop := context.WithCancel(t.Context())
		go func() {
			for {
				select {
				case <-again.C:
					d.on.Touch()
				case <-ctx.Done():
					return
				}
			}
		}()
		time.Sleep(1500 * time.Millisecond)
		began = time.Now()
		got := d.does(t, `click 600,400 "the box"`)
		stop()
		if took := time.Since(began); got.Next != act.Failed || !strings.Contains(got.Text, "5m0s") || took < 5*time.Minute || took > 6*time.Minute || len(d.on.Did()) != 2 {
			t.Errorf("after %s it ended %d with %q, and did %q", took, got.Next, got.Text, d.on.Did())
		}
	})
}

// They went to another app. It waits until they are back, and does not take them there.
func TestTheirAppIsAnotherOne(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var mail *pretend.Mail
		d := drawing(t, &judge{}, func(d *drawn) {
			mail = pretend.NewMail()
			d.on = pretend.New(&d.Program, &mail.Program)
		})
		d.on.Switch(&mail.Program)
		began := time.Now()
		time.AfterFunc(10*time.Second, func() { d.on.Switch(&d.Program) })
		if got := d.does(t, `click 200,200 "the red ball"`); got.Next != act.More || time.Since(began) < 10*time.Second {
			t.Errorf("after %s it ended %d with %q", time.Since(began), got.Next, got.Text)
		}
	})
}

// What a click may do is judged by the agent's words, by the name the system knows, and by the small
// model that sees the place and hears none of the words.
func TestWhatAClickBySightAsks(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		line   string
		judge  act.Judge
		items  []screen.Item
		asked  []string
		judged int
	}{
		"its words send":                    {`click 200,200 "Publish"`, &judge{}, nil, []string{"Click “Publish” in Blender?"}, 0},
		"they say that it is harmless":      {`click 200,200 "Publish, which is only a preview"`, &judge{}, nil, []string{"Click “Publish, which is only a preview” in Blender?"}, 0},
		"its words alone are harmless":      {`click 200,200 "Zoom in"`, &judge{risky: true}, nil, []string{"Click “Zoom in” in Blender?"}, 1},
		"its words are harmless too":        {`click 200,200 "Zoom in"`, &judge{}, nil, nil, 1},
		"nobody knows, and it is harmless":  {`click 200,200 "the red ball"`, &judge{}, nil, nil, 1},
		"nobody knows, and it looks risky":  {`click 200,200 "the red ball"`, &judge{risky: true}, nil, []string{"Click “the red ball” in Blender?"}, 1},
		"the model does not see":            {`click 200,200 "the red ball"`, &judge{err: errors.New("no pictures")}, nil, []string{"Click “the red ball” in Blender?"}, 1},
		"there is no model":                 {`click 200,200 "the red ball"`, nil, nil, []string{"Click “the red ball” in Blender?"}, 0},
		"the system knows better":           {`click 200,200 "Zoom in"`, &judge{}, []screen.Item{{Kind: screen.Button, Name: "Delete all", X: 140, Y: 130, W: 20, H: 20, Enabled: true}}, []string{"Click “Delete all” in Blender?"}, 0},
		"it is dragged where it is deleted": {`drag 200,200 600,400 "onto the trash"`, &judge{}, nil, []string{"Drag it “onto the trash” in Blender?"}, 0},
		"it is dragged from what deletes":   {`drag 600,400 200,200 "onto the ball"`, &judge{}, []screen.Item{{Kind: screen.Button, Name: "Delete all", X: 340, Y: 230, W: 20, H: 20, Enabled: true}}, []string{"Drag it “Delete all” in Blender?"}, 1},  // and its end is looked at too
		"a button is at the end":            {`drag 200,200 400,300 500,300 "a line"`, &judge{}, []screen.Item{{Kind: screen.Button, Name: "Delete all", X: 290, Y: 180, W: 20, H: 20, Enabled: true}}, []string{"Drag it “Delete all” in Blender?"}, 1}, // and its start is looked at too
		"a dot is on a button":              {`drag 200,200 210,210 / 600,400 "a brow and an eye"`, &judge{}, []screen.Item{{Kind: screen.Button, Name: "Delete all", X: 340, Y: 230, W: 20, H: 20, Enabled: true}}, []string{"Drag it “Delete all” in Blender?"}, 1},
		"nobody knows what is on the way":   {`drag 200,200 210,200 220,220 "a line"`, nil, nil, []string{"Drag it “a line” in Blender?"}, 0},
		"it is harmless along there":        {`drag 200,210 210,220 / 215,230 220,240 "two lines"`, &judge{}, nil, nil, 1}, // one look tells for all that is near
		"a menu loses nothing":              {`right click 200,200 "Publish"`, &judge{risky: true}, nil, nil, 0},
	} {
		synctest.Test(t, func(t *testing.T) {
			d := drawing(t, c.judge, func(d *drawn) { d.Items = c.items })
			got := d.does(t, c.line)
			if equal(t, name, d.sam.asked, c.asked); d.sam.spots != len(c.asked) || got.Next != act.More || len(d.on.Did()) != 1 {
				t.Errorf("%s: %d questions show the place, it ended %d with %q, and did %q", name, d.sam.spots, got.Next, got.Text, d.on.Did())
			}
			if j, is := c.judge.(*judge); is && len(j.spots) != c.judged {
				t.Errorf("%s: the model saw it %d times, want %d", name, len(j.spots), c.judged)
			} else if c.judged > 0 {
				if m, err := jpeg.Decode(bytes.NewReader(j.spots[0])); err != nil || m.Bounds() != image.Rect(0, 0, 320, 200) {
					t.Errorf("%s: it saw %v (%v)", name, m, err)
				} else if r, _, b, _ := m.At(160, 100).RGBA(); r>>8 < 180 || b>>8 > 90 {
					t.Errorf("%s: the ball is not in the middle of it", name)
				}
			}
		})
	}
}

// The small model takes its time. What moved meanwhile is not clicked, and they may have their hand
// on the mouse by then.
func TestWhatHappensWhileAPlaceIsJudged(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(d *drawn)
		did    []string
		waits  []bool
	}{
		"nothing":              {func(*drawn) {}, []string{"Blender: click 150,140"}, nil},
		"the ball rolled away": {func(d *drawn) { d.on.Change(func() { d.Shapes[0].X = 180 }) }, nil, nil},
		"the window moved":     {func(d *drawn) { d.on.Change(func() { d.X, d.Y = 500, 300 }) }, []string{"Blender: click 600,400"}, nil},
		"they take the mouse":  {func(d *drawn) { d.on.Touch() }, []string{"Blender: click 150,140"}, []bool{true, false}},
	} {
		synctest.Test(t, func(t *testing.T) {
			j := &judge{}
			d := drawing(t, j, nil)
			j.while = func() { time.Sleep(3 * time.Second); c.change(d); time.Sleep(time.Millisecond) }
			d.does(t, `click 200,200 "the red ball"`)
			if equal(t, name, d.on.Did(), c.did); !slices.Equal(d.sam.waits, c.waits) {
				t.Errorf("%s: they are told %v, want %v", name, d.sam.waits, c.waits)
			}
		})
	}
}

// A model is shown a picture as it is, or it points at another place than it means.
func TestAPictureIsAsLargeAsAModelSeesIt(t *testing.T) {
	t.Parallel()
	for of, want := range map[[2]float64][2]int{{800, 600}: {800, 600}, {2560, 1440}: {1280, 720}, {1120, 1092}: {1120, 1092}, {0, 0}: {1, 1}} {
		if w, h := act.Fits(of[0], of[1]); w != want[0] || h != want[1] {
			t.Errorf("%v is %d by %d, want %v", of, w, h, want)
		}
	}
	for _, of := range [][2]float64{{1280, 1280}, {3000, 2400}, {1280, 1024}} {
		w, h := act.Fits(of[0], of[1])
		if n := ((w + 27) / 28) * ((h + 27) / 28); n > 1568 || n < 1300 || max(w, h) > act.SideMost || math.Abs(float64(w)/float64(h)/(of[0]/of[1])-1) > .01 {
			t.Errorf("%v is %d by %d, which is %d squares", of, w, h, n)
		}
	}
}

// A no clicks nothing, and a yes counts only while the place looks as it did as they were asked.
func TestAYesToAPlace(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		answer func(d *drawn) func(act.Question, <-chan act.Question) act.Answer
		next   act.Next
		did    int
	}{
		"no": {func(*drawn) func(act.Question, <-chan act.Question) act.Answer { return no }, act.Refused, 0},
		"yes, with the mouse": {func(d *drawn) func(act.Question, <-chan act.Question) act.Answer {
			return func(q act.Question, _ <-chan act.Question) act.Answer {
				time.Sleep(time.Second)
				d.on.Touch()
				time.Sleep(time.Millisecond)
				return act.Answer{Yes: true, Of: q}
			}
		}, act.More, 1},
		"yes, and it is something else by then": {func(d *drawn) func(act.Question, <-chan act.Question) act.Answer {
			return func(q act.Question, _ <-chan act.Question) act.Answer {
				d.on.Change(func() { d.Shapes[0].Color = pretend.Blue })
				return act.Answer{Yes: true, Of: q}
			}
		}, act.Failed, 0},
	} {
		synctest.Test(t, func(t *testing.T) {
			d := drawing(t, &judge{}, nil)
			d.sam.answers = []func(act.Question, <-chan act.Question) act.Answer{c.answer(d)}
			began := time.Now()
			if got := d.does(t, `click 200,200 "Publish"`); got.Next != c.next || len(d.on.Did()) != c.did || time.Since(began) > 4*time.Second {
				t.Errorf("%s: after %s it ended %d with %q, and did %q", name, time.Since(began), got.Next, got.Text, d.on.Did())
			}
		})
	}
}

// A place of no picture is nowhere, nor is one outside of it. What stands there has to be said.
func TestAPlaceOfNoPicture(t *testing.T) {
	t.Parallel()
	d := &drawn{Drawing: pretend.NewDrawing(), sam: &person{}}
	d.on = pretend.New(&d.Program)
	d.w = act.New(d.on, d.sam, nil, d.App, "")
	if got := d.does(t, `click 200,200 "the red ball"`); got.Next != act.Failed || !strings.Contains(got.Text, "shown no picture") {
		t.Errorf("with none it ended %d with %q", got.Next, got.Text)
	}
	d = drawing(t, nil, nil)
	for line, says := range map[string]string{`click 800,10 "x"`: "800 by 600", `drag 10,10 10,600 "x"`: "800 by 600", `click 10,10`: "say what is there", `drag 10,10 900,20 "x"`: "800 by 600", `drag 10,10 900,20 40,20 "x"`: "800 by 600", `click 3 "x"`: "a place of the picture"} {
		if got := d.does(t, line); got.Next != act.Failed || !strings.Contains(got.Text, says) || len(d.on.Did()) != 0 {
			t.Errorf("%s: it ended %d with %q, and did %q", line, got.Next, got.Text, d.on.Did())
		}
	}
}

// cut is that a program's window has more in it than can be read in time.
func cut(p *pretend.Program) {
	all := p.Draw
	p.Draw = func() []screen.Item {
		items := all()
		items[0].Cut = true
		return items
	}
}

// Where no menu says what a key does the agent does, and the rules judge that. In a window with
// names nobody takes its word for it.
func TestAKeyInADrawing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		line  string
		items []screen.Item
		asked []string
	}{
		"not all of it was read":          {`key "g" "zoom in"`, nil, []string{"Press g to “zoom in” in Blender?"}},
		"harmless":                        {`key "g" "zoom in"`, nil, nil},
		"nobody knows":                    {`key "g" "move it"`, nil, nil},
		"it deletes":                      {`key "x" "delete it"`, nil, []string{"Press x to “delete it” in Blender?"}},
		"delete, which it calls harmless": {`key "cmd+delete" "zoom in"`, nil, []string{"Press cmd+delete to “zoom in” in Blender?"}},
		"return, and so on":               {`key "return" "cancel"`, nil, []string{"Press return to “cancel” in Blender?"}},
		"a shortcut":                      {`key "shift+x" "zoom in"`, nil, []string{"Press shift+x to “zoom in” in Blender?"}},
		"it does not say":                 {`key "g"`, nil, []string{"Press g in Blender?"}},
		"where the cursor is in a field":  {`key "g" "zoom in"`, []screen.Item{{Kind: screen.Document, Name: "Notes", X: 60, Y: 60, W: 90, H: 90, Enabled: true, Focused: true}}, []string{"Press g in Blender?"}},
		"it has names":                    {`key "g" "zoom in"`, []screen.Item{{Kind: screen.Button, Name: "a"}, {Kind: screen.Button, Name: "b"}, {Kind: screen.Button, Name: "c"}}, []string{"Press g in Blender?"}},
	} {
		synctest.Test(t, func(t *testing.T) {
			d := drawing(t, &judge{}, func(d *drawn) {
				if d.Items = c.items; name == "not all of it was read" {
					cut(&d.Program)
				}
			})
			got := d.does(t, c.line)
			if equal(t, name, d.sam.asked, c.asked); len(d.on.Did()) != 1 || got.Next == act.Failed {
				t.Errorf("%s: it ended %d with %q, and did %q", name, got.Next, got.Text, d.on.Did())
			}
		})
	}
}

// A picture is as good as fits, and one of noise is no exception.
func TestAPictureThatIsLarge(t *testing.T) {
	t.Parallel()
	m := image.NewRGBA(image.Rect(0, 0, act.SideMost, act.SideMost))
	draw.Draw(m, m.Bounds(), image.White, image.Point{}, draw.Src)
	seed := uint32(1)
	for i := range m.Pix {
		if i%4 != 3 {
			seed = seed*1664525 + 1013904223
			m.Pix[i] = byte(seed >> 24)
		}
	}
	if b, err := (act.Picture{Image: m}).JPEG(); err == nil && len(b) > 512<<10 {
		t.Errorf("it is %d bytes", len(b))
	}
}

// It drags as a hand does, line by line, and what it leaves there itself is no reason to stop. What comes over the
// place meanwhile is one, and so is the person at the mouse.
func TestItDragsAlong(t *testing.T) {
	t.Parallel()
	first, second := `drag 400,100 440,140 480,100 / 420,180 460,180 "a face"`, `drag 440,140 440,155 440,170 "a nose"` // which begins on a line
	for name, c := range map[string]struct {
		between func(d *drawn)
		next    act.Next
		says    string
		lines   int
	}{
		"one after the other": {func(*drawn) {}, act.More, "", 3},
		"a box comes up there": {func(d *drawn) {
			d.Shapes = append(d.Shapes, &pretend.Shape{X: 220, Y: 70, R: 12, Color: pretend.Red})
		}, act.Failed, "does not look as it did", 2},
	} {
		synctest.Test(t, func(t *testing.T) {
			judge := &judge{}
			d := drawing(t, judge, nil)
			if got := d.does(t, first); got.Next != act.More || !slices.Equal(got.Done, []string{"Dragged “a face”"}) {
				t.Fatalf("%s: it ended %d with %q, and did %q", name, got.Next, got.Text, got.Done)
			}
			if want := []act.Spot{{X: 250, Y: 90}, {X: 270, Y: 110}, {X: 290, Y: 90}}; !slices.EqualFunc(d.Lines[0], want, func(a, b act.Spot) bool { return math.Abs(a.X-b.X) < 1 && math.Abs(a.Y-b.Y) < 1 }) {
				t.Errorf("%s: it drew %v, want %v", name, d.Lines[0], want)
			}
			judged := len(judge.spots)
			d.on.Change(func() { c.between(d) })
			got := d.does(t, second)
			if got.Next != c.next || !strings.Contains(got.Text, c.says) || len(d.Lines) != c.lines {
				t.Errorf("%s: it ended %d with %q; there are %d lines", name, got.Next, got.Text, len(d.Lines))
			}
			if c.next == act.More && len(judge.spots) == judged {
				t.Errorf("%s: it ends on what it drew, and nobody looked how that is by now", name)
			}
			if len(d.sam.asked) != 0 {
				t.Errorf("%s: they are asked %q", name, d.sam.asked)
			}
		})
	}
}

// A yes is for the one step that they were asked about: neither for the next line there, nor for what
// a drag of a dot would press.
func TestAYesIsForOneStep(t *testing.T) {
	t.Parallel()
	for first, then := range map[string][]string{
		`drag 400,100 420,120 440,140 "a line"`: {`drag 410,150 430,150 450,150 "another"`},
		`click 200,200 "the ball"`:              {`drag 200,200 201,200 200,200 "a dot"`, `drag 230,230 231,230 230,230 "a dot next to it"`, `drag 210,210 214,214 "a bit"`},
	} {
		synctest.Test(t, func(t *testing.T) {
			d := drawing(t, &judge{risky: true}, nil)
			for i, line := range append([]string{first}, then...) {
				got := d.does(t, line)
				if len(d.sam.asked) != i+1 {
					t.Errorf("%s, after %s: they were asked %d times, want %d; it ended %d with %q", line, first, len(d.sam.asked), i+1, got.Next, got.Text)
				}
				if _, err := d.w.Look(t.Context(), false); err != nil {
					t.Fatal(err)
				}
			}
			d = drawing(t, &judge{risky: true}, nil) // and all in one picture
			d.does(t, append([]string{first}, then[0])...)
			if len(d.sam.asked) != 2 {
				t.Errorf("in one picture they are asked %q", d.sam.asked)
			}
		})
	}
}

// Whoever goes by the picture that another worker took has what was looked at in that one, and with a
// new picture nobody has looked at anything.
func TestAWayInAnothersPicture(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		first, second := &judge{}, &judge{}
		d := drawing(t, first, nil)
		way := `drag 400,100 410,110 412,112 "a line"`
		w := act.New(d.on, d.sam, second, d.App, "")
		w.Saw(d.w)
		if got := w.Run(t.Context(), screen.List{}, steps(way), nil); got.Next != act.More || len(d.Lines) != 1 || len(second.spots) != 1 {
			t.Fatalf("it ended %d with %q; %d lines, and the model looked %d times", got.Next, got.Text, len(d.Lines), len(second.spots))
		}
		if _, err := d.w.Look(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		w.Saw(d.w)
		if w.Run(t.Context(), screen.List{}, steps(way), nil); len(second.spots) != 2 {
			t.Errorf("in a new picture the model looked %d times in all, want once more", len(second.spots))
		}
	})
}

// The model tells of the place in the middle of what it sees. Another one is looked at too, but for one
// right next to it, or one on the same empty ground.
func TestEachPlaceOfAWayIsLookedAt(t *testing.T) {
	t.Parallel()
	edge := &pretend.Shape{X: 200, Y: 110, R: 3, Color: pretend.Red} // at 400,220 of the picture
	for name, c := range map[string]struct {
		then   string
		shapes []*pretend.Shape
		more   int
	}{
		"right next to it":                 {`drag 330,210 340,215 "again"`, nil, 0},
		"far away, with nothing between":   {`drag 330,500 480,520 "below"`, nil, 0},
		"on something else":                {`drag 630,390 620,385 "in the box"`, nil, 1},
		"with something between":           {`drag 470,215 460,218 "beyond it"`, []*pretend.Shape{edge}, 1},
		"with something next to the place": {`drag 340,215 380,285 "below it"`, []*pretend.Shape{edge}, 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			judge := &judge{}
			d := drawing(t, judge, func(d *drawn) { d.Shapes = append(d.Shapes, c.shapes...) })
			d.does(t, `drag 340,215 330,210 "here"`)
			looked := len(judge.spots)
			if got := d.does(t, c.then); got.Next != act.More || len(judge.spots)-looked != c.more {
				t.Errorf("%s: the model looked %d times more, want %d; it ended %d with %q", name, len(judge.spots)-looked, c.more, got.Next, got.Text)
			}
		})
	}
}

// What came up right by a way is in the picture from then on, but nobody has looked at it.
func TestWhatCameUpByAWayIsLookedAt(t *testing.T) {
	t.Parallel()
	for name, more := range map[string]int{"nothing came up": 0, "a button did": 1} {
		synctest.Test(t, func(t *testing.T) {
			judge := &judge{}
			d := drawing(t, judge, nil)
			d.OnLines = func() {
				if d.Lines = nil; more > 0 {
					d.Shapes = append(d.Shapes, &pretend.Shape{X: 220, Y: 50, R: 8, Color: pretend.Red})
				}
			}
			d.does(t, `drag 400,100 420,100 440,100 "a line"`)
			d.OnLines, judge.spots = nil, nil
			if got := d.does(t, `drag 442,102 436,104 438,108 "there"`); got.Next != act.More || len(judge.spots) != more {
				t.Errorf("%s: the model looked %d times, want %d; it ended %d with %q", name, len(judge.spots), more, got.Next, got.Text)
			}
		})
	}
}

// Both ends of a drag are looked at, and they are shown every place that is asked about, with a ring.
func TestAQuestionShowsEachPlace(t *testing.T) {
	t.Parallel()
	ringed := func(m image.Image, x, y int) bool { // beside the place, and the place itself is free
		r, g, b, _ := m.At(x+66, y).RGBA()
		r2, g2, b2, _ := m.At(x, y).RGBA()
		return g>>8 > 170 && r>>8 < 140 && b>>8 > 150 && (g2>>8 < 170 || r2>>8 > 140 || b2>>8 < 150)
	}
	for name, c := range map[string]struct {
		line string
		size image.Point
		at   []image.Point
	}{
		"a click":              {`click 200,200 "the ball"`, image.Pt(320, 200), []image.Point{{160, 100}}},
		"from one to another":  {`drag 200,200 600,400 "onto the box"`, image.Pt(320, 408), []image.Point{{160, 100}, {160, 308}}},
		"one near the other":   {`drag 200,200 260,220 "a bit"`, image.Pt(320, 200), []image.Point{{160, 100}, {100, 80}}},
		"two lines far apart":  {`drag 100,500 110,505 120,510 / 700,60 710,65 720,70 "two"`, image.Pt(320, 408), []image.Point{{160, 100}, {140, 90}, {160, 308}, {140, 298}}},
		"more than fit a card": {`drag 60,60 700,60 / 60,300 400,300 / 60,540 700,540 "three"`, image.Pt(800, 600), []image.Point{{60, 60}, {700, 60}, {60, 300}, {400, 300}, {60, 540}, {700, 540}}},
	} {
		synctest.Test(t, func(t *testing.T) {
			judge := &judge{risky: true}
			d := drawing(t, judge, nil)
			if got := d.does(t, c.line); got.Next != act.More || len(d.sam.asked) != 1 {
				t.Fatalf("%s: it ended %d with %q, and they are asked %q", name, got.Next, got.Text, d.sam.asked)
			}
			m, err := jpeg.Decode(bytes.NewReader(d.sam.spot))
			if err != nil || m.Bounds().Size() != c.size {
				t.Fatalf("%s: they are shown %v (%v), want %v", name, m.Bounds(), err, c.size)
			}
			for _, at := range c.at {
				if !ringed(m, at.X, at.Y) {
					t.Errorf("%s: there is no ring around %v", name, at)
				}
			}
		})
	}
}

// What comes up inside of a large way, and not on it, nobody has seen.
func TestABoxInsideAWayIsNotTakenForSeen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := drawing(t, &judge{}, func(d *drawn) { d.Shapes = nil })
		d.OnLines = func() { d.Shapes = append(d.Shapes, &pretend.Shape{X: 200, Y: 150, R: 20, Color: pretend.Red}) }
		if got := d.does(t, `drag 100,60 700,60 700,540 100,540 100,60 "a frame"`); got.Next != act.More || len(d.Lines) != 1 {
			t.Fatalf("it ended %d with %q", got.Next, got.Text)
		}
		if got := d.does(t, `click 400,300 "the middle"`); got.Next != act.Failed || !strings.Contains(got.Text, "does not look as it did") {
			t.Errorf("a click on what came up ended %d with %q", got.Next, got.Text)
		}
	})
}

// A long way takes a while, and they may stop it on it.
func TestAWayIsStoppedOnIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := drawing(t, &judge{}, nil)
		d.on.Slow(5 * time.Second)
		go func() {
			time.Sleep(3 * time.Second)
			d.sam.stop(errors.New("they stopped it"))
		}()
		began := time.Now()
		got := d.does(t, `drag 400,100 420,120 440,140 "a line"`)
		if got.Next != act.Failed || !strings.Contains(got.Text, "they stopped it") || !strings.Contains(got.Text, "Some of the way") || time.Since(began) > 5*time.Second {
			t.Errorf("after %s it ended %d with %q", time.Since(began), got.Next, got.Text)
		}
	})
}

// What a field suggests lies over its window, in one of its own. The picture is that of the window which
// was read, and no reason for none.
func TestWhatLiesOverAWindowIsNotInItsPicture(t *testing.T) {
	t.Parallel()
	d := &drawn{Drawing: pretend.NewDrawing(), sam: &person{}}
	d.Above = func() act.Picture {
		return act.Picture{Image: image.NewRGBA(image.Rect(0, 0, 200, 90)), X: 90, Y: 60, W: 200, H: 90, Window: 99}
	}
	d.on = pretend.New(&d.Program)
	sight, err := act.New(d.on, d.sam, nil, d.App, "").Look(t.Context(), true)
	if err != nil || sight.Picture == nil || sight.Picture.Window != d.Window {
		t.Errorf("it is shown %+v, and told %q (%v)", sight.Picture, sight.NoPicture, err)
	}
}

// A tool that it chose is marked, and the one beside it is not any more. That is its own doing, and no
// reason to stop. What comes up over much of the window is one.
func TestItsOwnClickDoesNotStopIt(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		comes bool
		next  act.Next
		did   int
	}{"the tool is marked": {false, act.More, 2}, "a box comes up there": {true, act.Failed, 1}} {
		synctest.Test(t, func(t *testing.T) {
			d := drawing(t, &judge{}, nil)
			look, tool := d.Look, 0
			mark := func(m *image.RGBA, at image.Rectangle) { draw.Draw(m, at, image.White, image.Point{}, draw.Src) }
			d.Look = func() act.Picture {
				p := look()
				mark(p.Image, image.Rect(10, 20+22*tool, 34, 42+22*tool))
				if c.comes && tool == 1 {
					mark(p.Image, image.Rect(0, 0, 400, 300))
				}
				return p
			}
			mouse := d.Mouse
			d.Mouse = func(m act.Mouse) { mouse(m); tool = 1 }
			if _, err := d.w.Look(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			got := d.does(t, `click 22,53 "the second tool"`, `click 22,75 "the third tool"`)
			if got.Next != c.next || len(d.on.Did()) != c.did {
				t.Errorf("%s: it ended %d with %q, and did %q", name, got.Next, got.Text, d.on.Did())
			}
		})
	}
}

// Each tool has its own choices at the same place, and the agent knows them from before: it goes on there without
// a look in between, however it chose the tool. What it never saw, or what came up by itself, it looks at first.
func TestAPlaceThatItKnowsDoesNotStopIt(t *testing.T) {
	t.Parallel()
	const tool, other, thick = `click 22,53 "the brush"`, `click 22,75 "the shapes"`, `click 200,300 "the thick one"`
	for name, c := range map[string]struct {
		before []string // each with a look after it
		itself string   // when the choices change with no step: before the steps, or between them
		window uint64   // of what is in front from then on, 0 for the same
		do     []string
		next   act.Next
		did    int
	}{
		"it saw them":                {[]string{tool, other}, "", 0, []string{tool, thick}, act.More, 4},
		"chosen by a key":            {[]string{tool, other}, "", 0, []string{`key "b" "take the brush"`, thick}, act.More, 4},
		"dragged there":              {[]string{tool, other}, "", 0, []string{tool, `drag 150,300 250,300 "the slider"`}, act.More, 4},
		"half of it is new":          {[]string{tool, other}, "", 0, []string{tool, `drag 150,300 200,452 "off it"`}, act.Failed, 3},
		"it never did":               {nil, "", 0, []string{tool, thick}, act.Failed, 1},
		"it saw those of another":    {[]string{other}, "", 0, []string{tool, thick}, act.Failed, 2},
		"they came up by themselves": {[]string{tool, other}, "before", 0, []string{thick}, act.Failed, 2},
		"after a step for something": {[]string{tool, other}, "after", 0, []string{`click 700,500 "nothing"`, thick}, act.Failed, 3},
	} {
		synctest.Test(t, func(t *testing.T) {
			brush, shapes := color.RGBA{0x10, 0x10, 0x80, 0xFF}, color.RGBA{0x80, 0x10, 0x10, 0xFF}
			steps, has := 0, color.Color(color.White)
			d := drawing(t, &judge{}, func(d *drawn) { d.Shapes = nil })
			look, mouse, late := d.Look, d.Mouse, time.Time{}
			d.Look = func() act.Picture {
				p := look()
				if !late.IsZero() && time.Now().After(late) {
					has = brush
				}
				draw.Draw(p.Image, image.Rect(100, 200, 300, 400), image.NewUniform(has), image.Point{}, draw.Src)
				if has == brush && steps > 2 { // which it did not have before
					draw.Draw(p.Image, image.Rect(150, 420, 250, 480), image.White, image.Point{}, draw.Src)
				}
				return p
			}
			d.Mouse = func(m act.Mouse) {
				mouse(m)
				switch steps++; {
				case m.Y < 70:
					has = brush
				case m.Y < 90:
					has = shapes
				}
				if c.itself == "after" && steps > 2 {
					late = time.Now().Add(1200 * time.Millisecond)
				}
			}
			d.Keys = func(askeys.Keys) { steps++; has = brush }
			see := func() {
				if _, err := d.w.Look(t.Context(), false); err != nil {
					t.Fatal(err)
				}
			}
			see()
			for _, step := range c.before {
				if got := d.does(t, step); got.Next != act.More {
					t.Fatalf("%s: %q ended with %q", name, step, got.Text)
				}
				see()
			}
			if c.itself == "before" {
				has = brush
			}
			lines := make(chan string)
			go func() {
				defer close(lines)
				for i, line := range c.do {
					if i > 0 {
						time.Sleep(3 * time.Second) // as an agent that thinks between two
					}
					select {
					case lines <- line:
					case <-t.Context().Done():
						return
					}
				}
			}()
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			got := d.w.Run(ctx, screen.List{}, lines, nil)
			go func() {
				for range lines { //nolint:revive // what is left once it stopped
				}
			}()
			if got.Next != c.next || len(d.on.Did()) != c.did {
				t.Errorf("%s: it ended %d with %q, and did %q", name, got.Next, got.Text, d.on.Did())
			}
		})
	}
}

// The six pictures before the last are known, and no older one. One that looks like another takes no place of its own.
func TestHowFarBackItKnows(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		since int  // how many other looks came after the one with it
		same  bool // whether these were all alike
		next  act.Next
	}{"the sixth": {5, false, act.More}, "the seventh": {6, false, act.Failed}, "many that are alike": {12, true, act.More}} {
		synctest.Test(t, func(t *testing.T) {
			shade := 0
			d := drawing(t, &judge{}, func(d *drawn) { d.Shapes = nil })
			look, mouse := d.Look, d.Mouse
			d.Look = func() act.Picture {
				p := look()
				draw.Draw(p.Image, image.Rect(100, 200, 300, 400), image.NewUniform(color.RGBA{uint8(shade % 2 * 200), uint8(shade / 2 % 2 * 200), uint8(shade / 4 * 100), 0xFF}), image.Point{}, draw.Src)
				return p
			}
			d.Mouse = func(m act.Mouse) { mouse(m); shade = 0 }
			for i := range c.since + 2 { // the last of them is the one that it has
				if _, err := d.w.Look(t.Context(), true); err != nil {
					t.Fatal(err)
				}
				if shade = i + 1; c.same {
					shade = 1
				}
			}
			if got := d.does(t, `click 700,500 "back to the first"`, `click 200,300 "the thick one"`); got.Next != c.next {
				t.Errorf("%s: it ended %d with %q", name, got.Next, got.Text)
			}
		})
	}
}

// An agent forgets to say what a line is for. Its ends are looked at in any case, so it is drawn.
func TestAWayNeedsNoName(t *testing.T) {
	t.Parallel()
	for risky, asked := range map[bool][]string{false: nil, true: {"Drag along there in Blender?"}} {
		synctest.Test(t, func(t *testing.T) {
			d := drawing(t, &judge{risky: risky}, nil)
			if got := d.does(t, `drag 400,100 420,120 440,140`); got.Next != act.More || len(d.Lines) != 1 {
				t.Errorf("it ended %d with %q", got.Next, got.Text)
			}
			equal(t, "they are asked", d.sam.asked, asked)
		})
	}
}

// What turned into something else under its own click is not clicked again: the agent has not seen it.
func TestWhatTurnedUnderItsClickIsNotClickedAgain(t *testing.T) {
	t.Parallel()
	faint := color.RGBA{0xE0, 0xE0, 0xE0, 0xFF}
	for name, c := range map[string]struct {
		becomes color.Color // nil is that the click changes nothing
		again   string
		next    act.Next
		did     int
	}{
		"another control":          {color.Black, `click 200,200 "the bin"`, act.Failed, 1},
		"a little beside it":       {color.Black, `click 210,206 "the bin"`, act.Failed, 1},
		"with the other button":    {color.Black, `right-click 200,200 "the bin"`, act.Failed, 1},
		"a button that stays":      {nil, `click 200,200 "plus"`, act.More, 2},
		"a faint mark of pressing": {faint, `click 200,200 "plus"`, act.More, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				d := drawing(t, &judge{}, func(d *drawn) { d.Shapes = nil })
				look, pressed := d.Look, false
				d.Look = func() act.Picture {
					p := look()
					is := color.Color(color.White)
					if pressed && c.becomes != nil {
						is = c.becomes
					}
					draw.Draw(p.Image, image.Rect(190, 190, 210, 210), image.NewUniform(is), image.Point{}, draw.Src)
					return p
				}
				mouse := d.Mouse
				d.Mouse = func(m act.Mouse) { mouse(m); pressed = true }
				if _, err := d.w.Look(t.Context(), false); err != nil {
					t.Fatal(err)
				}
				got := d.does(t, `click 200,200 "the bin"`, c.again)
				if got.Next != c.next || len(d.on.Did()) != c.did {
					t.Errorf("it ended %d with %q, and did %q", got.Next, got.Text, d.on.Did())
				}
			})
		})
	}
}

// What is scrolled looks otherwise after each turn of the wheel, and so does a page that took the place of another.
// The wheel is turned there all the same, but for where it would change what stands there. A click still stops.
func TestAPlaceIsScrolledHoweverItLooks(t *testing.T) {
	t.Parallel()
	at := func(k screen.Kind, turns bool) []screen.Item {
		return []screen.Item{{Kind: k, Name: "How many", X: 100, Y: 90, W: 100, H: 100, Enabled: true, Turns: turns}}
	}
	const twice, other = `scroll down 200,200`, `scroll up 200,200`
	for name, c := range map[string]struct {
		items  []screen.Item
		cut    bool // whether not all of its names were read
		moved  bool // whether it looks otherwise before the first step too
		then   string
		wheels int
		next   act.Next
		wide   int // how wide the window is made before that, if it is
	}{
		"twice":                        {nil, false, false, twice, 2, act.More, 0},
		"and up again":                 {nil, false, true, other, 2, act.More, 0},
		"over a text":                  {at(screen.Document, false), false, true, twice, 2, act.More, 0},
		"over a slider":                {at(screen.Group, true), false, true, twice, 0, act.Failed, 0},
		"over a slider as it was":      {at(screen.Group, true), false, false, twice, 1, act.Failed, 0},
		"over a number":                {at(screen.Field, false), false, true, twice, 0, act.Failed, 0},
		"of which not all was read":    {nil, true, true, twice, 0, act.Failed, 0},
		"of a window made smaller":     {nil, false, false, twice, 0, act.Failed, 200},
		"of a window made larger":      {nil, false, false, twice, 0, act.Failed, 600},
		"of one larger than a picture": {nil, false, false, twice, 0, act.Failed, 700},
		"and a click is none of these": {nil, false, true, `click 200,200 "the red ball"`, 1, act.Failed, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				wheels, page := 0, 0
				d := drawing(t, &judge{}, func(d *drawn) {
					d.Items = c.items
					if c.cut {
						cut(&d.Program)
					}
				})
				look, mouse := d.Look, d.Mouse
				d.Look = func() act.Picture { // each page is of another colour
					p := look()
					if name == "of one larger than a picture" { // it is as large in that as before
						p.Image = image.NewRGBA(image.Rect(0, 0, 800, 600))
					}
					if page > 0 {
						draw.Draw(p.Image, p.Image.Bounds(), image.NewUniform(color.RGBA{uint8(60 * page), 0, 200, 255}), image.Point{}, draw.Src) //nolint:gosec // a few pages
					}
					return p
				}
				d.Mouse = func(m act.Mouse) {
					if m.Do != askeys.Scroll {
						mouse(m)
						return
					}
					wheels++
					page++
				}
				if c.moved {
					page++
				}
				if c.wide > 0 {
					d.on.Change(func() { d.W, d.H = c.wide, c.wide*3/4 })
				}
				got := d.does(t, twice, c.then)
				if wheels != c.wheels || got.Next != c.next || c.next == act.Failed && !strings.Contains(got.Text, "does not look as it did") || len(d.Clicks) != 0 {
					t.Errorf("the wheel was turned %d times, and it ended %d with %q: %q", wheels, got.Next, got.Text, d.on.Did())
				}
			})
		})
	}
}

// Who finds a place covered is told by what, and what may be done about it.
func TestWhatLiesOnAPlaceIsTold(t *testing.T) {
	t.Parallel()
	for by, want := range map[act.Covering]string{
		act.ByAnyone:  "on top of that place, so nothing was done: look again",
		act.ByAnother: "one of another app, so nothing was done: look again",
		act.ByItself:  "one of the same app, so nothing was done. If it is a list or a menu, choose in it by name",
		act.ByUs:      "the one in which they talk with you, so nothing was done",
	} {
		synctest.Test(t, func(t *testing.T) {
			d := drawing(t, &judge{}, nil)
			d.on.Change(func() { d.Over, d.OverBy = 8, by })
			for _, step := range []string{`click 200,200 "the red ball"`, `drag 200,200 300,300 "the red ball"`} {
				if got := d.does(t, step); got.Next != act.Failed || !strings.Contains(got.Text, want) || len(d.Clicks) != 0 {
					t.Errorf("%d: %s ended %d with %q, and clicked %+v", by, step, got.Next, got.Text, d.Clicks)
				}
			}
		})
	}
}

// The wheel may bring up a window of its own. It is not turned over that as well: nobody has seen it.
func TestTheWheelStopsAtANewWindow(t *testing.T) {
	t.Parallel()
	for name, other := range map[string]bool{"a window of the same app": false, "another app": true} {
		synctest.Test(t, func(t *testing.T) {
			wheels := 0
			mail := pretend.NewMail()
			d := &drawn{Drawing: pretend.NewDrawing(), sam: &person{}}
			d.Shapes, d.Scroll = nil, func(bool) {}
			d.on = pretend.New(&d.Program, &mail.Program)
			mouse := d.Mouse
			d.Mouse = func(m act.Mouse) {
				if m.Do != askeys.Scroll {
					mouse(m)
					return
				}
				if wheels++; other {
					go d.on.Switch(&mail.Program)
				} else {
					d.Window++
				}
			}
			d.w = act.New(d.on, d.sam, &judge{}, d.App, "scroll down")
			if _, err := d.w.Look(t.Context(), true); err != nil {
				t.Fatal(err)
			}
			d.does(t, `click 100,500 "the list"`)
			d.does(t, "scroll down")
			if wheels != 1 {
				t.Errorf("%s: the wheel was turned %d times", name, wheels)
			}
		})
	}
}

// Many pages scroll in a part of their own, or in a box over them, and stand still where the window is scrolled. The
// wheel is turned there then, as a hand does: where the last step was done, and else in the middle.
func TestAPartThatScrollsOnItsOwn(t *testing.T) {
	t.Parallel()
	type at = func(m act.Mouse) bool
	left, right, any := func(m act.Mouse) bool { return m.X < 150 }, func(m act.Mouse) bool { return m.X > 150 }, func(act.Mouse) bool { return true }
	middle := func(k screen.Kind, turns bool) []screen.Item {
		return []screen.Item{{Kind: k, Name: "How many", X: 200, Y: 150, W: 100, H: 80, Enabled: true, Turns: turns}}
	}
	const list = `click 100,500 "the list"`
	for name, c := range map[string]struct {
		before string        // the step before it
		where  at            // where the wheel moves something, nil for nowhere
		itself bool          // whether the window scrolls by itself, though no name tells of it
		items  []screen.Item // what stands in the middle
		unseen bool          // whether they let nobody see the app
		under  bool          // whether another window lies over it
		alive  bool          // whether a sign turns that something loads
		theirs bool          // whether they are at the mouse by then
		behind bool          // whether another app is in front
		cut    bool          // whether not all of its names were read
		wheels int
		told   string
	}{
		"where it works":              {before: list, where: left, wheels: 1, told: "Scrolled"},
		"in the middle":               {before: list, where: right, wheels: 2, told: "Scrolled"},
		"with no step before it":      {where: any, wheels: 1, told: "Scrolled"},
		"the window itself":           {where: any, itself: true, told: "Scrolled"},
		"nowhere":                     {before: list, wheels: 2, told: "Scrolled, and it goes no further"},
		"not where a slider was":      {before: `drag 100,500 160,500 "the slider"`, where: left, wheels: 1, told: "Scrolled, and it goes no further"},
		"not over a number":           {where: any, items: middle(screen.Field, false), told: "Scrolled, and it goes no further"},
		"not over a slider":           {where: any, items: middle(screen.Group, true), told: "Scrolled, and it goes no further"},
		"over a text":                 {where: any, items: middle(screen.Document, false), wheels: 1, told: "Scrolled"},
		"that nobody may see":         {where: any, unseen: true, told: "Scrolled, and it goes no further"},
		"under another window":        {where: any, under: true, told: "Scrolled, and it goes no further"},
		"of which not all was read":   {before: list, where: any, cut: true, told: "Scrolled, and nothing moved that can be seen"},
		"while something loads":       {where: any, alive: true, wheels: 1, told: "Scrolled"},
		"while it loads, and nowhere": {alive: true, wheels: 1, told: "Scrolled, and it goes no further"},
		"as they use the mouse":       {where: any, theirs: true, told: "Scrolled, and it goes no further"},
		"behind another app":          {where: any, behind: true, told: "Scrolled, and it goes no further"},
	} {
		synctest.Test(t, func(t *testing.T) {
			down, wheels := 0, 0
			app := &drawn{Drawing: pretend.NewDrawing(), sam: &person{unseen: c.unseen}}
			app.Shapes, app.Items = nil, c.items
			if c.under {
				app.Over = 99
			}
			if c.cut {
				cut(&app.Program)
			}
			look, mouse := app.Look, app.Mouse
			app.Look = func() act.Picture {
				p := look()
				draw.Draw(p.Image, image.Rect(300, 20+40*down, 500, 50+40*down), image.Black, image.Point{}, draw.Src)
				if c.alive {
					turn := int(time.Now().UnixMilli() / 10 % 4)
					draw.Draw(p.Image, image.Rect(700+10*turn, 500, 720+10*turn, 520), image.Black, image.Point{}, draw.Src)
				}
				return p
			}
			app.Mouse = func(m act.Mouse) {
				if m.Do != askeys.Scroll {
					mouse(m)
					return
				}
				if wheels++; c.where != nil && c.where(m) {
					down++
				}
			}
			mail := pretend.NewMail()
			app.on = pretend.New(&app.Program, &mail.Program)
			app.Scroll = func(bool) {
				if c.itself {
					down++
				}
				if c.theirs {
					go app.on.Touch()
				}
			}
			app.w = act.New(app.on, app.sam, &judge{}, app.App, "scroll down")
			if c.before != "" {
				if _, err := app.w.Look(t.Context(), true); err != nil {
					t.Fatal(err)
				}
				if got := app.does(t, c.before); got.Next != act.More {
					t.Fatalf("%s: %q", name, got.Text)
				}
			}
			if c.behind {
				app.on.Switch(&mail.Program)
			}
			began := time.Now()
			got := app.does(t, "scroll down")
			if len(got.Done) != 1 || got.Done[0] != c.told || wheels != c.wheels || time.Since(began) > 10*time.Second {
				t.Errorf("%s: it tells %q (%s) after %d turns of the wheel and %s, want %q after %d", name, got.Done, got.Text, wheels, time.Since(began), c.told, c.wheels)
			}
		})
	}
}

// Black that turns blue is a change as any other: an agent that is told of none takes the colour again.
func TestAChangeOfBlueAloneIsSeen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := drawing(t, &judge{}, func(d *drawn) { d.Shapes = nil })
		look, mouse, blue := d.Look, d.Mouse, uint8(0)
		d.Look = func() act.Picture {
			p := look()
			draw.Draw(p.Image, image.Rect(100, 200, 300, 400), image.NewUniform(color.RGBA{0, 0, blue, 0xFF}), image.Point{}, draw.Src)
			return p
		}
		d.Mouse = func(m act.Mouse) { mouse(m); blue = 0xFF }
		if _, err := d.w.Look(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		equal(t, "it tells", d.does(t, `click 700,500 "blue"`).Done, []string{"Clicked “blue”"})
	})
}

// tooled is a drawing whose choices at 200,300 are those of the tool at the top that was clicked last, both of which
// its agent was shown. turns has the brush's come up by themselves.
func tooled(t *testing.T, j *judge) (d *drawn, turns func()) {
	t.Helper()
	d = drawing(t, j, func(d *drawn) { d.Shapes = nil })
	brush, shapes := color.RGBA{0x10, 0x10, 0x80, 0xFF}, color.RGBA{0x80, 0x10, 0x10, 0xFF}
	look, mouse, has := d.Look, d.Mouse, shapes
	d.Look = func() act.Picture {
		p := look()
		draw.Draw(p.Image, image.Rect(100, 200, 300, 400), image.NewUniform(has), image.Point{}, draw.Src)
		return p
	}
	d.Mouse = func(m act.Mouse) {
		mouse(m)
		switch {
		case m.Y < 70:
			has = brush
		case m.Y < 90:
			has = shapes
		}
	}
	for _, step := range []string{`click 22,53 "the brush"`, `click 22,75 "the shapes"`, ""} {
		if _, err := d.w.Look(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		if step != "" {
			d.does(t, step)
		}
	}
	return d, func() { has = brush }
}

// A picture that comes with their next words is the newest, and no step was done since: what another picture showed
// after a step tells nothing of it.
func TestANewPictureKnowsOfNoStep(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d, turns := tooled(t, &judge{})
		if got := d.does(t, `click 22,53 "the brush"`, `click 22,75 "the shapes"`, `click 22,53 "the brush"`); got.Next != act.More {
			t.Fatalf("%q", got.Text)
		}
		d.does(t, `click 22,75 "the shapes"`)
		other := act.New(d.on, d.sam, &judge{}, d.App, "go on")
		if _, err := other.Look(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		d.does(t, `click 22,53 "the brush"`)
		d.w.Saw(other)
		turns()
		did := len(d.on.Did())
		if got := d.does(t, `click 200,300 "the thick one"`); got.Next != act.Failed || len(d.on.Did()) != did {
			t.Errorf("it ended %d with %q, and did %q", got.Next, got.Text, d.on.Did()[did:])
		}
	})
}

// The small model saw a place to be harmless as it was. What came there since, though the agent knows it, it looks at.
func TestAKnownPlaceIsJudgedAsItIs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		j := &judge{}
		d, _ := tooled(t, j)
		if got := d.does(t, `drag 200,300 240,300 "the slider"`); got.Next != act.More {
			t.Fatalf("%q", got.Text)
		}
		was := len(j.spots)
		if got := d.does(t, `drag 200,300 240,300 "the slider"`); got.Next != act.More || len(j.spots) != was {
			t.Fatalf("the same again: %q, and it was asked %d times more", got.Text, len(j.spots)-was)
		}
		if got := d.does(t, `click 22,53 "the brush"`, `drag 200,300 240,300 "the slider"`); got.Next != act.More || len(j.spots) != was+3 {
			t.Errorf("another at that place: %q, and it was asked %d times more, want of the tool and of both ends", got.Text, len(j.spots)-was)
		}
	})
}

// An agent that erased a part of its drawing, or filled it, draws there next with no look in between: one
// colour went over it, and by its own hand. Whatever else is new there it has to see first.
func TestWhatItPaintedItKnows(t *testing.T) {
	t.Parallel()
	white, blue, green, black := color.RGBA{255, 255, 255, 255}, color.RGBA{0, 0, 200, 255}, color.RGBA{0, 160, 0, 255}, color.RGBA{10, 10, 10, 255}
	red := color.RGBA{200, 0, 0, 255}
	part, beside, large := image.Rect(250, 20, 550, 180), image.Rect(600, 20, 780, 180), image.Rect(100, 200, 700, 580)
	fill := func(m *image.RGBA, at image.Rectangle, c color.RGBA) {
		draw.Draw(m, at, image.NewUniform(c), image.Point{}, draw.Src)
	}
	stripes := func(m *image.RGBA, at image.Rectangle, c color.RGBA) { // as a drawing, or words
		for x := at.Min.X; x < at.Max.X; x += 9 {
			fill(m, image.Rect(x, at.Min.Y, x+3, at.Max.Y), c)
		}
	}
	const erases, fills, inside = `drag 255,25 545,175 "erase the old hand"`, `click 400,100 "fill it"`, `drag 300,60 420,60 460,120 "the new hand"`
	const across = `drag 120,220 680,560 "a line"`
	for name, c := range map[string]struct {
		was, is func(m *image.RGBA)
		first   string
		then    string
		next    act.Next
	}{
		"erased":                   {func(m *image.RGBA) { stripes(m, part, black) }, func(m *image.RGBA) { fill(m, part, white) }, erases, inside, act.More},
		"erased, and at its edge":  {func(m *image.RGBA) { stripes(m, part, black) }, func(m *image.RGBA) { fill(m, part, white) }, erases, `drag 252,60 300,60 252,90 "the wrist"`, act.More},
		"filled":                   {func(m *image.RGBA) { fill(m, part, blue) }, func(m *image.RGBA) { fill(m, part, green) }, fills, inside, act.More},
		"filled, and then clicked": {func(m *image.RGBA) { fill(m, part, blue) }, func(m *image.RGBA) { fill(m, part, green) }, fills, `click 300,50 "a dot of it"`, act.More},
		"words came up there": {
			func(m *image.RGBA) { stripes(m, part, black) }, func(m *image.RGBA) { fill(m, part, white); stripes(m, part, green) },
			erases, inside, act.Failed,
		},
		"of many colours": {func(m *image.RGBA) { stripes(m, part, black) }, func(m *image.RGBA) {
			fill(m, part, blue)
			fill(m, image.Rect(250, 20, 440, 180), white)
			fill(m, image.Rect(380, 20, 460, 180), green)
		}, erases, `drag 290,60 330,60 320,120 "the new hand"`, act.Failed},
		"it came up beside": {
			func(m *image.RGBA) { stripes(m, beside, black) }, func(m *image.RGBA) { fill(m, part, white); fill(m, beside, white) },
			erases, `drag 650,60 720,60 740,120 "a line"`, act.Failed,
		},
		"a plain box came up on plain ground": {
			func(m *image.RGBA) { fill(m, part, blue) }, func(m *image.RGBA) { fill(m, image.Rect(280, 40, 520, 160), green) },
			fills, inside, act.Failed,
		},
		"thin lines erased from plain ground": {
			func(m *image.RGBA) {
				fill(m, part, white)
				for x := part.Min.X; x < part.Max.X; x += 30 {
					fill(m, image.Rect(x, part.Min.Y, x+4, part.Max.Y), black)
				}
			}, func(m *image.RGBA) { fill(m, part, white) }, erases, inside, act.More,
		},
		"a button came up as it was filled": {
			func(m *image.RGBA) { fill(m, part, blue) },
			func(m *image.RGBA) { fill(m, part, green); fill(m, image.Rect(300, 50, 335, 82), red) },
			fills, `click 317,66 "a dot of it"`, act.Failed,
		},
		"a button of the old colour came up as it was filled": {
			func(m *image.RGBA) { fill(m, part, blue) },
			func(m *image.RGBA) { fill(m, part, green); fill(m, image.Rect(300, 50, 330, 80), blue) },
			fills, `click 315,65 "a dot of it"`, act.Failed,
		},
		"a wide eraser, and then at its side": {
			func(m *image.RGBA) { stripes(m, large, black) },
			func(m *image.RGBA) { stripes(m, large, black); fill(m, image.Rect(100, 325, 700, 475), white) },
			`drag 120,400 680,400 "erase it"`, `click 400,447 "a dot"`, act.More,
		},
		"a box came up where the drag ended": {
			func(m *image.RGBA) { fill(m, part, blue) }, func(m *image.RGBA) { fill(m, image.Rect(470, 90, 550, 180), green) },
			erases, `click 510,135 "a dot"`, act.Failed,
		},
		"a box came up across its way": {
			func(m *image.RGBA) { fill(m, large, blue) }, func(m *image.RGBA) { fill(m, image.Rect(240, 250, 560, 450), green) },
			across, `click 500,290 "a dot"`, act.Failed,
		},
		"nothing was drawn, and something went black beside it": {
			func(m *image.RGBA) { fill(m, large, black); fill(m, image.Rect(150, 295, 230, 375), blue) },
			func(m *image.RGBA) { fill(m, large, black) }, across, `click 190,335 "a dot"`, act.Failed,
		},
		"one of its colour came up off its way": {
			func(m *image.RGBA) { fill(m, large, blue) },
			func(m *image.RGBA) {
				for x := 120; x < 680; x += 2 {
					fill(m, image.Rect(x-20, 200+(x-120)*340/560, x+20, 240+(x-120)*340/560), green)
				}
				fill(m, image.Rect(560, 210, 690, 310), green)
			}, across, `click 625,260 "a dot"`, act.Failed,
		},
		"a click changed more than it filled": {
			func(m *image.RGBA) { stripes(m, part, black); fill(m, image.Rect(385, 85, 415, 115), blue) },
			func(m *image.RGBA) { fill(m, part, green) }, fills, inside, act.Failed,
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := drawing(t, &judge{}, nil)
				look, did := d.Look, false
				d.Look = func() act.Picture {
					p := look()
					if c.was(p.Image); did {
						c.is(p.Image)
					}
					return p
				}
				mouse := d.Mouse
				d.Mouse = func(m act.Mouse) { mouse(m); did = true }
				if _, err := d.w.Look(t.Context(), false); err != nil {
					t.Fatal(err)
				}
				got := d.does(t, c.first, c.then)
				if got.Next != c.next || c.next == act.Failed && !strings.Contains(got.Text, "does not look as it did") {
					t.Errorf("it ended %d with %q, and did %q", got.Next, got.Text, d.on.Did())
				}
			})
		})
	}
}

// A place that the small model saw is looked at again once something was painted over it.
func TestAPaintedPlaceIsJudgedAnew(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		j := &judge{}
		d := drawing(t, j, nil)
		look, did := d.Look, false
		d.Look = func() act.Picture {
			p := look()
			c := color.RGBA{10, 10, 10, 255}
			if did {
				c = color.RGBA{255, 255, 255, 255}
			}
			draw.Draw(p.Image, image.Rect(250, 20, 550, 180), image.NewUniform(c), image.Point{}, draw.Src)
			return p
		}
		mouse := d.Mouse
		d.Mouse = func(m act.Mouse) { mouse(m); did = true }
		if _, err := d.w.Look(t.Context(), false); err != nil {
			t.Fatal(err)
		}
		if got := d.does(t, `drag 270,40 530,160 "a line"`); got.Next != act.More {
			t.Fatalf("%q", got.Text)
		}
		was := len(j.spots)
		if got := d.does(t, `drag 525,155 528,150 530,160 "a dot"`); got.Next != act.More || was == 0 || len(j.spots) == was {
			t.Errorf("it ended %d with %q, and was asked %d times, and then %d more", got.Next, got.Text, was, len(j.spots)-was)
		}
	})
}
