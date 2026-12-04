// Package testhttp is the HTTP client a test makes requests with. Only tests
// import it.
//
// A test never uses http.DefaultClient, http.DefaultTransport or a client
// built without a Transport: they share one pool of connections with every
// test running in parallel, and httptest.Server.Close closes that pool's
// idle connections, so another test's server closing breaks this one's
// request mid-flight ("http: CloseIdleConnections called"). The brain's lint
// refuses the first two in tests, and this package's own test refuses the
// third.
package testhttp

import (
	"net/http"
	"testing"
)

// IsolatedClient is a client on a transport of its own, whose connections
// close when the test ends. A caller may set its Timeout, CheckRedirect or
// Jar; its Transport is what keeps it apart.
func IsolatedClient(t testing.TB) *http.Client {
	t.Helper()
	tr := &http.Transport{}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr}
}

// IsolatedTransport is a transport of its own, closed when the test ends,
// for a test that wraps one in a RoundTripper of its own.
func IsolatedTransport(t testing.TB) *http.Transport {
	t.Helper()
	tr := &http.Transport{}
	t.Cleanup(tr.CloseIdleConnections)
	return tr
}
