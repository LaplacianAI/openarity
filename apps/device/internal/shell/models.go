package shell

import (
	"context"
	"errors"
	"io/fs"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
)

// Model is one that comes to this computer once, and runs here from then on.
type Model struct {
	Job  providers.Job
	Name string // "Whisper small"
	Size int64  // in bytes
	// Run has it come, and runs it, until ctx ends. It tells how many bytes of how many are
	// there, and why it waits, if it does. An error is why it does not come.
	Run func(ctx context.Context, told func(at, of int64, waits error)) error
	// Without is how it goes on where it does not come: "You can type."
	Without string
}

// comesAgain is after how long a model is asked for anew where it did not come: there may
// be more room on the disk by then.
const comesAgain = time.Hour

// coming is how one of them comes.
type coming struct {
	at, of int64
	waits  bool
	why    string
}

// there is whether all of it is here.
func (c coming) there() bool { return c.why == "" && c.at == c.of }

// helps has the models come, and run, until ctx ends. Nobody waits for them: the rules
// decide alone until then, and people type.
func (s *Shell) helps(ctx context.Context) {
	var over sync.WaitGroup
	for i, m := range s.o.Models {
		over.Go(func() {
			for ctx.Err() == nil {
				s.has(ctx, m, i)
				select {
				case <-ctx.Done():
				case <-time.After(comesAgain):
				}
			}
		})
	}
	over.Wait()
}

// has shows how one of them comes, until it is gone again.
func (s *Shell) has(ctx context.Context, m Model, i int) {
	tells := func(is coming) {
		s.change(func() {
			s.coming[i] = is
			s.now.Coming = s.together(s.coming)
			s.offers()
		})
	}
	err := m.Run(ctx, func(at, of int64, waits error) { tells(coming{at: at, of: of, waits: waits != nil}) })
	if at := (*fs.PathError)(nil); errors.As(err, &at) {
		err = at.Err // where on the disk it was tells them nothing
	}
	if err != nil && ctx.Err() == nil {
		tells(coming{why: Clean(err.Error())})
	}
}

// together is how all of them come: what is on its way as one, and once nothing is, why
// one did not come. The lock is held.
func (s *Shell) together(all []coming) *Coming {
	var on Coming
	var at, of int64
	for _, m := range all {
		if m.of > 0 {
			on.Many++
			on.Waits = on.Waits || m.waits
			at, of = at+m.at, of+m.of
		}
	}
	if at < of {
		on.Got, on.Of = mb(at), mb(of)
		return &on
	}
	for i, m := range all {
		if m.why != "" {
			return &Coming{Many: 1, Why: m.why, Without: s.o.Models[i].Without}
		}
	}
	return nil
}
