package db

import (
	"errors"

	"github.com/google/uuid"
)

// ErrNoChain is a run no hand-over is part of: it handed nothing over and
// was handed nothing, so it has no chain to stop.
var ErrNoChain = errors.New("the run is in no chain")

// DefaultMaxHandovers is how many hand-overs one chain takes in a team that
// has not said: the API's default and the column's. It leaves room for an
// agent to hand parts to three others and be handed each back.
const DefaultMaxHandovers = 10

// ReasonChainStopped is why a hand-over still on its way is refused when its
// chain is stopped: what the chat and the dashboard are told, and how one
// called off is told from any other refusal.
const ReasonChainStopped = "the chain was stopped"

// ChainStop is what a stop did: the chain, the runs of it asked to stop
// (one at work stops at its next heartbeat), and how many hand-overs on
// their way it called off.
type ChainStop struct {
	Chain   Chain
	Asked   []uuid.UUID
	Refused int64
}

// ErrChainIdle is a chain with nothing left to stop: every run in it ended
// or was asked to stop by a stop of it, and nothing is left to hand over.
var ErrChainIdle = errors.New("the chain has nothing left to stop")

// ErrStopUntold is a stop that could not tell the chat: the chain is
// stopped. Alone (every run asked), a stop sent again finds nothing to stop
// and tells it nothing; with ErrStopPartWay, one sent again writes its line.
var ErrStopUntold = errors.New("the chat was not told")

// ErrStopPartWay is a stop that could not ask one of its chain's runs: the
// chain is stopped, and a stop sent again asks the rest.
var ErrStopPartWay = errors.New("a run of the chain could not be asked to stop")
