package cli

import "time"

// SetTimeouts shortens the request timeouts for a test, and restores them.
func SetTimeouts(request, slow time.Duration) (restore func()) {
	r, s := requestTimeout, slowRequestTimeout
	requestTimeout, slowRequestTimeout = request, slow
	return func() { requestTimeout, slowRequestTimeout = r, s }
}
