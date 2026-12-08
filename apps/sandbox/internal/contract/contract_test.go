package contract_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/LaplacianAI/openarity/apps/sandbox/internal/contract"
)

// The brain is a module of its own and names the header itself: renaming it
// here would make every own-image room look older than any brain accepts.
func TestTheHeaderKeepsTheNameTheBrainReads(t *testing.T) {
	if contract.Header != "Openarity-Room-Contract" {
		t.Fatalf("Header = %q", contract.Header)
	}
	h := http.Header{}
	contract.Set(h)
	if got := h.Get("Openarity-Room-Contract"); got != strconv.Itoa(contract.Version) {
		t.Fatalf("Set wrote %q, want the version %d", got, contract.Version)
	}
}
