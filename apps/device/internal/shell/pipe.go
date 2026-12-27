package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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
	newest := make(chan Shows, 1)
	o.Show = func(now Shows) {
		select {
		case <-newest: // older, and nobody needs it any more
		default:
		}
		newest <- now
	}
	s := New(o)
	go func() {
		for write := json.NewEncoder(out); ; {
			select {
			case <-ctx.Done():
				return
			case now := <-newest:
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
