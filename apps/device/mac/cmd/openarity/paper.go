package main

import (
	"io"
	"sync"
	"time"
)

// paper is a terminal that is written to and never waited for. One stands still after
// ctrl+S, and "stop" and ctrl+C have to work all the same. What is written meanwhile is on
// it once it goes on.
type paper struct {
	mu   sync.Mutex
	more *sync.Cond
	left []byte
	over bool
	done chan struct{}
}

func newPaper(on io.Writer) *paper {
	p := &paper{done: make(chan struct{})}
	p.more = sync.NewCond(&p.mu)
	go func() {
		defer close(p.done)
		for {
			p.mu.Lock()
			for len(p.left) == 0 && !p.over {
				p.more.Wait()
			}
			now := p.left
			p.left = nil
			p.mu.Unlock()
			if len(now) == 0 {
				return
			}
			_, _ = on.Write(now)
		}
	}()
	return p
}

func (p *paper) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.left = append(p.left, b...)
	p.more.Signal()
	return len(b), nil
}

// close waits until all of it is written, but for no terminal that stands still.
func (p *paper) close() {
	p.mu.Lock()
	p.over = true
	p.more.Signal()
	p.mu.Unlock()
	select {
	case <-p.done:
	case <-time.After(time.Second):
	}
}
