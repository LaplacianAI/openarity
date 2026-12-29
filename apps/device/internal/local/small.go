package local

import (
	"context"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// Qev is the small model this app was tried with (TestTheModelItself).
var Qev = hub.File{
	Repo: "labqoat/qev-0.8b-GGUF", Version: "9550cc0d3f0e8f651cced8469ddfb89acc58c26d", Name: "qev-0.8b-Q8_0.gguf",
	Size: 811846944, Sum: "5868295fabf7b987253b0a9bb548fcbefed9a0a2e382394f32afbe8132678756",
}

// Kev is a bigger one that decides.
var Kev = hub.File{
	Repo: "ggml-org/Kev-4B-GGUF", Version: "f4624b6bb7072f1bab726a622c1cad3f96030b9e", Name: "Kev-4B-Q4_K_M.gguf",
	Size: 3033489824, Sum: "33ae6b18926502b2209a1bf7d3b61a350d65938441515c686bb87d226a19eff9",
}

// Small is the small model that decides, on this computer (understand.Model). The rules
// decide alone until it is there.
type Small struct{ *Kept }

// serves is the command that runs a model that decides. It has room for one question at a
// time, and for far more than one has: more room takes more memory.
func serves(engine, model string) []string {
	return []string{engine, "-m", model, "--host", Socket, "--offline", "-ngl", "99", "-np", "1", "-c", "4096", "-b", "4096", "-ub", "4096"}
}

// Run gets a model and runs it, until ctx ends (Kept).
func (s *Small) Run(ctx context.Context, of hub.File, told func(at int64, waits error)) error {
	return s.run(ctx, of, serves, told)
}

// Ask asks the model, once it is there.
func (s *Small) Ask(ctx context.Context, state understand.Facts, q understand.Question) (map[string]float64, error) {
	e := s.by.Load()
	if e == nil {
		return nil, errNotThere
	}
	return (&Model{Engine: e}).Ask(ctx, state, q)
}
