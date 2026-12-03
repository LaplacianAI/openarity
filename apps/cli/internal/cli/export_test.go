package cli

import (
	"testing"
	"time"
)

// SetTimeouts shortens the request timeouts for the rest of a test. Tests
// that call it may not run in parallel: the timeouts are the package's.
func SetTimeouts(t *testing.T, request, slow time.Duration) {
	t.Helper()
	r, s := requestTimeout, slowRequestTimeout
	requestTimeout, slowRequestTimeout = request, slow
	t.Cleanup(func() { requestTimeout, slowRequestTimeout = r, s })
}
