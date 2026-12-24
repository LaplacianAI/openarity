package main

import (
	"bufio"
	"context"
	"io"
)

// typed is what a person types, a line at a time, read as it comes. A read
// cannot be stopped, so it goes on beside everything else for as long as the
// command does.
type typed struct{ lines chan string }

func typing(in io.Reader) *typed {
	t := &typed{lines: make(chan string, 64)}
	go func() {
		defer close(t.lines)
		for s := bufio.NewScanner(in); s.Scan(); {
			t.lines <- s.Text()
		}
	}()
	return t
}

// drop forgets what they typed so far, which is no answer to a question they
// have not seen yet.
func (t *typed) drop() {
	for {
		select {
		case _, open := <-t.lines:
			if open {
				continue
			}
		default:
		}
		return
	}
}

// next is the next line they type. ok is false when they stop the command
// instead, or there is nobody any more.
func (t *typed) next(ctx context.Context) (line string, ok bool) {
	select {
	case <-ctx.Done():
		return "", false
	case line, ok = <-t.lines:
		return line, ok
	}
}
