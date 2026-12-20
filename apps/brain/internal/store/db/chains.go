package db

import "errors"

// ErrNoChain is a run no hand-over is part of: it handed nothing over and
// was handed nothing, so it has no chain to stop.
var ErrNoChain = errors.New("the run is in no chain")

// ErrChainIdle is a chain with nothing left at work: every run in it ended.
var ErrChainIdle = errors.New("the chain has nothing running")
