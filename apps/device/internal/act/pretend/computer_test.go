package pretend_test

import (
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/act/handstest"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
)

// What thinks is tried on the pretend computer, so that has to do what real
// hands do.
func TestThePretendComputerDoesWhatHandsDo(t *testing.T) {
	handstest.Run(t, func(_ *testing.T, p *pretend.Program) handstest.Desk { return pretend.New(p) })
}
