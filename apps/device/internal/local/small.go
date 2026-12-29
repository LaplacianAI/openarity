package local

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// Qev is the small model this app was tried with (TestTheModelItself).
var Qev = hub.File{
	Repo: "labqoat/qev-0.8b-GGUF", Version: "9550cc0d3f0e8f651cced8469ddfb89acc58c26d", Name: "qev-0.8b-Q8_0.gguf",
	Size: 811846944, Sum: "5868295fabf7b987253b0a9bb548fcbefed9a0a2e382394f32afbe8132678756",
}

// QevEyes is the part of it that sees pictures. It comes after the model, which decides by words
// until then.
var QevEyes = hub.File{
	Repo: Qev.Repo, Version: Qev.Version, Name: "mmproj-qev-0.8b-Q8_0.gguf",
	Size: 115923136, Sum: "f70a977ff361a64993ecc0fd8636446b0b8c14b888eb86bc163923e46453b8a3",
}

// eyes are the parts that see, by the sum of whose they are.
var eyes = map[string]hub.File{Qev.Sum: QevEyes}

// Kev is a bigger one that decides.
var Kev = hub.File{
	Repo: "ggml-org/Kev-4B-GGUF", Version: "f4624b6bb7072f1bab726a622c1cad3f96030b9e", Name: "Kev-4B-Q4_K_M.gguf",
	Size: 3033489824, Sum: "33ae6b18926502b2209a1bf7d3b61a350d65938441515c686bb87d226a19eff9",
}

// Small is the small model that decides, on this computer (understand.Model). The rules
// decide alone until it is there.
type Small struct {
	*Kept
	// Blind leaves the part that sees where it is: no picture would ever be asked about.
	Blind bool
	sees  atomic.Bool // the part that sees runs with it
}

// serves is the command that runs a model that decides. It has room for one question at a
// time, and for far more than one has: more room takes more memory.
func serves(engine, model string) []string {
	return []string{engine, "-m", model, "--host", Socket, "--offline", "-ngl", "99", "-np", "1", "-c", "4096", "-b", "4096", "-ub", "4096"}
}

// Run gets a model and runs it, until ctx ends (Kept). One that has a part that sees is started
// anew with it once that is here: nobody waits for it. Where it does not start with it, it runs without.
func (s *Small) Run(ctx context.Context, of hub.File, told func(at int64, waits error)) error {
	see, has := eyes[of.Sum]
	if !has || s.Blind {
		return s.run(ctx, of, serves, told)
	}
	model, err := hub.Get(ctx, of, s.Folder, told)
	if err != nil {
		return err
	}
	if !see.Here(s.Folder) {
		without, here := context.WithCancel(ctx)
		over := make(chan error, 1)
		go func() {
			_, err := hub.Get(ctx, see, s.Folder, func(int64, error) {})
			if over <- err; err == nil {
				here()
			}
		}()
		s.serve(without, serves(s.Engine, model), nil)
		here()
		if err := <-over; err != nil || ctx.Err() != nil {
			return nil //nolint:nilerr // it ran without, and with ctx it is over
		}
	}
	with, blind := context.WithCancel(ctx)
	defer blind()
	s.sees.Store(true)
	s.serve(with, append(serves(s.Engine, model), "--mmproj", see.In(s.Folder)), blind)
	if s.sees.Store(false); ctx.Err() == nil { // it does not start with it: then it decides by words
		s.serve(ctx, serves(s.Engine, model), nil)
	}
	return nil
}

var errNoEyes = errors.New("the small model takes no pictures")

// Ask asks the model, once it is there.
func (s *Small) Ask(ctx context.Context, state understand.Facts, q understand.Question) (map[string]float64, error) {
	e := s.by.Load()
	if e == nil {
		return nil, errNotThere
	}
	if len(q.Pictures) > 0 && !s.sees.Load() { // it would pass over them, and answer
		return nil, errNoEyes
	}
	return (&Model{Engine: e}).Ask(ctx, state, q)
}
