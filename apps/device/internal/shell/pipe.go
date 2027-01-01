package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"
)

// drawsEvery is how often a window is told what is on show, at most: it draws no faster.
const drawsEvery = 16 * time.Millisecond

// Serve is an app whose window is another program, at the ends of a pipe that nobody else
// can join: the window started this one. What is on show goes out, and what they do comes
// in, a line of JSON each. It ends with in.
func Serve(ctx context.Context, o Options, in io.Reader, out io.Writer) error {
	ctx, quit := context.WithCancelCause(ctx)
	defer quit(nil)
	tells := drawn{more: make(chan struct{}, 1)}
	o.Show = tells.adds
	s := New(o)
	go func() {
		for write := json.NewEncoder(out); ; {
			select {
			case <-ctx.Done():
				return
			case <-tells.more:
			}
			for now, is := tells.next(); is; now, is = tells.next() {
				if err := write.Encode(now); err != nil {
					quit(err)
					return
				}
				time.Sleep(drawsEvery)
			}
		}
	}()
	go func() {
		for read := json.NewDecoder(in); ; {
			var d Does
			if err := read.Decode(&d); err != nil {
				quit(err)
				return
			}
			s.Do(ctx, d)
		}
	}()
	err := s.Run(ctx)
	if why := context.Cause(ctx); err == nil && !errors.Is(why, io.EOF) && !errors.Is(why, context.Canceled) {
		err = why
	}
	return err
}

// drawn is what the window has yet to be told. Of what is older nobody needs anything any more, but that they quit, and
// what came of it: a window that never heard of one of these would take it that nobody answered.
type drawn struct {
	mu   sync.Mutex
	all  []Shows // no two with the same Left after each other
	more chan struct{}
}

func (d *drawn) adds(now Shows) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if n := len(d.all); n > 0 && d.all[n-1].Left == now.Left {
		d.all[n-1] = now
	} else {
		d.all = append(d.all, now)
	}
	select {
	case d.more <- struct{}{}:
	default:
	}
}

func (d *drawn) next() (now Shows, is bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.all) == 0 {
		return Shows{}, false
	}
	now, d.all = d.all[0], d.all[1:]
	return now, true
}
