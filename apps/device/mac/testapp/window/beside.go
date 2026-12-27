//go:build darwin

package window

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// asks is what the one with the program has the one with the window do, a line each.
type asks struct {
	Items, Menus []screen.Item
	Hang         time.Duration // for so long it answers nobody
}

// says is what that one tells: something was done to a control, or it has done what
// it was asked.
type says struct {
	Did        bool
	What, Item int
	Text       string
}

var tells func(what, item int, text string) // where the window is one of another's program

// Serve is the program with the window, until its input ends.
func Serve(in io.Reader, out io.Writer) {
	var mu sync.Mutex
	tell := func(s says) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewEncoder(out).Encode(s)
	}
	tells = func(what, item int, text string) { tell(says{What: what, Item: item, Text: text}) }
	loop(1, func() {
		for lines := json.NewDecoder(in); ; {
			var a asks
			if lines.Decode(&a) != nil {
				return
			}
			switch {
			case a.Hang > 0:
				first(func() { tell(says{Did: true}); time.Sleep(a.Hang) }) // it answers nobody in between
				continue
			case a.Menus != nil:
				first(func() { menus(a.Menus) })
			default:
				first(func() { show(a.Items) })
			}
			tell(says{Did: true})
		}
	})
}

// Beside shows a program in a window of a process of its own, which c starts and
// which calls Serve.
func Beside(p *pretend.Program, c *exec.Cmd) (*Window, error) {
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c.Stderr = os.Stderr
	if err := c.Start(); err != nil {
		return nil, err
	}
	var mu sync.Mutex
	did, over := make(chan struct{}), make(chan struct{})
	ask := func(a asks) {
		mu.Lock()
		defer mu.Unlock()
		if json.NewEncoder(in).Encode(a) != nil {
			return
		}
		select {
		case <-did:
		case <-over:
		}
	}
	w := &Window{
		p:    p,
		show: func(items []screen.Item) { ask(asks{Items: items}) },
		do:   func(f func()) { f() },
		hang: func(d time.Duration) { ask(asks{Hang: d}) },
		quit: sync.OnceFunc(func() { _ = c.Process.Kill(); <-over; _ = c.Wait() }),
	}
	news := make(chan says, 1000) // what was done, in its order: to draw it waits for a line as well
	go func() {
		for s := range news {
			w.did(s.What, s.Item, s.Text)
		}
	}()
	go func() {
		defer close(over)
		defer close(news)
		for lines := bufio.NewScanner(out); lines.Scan(); {
			var s says
			if err := json.Unmarshal(lines.Bytes(), &s); err != nil {
				fmt.Fprintf(os.Stderr, "the window says %q\n", lines.Text())
			} else if s.Did {
				did <- struct{}{}
			} else {
				news <- s
			}
		}
	}()
	p.PID = c.Process.Pid
	ask(asks{Menus: append([]screen.Item{}, p.Menus...)})
	w.draw()
	return w, nil
}

// Hang has the program answer nobody for so long.
func (w *Window) Hang(d time.Duration) { w.hang(d) }
