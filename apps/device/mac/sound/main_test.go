//go:build darwin

package sound

import (
	"os"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/mac/hands"
)

// macOS makes its voices in its main loop, as the app has one.
func TestMain(m *testing.M) {
	code := 0
	hands.Main(func() { code = m.Run() })
	os.Exit(code)
}
