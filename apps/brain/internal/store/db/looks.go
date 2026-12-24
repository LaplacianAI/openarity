package db

// The states of an agent's look at its person's computer (looks_state_known):
// its steps go on there, its person is asked something first, or it has its
// answer.
const (
	LookWorking  = "working"
	LookAsking   = "asking"
	LookAnswered = "answered"
)
