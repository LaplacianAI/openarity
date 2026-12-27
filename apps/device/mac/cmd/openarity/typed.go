package main

import (
	"bufio"
	"context"
	"os"
)

// typed is what a person types, a line at a time. Nothing is read before they
// are asked something: what stands there by then is no answer to a question
// they had not seen.
type typed struct {
	in *bufio.Reader
	// flush forgets what was typed and not read yet, a line that was not ended
	// too.
	flush func()
}

func typing(terminal *os.File) *typed {
	return &typed{in: bufio.NewReader(terminal), flush: func() { flush(terminal) }}
}

// forget drops all they typed so far.
func (t *typed) forget() {
	_, _ = t.in.Discard(t.in.Buffered())
	t.flush()
}

// next is the next line they type. ok is false when they stop the command
// instead, or there is nobody any more. A read cannot be stopped, so one that
// was left goes on until the command ends.
func (t *typed) next(ctx context.Context) (line string, ok bool) {
	got := make(chan string, 1)
	go func() {
		defer close(got)
		if line, err := t.in.ReadString('\n'); err == nil {
			got <- line
		}
	}()
	select {
	case <-ctx.Done():
		return "", false
	case line, ok = <-got:
		return line, ok
	}
}
