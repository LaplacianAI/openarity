// Package pretend is a computer that is not there. Its apps are drawn from
// what they hold, and change as real ones do when they are worked: a moment
// later. What thinks is tried on it whole, on any system, with nothing to
// break and nobody's mail to send. Only tests import it.
package pretend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// Program is an app: what its window shows, and what comes of working it. One
// that does not say what comes of something changes nothing.
type Program struct {
	act.App
	// Takes is how long it is until the window shows what was done.
	Takes time.Duration
	// Draw is the window as it is now; nil is none.
	Draw  func() []screen.Item
	Menus screen.Menus

	Press  func(it screen.Item)
	Open   func(it screen.Item)
	Write  func(field screen.Item, text string)
	Blank  func(field screen.Item) bool          // whether what it shows is a hint; nil is no
	Return func(field screen.Item, k steps.Keys) // Return in a field, alone or with others held down
	Keys   func(k steps.Keys)
	Scroll func(up bool)
	Back   func()
	Go     func(address string)
	Page   func() act.Page

	// Look paints the window as it is now, in a picture of its size; nil is a system that
	// takes none. Mouse is what comes of the mouse there.
	Look  func() act.Picture
	Mouse func(m act.Mouse)
	// Over is a window that lies on top of it, also one of its own: that gets each click.
	Over uint64
	// OverBy is whose that is.
	OverBy act.Covering
	// Above is what a field of it has open over it, as a window of its own, if anything.
	Above func() act.Picture
}

// Computer is a computer with some programs, the first of them in front.
type Computer struct {
	mu       sync.Mutex
	Blind    bool // its hands take no pictures
	programs []*Program
	front    *Program
	did      []string
	read     map[string]int
	seen     map[string]int
	touched  time.Time
	along    time.Duration // how long a drag along a way takes
	paints   time.Duration // how long a picture takes
	unleft   bool
}

var _ act.Computer = (*Computer)(nil)

// New is a computer with these programs. Each gets a process id of its own.
func New(programs ...*Program) *Computer {
	for i, p := range programs {
		p.PID = i + 1
	}
	return &Computer{programs: programs, front: programs[0], read: map[string]int{}, seen: map[string]int{}}
}

// Switch puts a program in front, as the person does.
func (c *Computer) Switch(p *Program) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.front = p
}

// Change is something that happens by itself, or that the person does by hand.
func (c *Computer) Change(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f()
}

// Did is every key and press there was, in order.
func (c *Computer) Did() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.did...)
}

// Reads is how often a program's window was read.
func (c *Computer) Reads(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.read[name]
}

// Sees is how often a picture was taken of a program's window.
func (c *Computer) Sees(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seen[name]
}

// Touch is that the person moves the mouse, or presses a key.
func (c *Computer) Touch() { c.Change(func() { c.touched = time.Now() }) }

// Slow has whatever is dragged along a way take so long.
func (c *Computer) Slow(along time.Duration) { c.Change(func() { c.along = along }) }

// Paints has a picture take so long.
func (c *Computer) Paints(within time.Duration) { c.Change(func() { c.paints = within }) }

// Leave is whether the system lets this app take pictures. It does unless it was told not to.
func (c *Computer) Leave(yes bool) { c.Change(func() { c.unleft = !yes }) }

func (c *Computer) Bare(ctx context.Context, app act.App) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, err := c.program(ctx, app)
	if err != nil {
		return false, err
	}
	v, err := p.view()
	return act.Bare(v), err
}

func (c *Computer) See(ctx context.Context, app act.App, of func(act.Picture) bool) (act.Picture, error) {
	c.mu.Lock()
	paints := c.paints
	c.mu.Unlock()
	if paints > 0 { // all else goes on meanwhile
		wait := time.NewTimer(paints)
		defer wait.Stop()
		select {
		case <-ctx.Done():
			return act.Picture{}, ctx.Err()
		case <-wait.C:
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p, err := c.program(ctx, app)
	switch {
	case err != nil:
		return act.Picture{}, err
	case p.Look == nil:
		return act.Picture{}, act.ErrNoPicture
	case c.unleft:
		return act.Picture{}, act.ErrNoLeave
	}
	c.seen[app.Name]++
	if p.Above != nil { // that lies on top
		if above := p.Above(); of == nil || of(above) {
			return above, nil
		}
	}
	return p.Look(), nil
}

func (c *Computer) Mouse(ctx context.Context, app act.App, m act.Mouse) error {
	what := fmt.Sprintf("%s %.0f,%.0f", m.Do, m.X, m.Y)
	if m.Do == steps.Drag {
		what += fmt.Sprintf(" to %.0f,%.0f", m.ToX, m.ToY)
		if len(m.Lines) > 0 {
			what += fmt.Sprintf(" along %d", len(m.Lines))
		}
	}
	if m.Do == steps.Scroll {
		what += fmt.Sprintf(" up %v", m.Up)
	}
	c.mu.Lock()
	p, err := c.program(ctx, app)
	along := c.along
	var covered error
	if err == nil && p.Over != 0 && p.Over != m.Window {
		covered = act.Covered(p.OverBy)
	}
	c.mu.Unlock()
	if covered != nil {
		return covered
	}
	if len(m.Lines) > 0 && along > 0 { // as long as a hand takes for it
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(along):
		}
	}
	return c.work(ctx, app, what, func(p *Program) {
		if p.Mouse != nil {
			p.Mouse(m)
		}
	})
}

func (c *Computer) Rests(ctx context.Context) (time.Duration, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.touched.IsZero() {
		return time.Hour, ctx.Err()
	}
	return time.Since(c.touched), ctx.Err()
}

// work notes something done to a program and lets it come about in its time.
func (c *Computer) work(ctx context.Context, app act.App, what string, f func(*Program)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, err := c.program(ctx, app)
	if err != nil {
		return err
	}
	c.did = append(c.did, app.Name+": "+what)
	if p.Takes == 0 {
		f(p)
		return nil
	}
	time.AfterFunc(p.Takes, func() { c.Change(func() { f(p) }) })
	return nil
}

func (c *Computer) program(ctx context.Context, app act.App) (*Program, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, p := range c.programs {
		if p.App == app {
			return p, nil
		}
	}
	return nil, fmt.Errorf("no app %+v", app)
}

func (c *Computer) Front(ctx context.Context) (act.App, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return act.App{}, err
	}
	return c.front.App, nil
}

func (c *Computer) Read(ctx context.Context, app act.App) (screen.View, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, err := c.program(ctx, app)
	if err != nil {
		return nil, err
	}
	c.read[app.Name]++
	return p.view()
}

func (p *Program) view() (screen.View, error) {
	if p.Draw == nil {
		return nil, act.ErrNoWindow
	}
	items := p.Draw()
	if len(items) == 0 {
		return nil, act.ErrNoWindow
	}
	return screen.New(items), nil
}

func (c *Computer) Menus(ctx context.Context, app act.App) (screen.Menus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, err := c.program(ctx, app)
	if err != nil {
		return nil, err
	}
	return p.Menus, nil
}

func (c *Computer) Page(ctx context.Context, app act.App, _ screen.Item) (act.Page, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, err := c.program(ctx, app)
	if err != nil || p.Page == nil {
		return act.Page{}, errors.Join(err, errors.New("no page"))
	}
	return p.Page(), nil
}

func (c *Computer) Press(ctx context.Context, app act.App, it screen.Item) error {
	return c.work(ctx, app, fmt.Sprintf("press %q", it.Label()), func(p *Program) {
		if p.Press != nil {
			p.Press(it)
		}
	})
}

// PressHolding looks at the boxes and the button once more, as real hands do.
func (c *Computer) PressHolding(ctx context.Context, app act.App, it screen.Item, boxes []screen.Item) error {
	if err := c.holding(ctx, app, boxes); err != nil {
		return err
	}
	v, err := c.Read(ctx, app)
	if it.Kind == screen.Command {
		var m screen.Menus
		m, err = c.Menus(ctx, app)
		v = screen.View(m)
	}
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(v, func(t screen.Item) bool { return act.SameThing(it, t) && t.Of == it.Of && t.Enabled }) {
		return act.ErrChanged
	}
	return c.Press(ctx, app, it)
}

func (c *Computer) holding(ctx context.Context, app act.App, boxes []screen.Item) error {
	v, err := c.Read(ctx, app)
	if err != nil {
		return err
	}
	for _, box := range boxes {
		at := v.Place(box)
		if at < 0 || !act.AsRead(box, v[at]) {
			return act.ErrChanged
		}
	}
	return nil
}

func (c *Computer) Open(ctx context.Context, app act.App, it screen.Item) error {
	return c.work(ctx, app, fmt.Sprintf("open %q", it.Label()), func(p *Program) {
		if p.Open != nil {
			p.Open(it)
		}
	})
}

func (c *Computer) Write(ctx context.Context, app act.App, field screen.Item, keep int, text string) error {
	return c.work(ctx, app, fmt.Sprintf("write %q in %q after %d", text, field.Label(), keep), func(p *Program) {
		if p.Write != nil {
			p.Write(field, string([]rune(field.Lines)[:keep])+text)
		}
	})
}

// Blank is as the program says, and no step of its own.
func (c *Computer) Blank(ctx context.Context, app act.App, field screen.Item) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, err := c.program(ctx, app)
	return err == nil && p.Blank != nil && p.Blank(field), err
}

func (c *Computer) KeysIn(ctx context.Context, app act.App, k steps.Keys, field screen.Item, boxes []screen.Item) error {
	if err := c.holding(ctx, app, boxes); err != nil {
		return err
	}
	return c.work(ctx, app, fmt.Sprintf("%s in %q", k, field.Label()), func(p *Program) {
		if p.Return != nil {
			p.Return(field, k)
		}
	})
}

func (c *Computer) Keys(ctx context.Context, app act.App, k steps.Keys) error {
	return c.work(ctx, app, "keys "+k.String(), func(p *Program) {
		if p.Keys != nil {
			p.Keys(k)
		}
	})
}

// Shortcut is the command whose Hint is the keys.
func (c *Computer) Shortcut(ctx context.Context, app act.App, k steps.Keys) (command screen.Item, is bool, err error) {
	m, err := c.Menus(ctx, app)
	if err != nil {
		return screen.Item{}, false, err
	}
	for _, it := range m {
		if it.Hint == k.String() {
			return it, true, nil
		}
	}
	return screen.Item{}, false, nil
}

func (c *Computer) Scroll(ctx context.Context, app act.App, up bool) error {
	return c.work(ctx, app, fmt.Sprintf("scroll up %v", up), func(p *Program) {
		if p.Scroll != nil {
			p.Scroll(up)
		}
	})
}

// Scrolls is whether a program does something as it is scrolled.
func (c *Computer) Scrolls(ctx context.Context, app act.App) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, err := c.program(ctx, app)
	return err == nil && p.Scroll != nil, err
}

func (c *Computer) Back(ctx context.Context, app act.App) error {
	return c.work(ctx, app, "back", func(p *Program) {
		if p.Back != nil {
			p.Back()
		}
	})
}

func (c *Computer) Apps(ctx context.Context) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var all []string
	for _, p := range c.programs {
		all = append(all, p.Name)
	}
	return all, ctx.Err()
}

// Running are all of them.
func (c *Computer) Running(ctx context.Context) (all []act.App, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.programs {
		all = append(all, p.App)
	}
	return all, ctx.Err()
}

func (c *Computer) Launch(ctx context.Context, name string) (app act.App, err error) {
	err = c.toFront(ctx, "launch "+name, func(p *Program) bool {
		if p.Name == name {
			app = p.App // it is known at once, and may be in front only later
		}
		return p.Name == name
	}, func(*Program) {})
	return app, err
}

// Browse opens an address in app when that is a browser, else in the first.
func (c *Computer) Browse(ctx context.Context, address string, app act.App) error {
	return c.toFront(ctx, "browse "+address, func(p *Program) bool {
		return p.App == app && app.Kind == act.Browser || app.Kind != act.Browser && p.Kind == act.Browser
	}, func(p *Program) {
		if p.Go != nil {
			p.Go(address)
		}
	})
}

func (c *Computer) toFront(ctx context.Context, what string, is func(*Program) bool, f func(*Program)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, p := range c.programs {
		if is(p) {
			c.did = append(c.did, what)
			time.AfterFunc(p.Takes, func() { c.Change(func() { c.front = p; f(p) }) })
			return nil
		}
	}
	return errors.New("there is no such app")
}

// Pictures is whether it takes some.
func (c *Computer) Pictures() bool { return !c.Blind }
