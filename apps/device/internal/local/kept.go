package local

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
)

// Kept is what runs a model on this computer. Its file is got once, and an engine of its own
// runs it beside this program from then on. Before that, and where it does not come, nobody
// is there to be asked. It runs one after the other, and never two at once.
type Kept struct {
	Folder string   // where models are kept
	Engine string   // the program that runs it
	Guard  []string // how this program is started as the guard of another (Guard)
	By     []string // what else audio.cpp is told on this system, as what it computes with

	by atomic.Pointer[Engine]
}

// There is whether it can be asked by now. It may be on its way for long, and the first
// start of an engine takes a while.
func (k *Kept) There() bool {
	e := k.by.Load()
	if e == nil {
		return false
	}
	by, _, _ := e.now()
	return by != nil
}

// run gets a model and runs it by the command that serves gives, until ctx ends and its
// engine with it. told is as in hub.Get. An error is why there is no model.
func (k *Kept) run(ctx context.Context, of hub.File, serves func(engine, model string) []string, told func(at int64, waits error)) error {
	model, err := hub.Get(ctx, of, k.Folder, told)
	if err != nil {
		return err
	}
	k.serve(ctx, serves(k.Engine, model), nil)
	return nil
}

// serve runs an engine by a command, until ctx ends and the engine with it. never is called where it
// does not start, if there is one, and else it is tried again and again.
func (k *Kept) serve(ctx context.Context, command []string, never func()) {
	e := Start(ctx, k.Guard, command, "/health")
	if never != nil {
		go func() {
			select {
			case <-e.Never():
				never()
			case <-e.Over():
			}
		}()
	}
	k.by.Store(e)
	defer k.by.Store(nil)
	<-e.Over()
}

var errNotThere = errors.New("its model is not there yet")

// client is who goes to the engine, once there is one.
func (k *Kept) client(ctx context.Context) (*http.Client, error) {
	e := k.by.Load()
	if e == nil {
		return nil, errNotThere
	}
	return e.Client(ctx)
}
