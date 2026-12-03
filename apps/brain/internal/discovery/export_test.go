package discovery

import "time"

// SetBudget shortens a discoverer's budget, so a test of it is quick.
func SetBudget(d *Discoverer, b time.Duration) { d.budget = b }
