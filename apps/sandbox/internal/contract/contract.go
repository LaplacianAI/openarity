// Package contract is the version of what a room's shim and workspace say to
// the brain. Every /healthz answer carries it, so the brain will refuse a room
// built from an image older than the API it speaks: a team's own image is
// built FROM one of ours at some tag, and carries that tag's binary. An image
// from before this header says nothing, which the brain reads as 0.
package contract

import (
	"net/http"
	"strconv"
)

const (
	// Header is where /healthz carries the version.
	Header = "Openarity-Room-Contract"
	// Version goes up only when a change to the shim's or the workspace's
	// HTTP API would break a brain that expects the version before it.
	Version = 1
)

// Set puts the version on an answer's headers.
func Set(h http.Header) { h.Set(Header, strconv.Itoa(Version)) }
