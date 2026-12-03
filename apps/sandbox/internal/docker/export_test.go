package docker

import "time"

// SetPullStall shortens a client's stall limit, so a test of it is quick.
// Call it before the client's first pull.
func SetPullStall(c *Client, d time.Duration) { c.stall = d }
