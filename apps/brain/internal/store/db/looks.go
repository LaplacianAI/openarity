package db

import "regexp"

// The states of an agent's look at its person's computer (looks_state_known):
// its steps go on there, its person is asked something first, or it has its
// answer.
const (
	LookWorking  = "working"
	LookAsking   = "asking"
	LookAnswered = "answered"
)

// DeviceEvent is the event of what a run asks of its person's computer: a step,
// or a look.
const DeviceEvent = "device"

// LookMoments is how many pictures of times before it a look has at most.
const LookMoments = 6

// LookTime is such a time, by the clock of the device that kept the picture:
// 22:08:21.4. It tells an agent its times like this, and is asked by them.
var LookTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9](\.[0-9]{1,3})?$`)
