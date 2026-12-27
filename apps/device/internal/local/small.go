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

// Small is a small model on this computer (understand.Model). It is got once, and runs
// beside this program from then on. Before that, and where it does not come, there is
// nobody to ask, and the rules decide alone.
type Small struct {
	Of     hub.File
	Folder string   // where models are kept
	Engine string   // llama.cpp's server
	Guard  []string // how this program is started as the guard of another (Guard)

	is atomic.Pointer[Model]
}

// There is whether the model can be asked. It may be on its way for long.
func (s *Small) There() bool { return s.is.Load() != nil }

// serves is the command that runs a model. It has room for one question at a time, and for
// far more than one has: more room takes more memory.
func serves(engine, model string) []string {
	return []string{engine, "-m", model, "--host", Socket, "--offline", "-ngl", "99", "-np", "1", "-c", "4096", "-b", "4096", "-ub", "4096"}
}

// Run gets the model and runs it, until ctx ends and its engine with it. told is as in
// hub.Get. An error is why there is no model.
func (s *Small) Run(ctx context.Context, told func(at int64, waits error)) error {
	model, err := hub.Get(ctx, s.Of, s.Folder, told)
	if err != nil {
		return err
	}
	e := Start(ctx, s.Guard, serves(s.Engine, model), "/health")
	s.is.Store(&Model{Engine: e})
	<-e.Over()
	return nil
}

var errNotThere = errors.New("the small model is not there yet")

// Ask asks the model, once it is there.
func (s *Small) Ask(ctx context.Context, state understand.Facts, q understand.Question) (map[string]float64, error) {
	m := s.is.Load()
	if m == nil {
		return nil, errNotThere
	}
	return m.Ask(ctx, state, q)
}
