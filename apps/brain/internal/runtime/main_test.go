package runtime

import (
	"os"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/codebox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

// TestMain drops the migrated template the database tests copied, and is
// a code sandbox's child when the pool starts the test binary as one.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == codebox.Role {
		os.Exit(codebox.Main(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(storetest.Main(m))
}
