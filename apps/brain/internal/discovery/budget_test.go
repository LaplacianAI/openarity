package discovery_test

import (
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/discovery"
	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox/keeper"
)

// The budget starts with the discovery, the keeper's wait only once the room
// is made: a budget no longer than the wait cuts a slow start short, and the
// room it gives up on is deleted, so the next discovery downloads again.
func TestTheBudgetCoversTheRoomsStartAndItsMaking(t *testing.T) {
	if want := keeper.StartTimeout + time.Minute; discovery.Budget < want {
		t.Errorf("Budget is %v, want at least %v: the keeper's start wait and a minute to make the room", discovery.Budget, want)
	}
}
