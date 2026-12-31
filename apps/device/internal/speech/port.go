// Package speech is how they are heard: what comes from the microphone becomes what they
// say, while they still say it.
package speech

import (
	"context"
	"errors"
)

// Rate is how many samples a second sound has, each of 16 bits with the low
// byte first, on one track.
const Rate = 16000

// Microphone is what a computer hears by.
type Microphone interface {
	// Listen gives what it hears from now on, a piece at a time and as Rate says, until ctx
	// ends or it is gone, which closes that. The system asks people the first time whether
	// this app may, and Listen waits for their answer: ErrDeaf is a no.
	Listen(ctx context.Context) (<-chan []byte, error)
	// LeaveOut has it leave out what this computer says itself, from when it can until nobody
	// listens any more. It may hear nothing for half a second as that begins, so this is for a
	// moment when nobody says anything.
	LeaveOut()
	// Alone is whether it does at the moment. Not every microphone can.
	Alone() bool
	// Allow shows them where to say that it may.
	Allow(ctx context.Context) error
}

// ErrDeaf is that the system does not let this app hear anything.
var ErrDeaf = errors.New("this app may not use the microphone")

// Ear turns sound into words, wherever it does that.
type Ear interface {
	// Words is what is said in some sound. Silence and noise have no words. Unsure is that it
	// may be something else. Then it is asked once more, and may take its time (How.Careful).
	Words(ctx context.Context, sound []byte, how How) (words string, unsure bool, err error)
}

// Comes is an ear that may not be there yet, as while its model is on its way.
type Comes interface{ There() bool }

// How is what an ear is told beside the sound.
type How struct {
	// Languages are what they speak, as "en-IN". With more than one they mix them, and the
	// first is the one they speak most.
	Languages []string
	// Names are words that may be in it, as those on the screen in front of them. They are
	// told so that they are spelled right.
	Names   []string
	Careful bool
}

// Heard is what they said so far, since they began to talk. The first of each time they
// talk has no words yet, and the last is Done.
type Heard struct {
	Words string
	// Sure is what of it will not change any more: what two passes over the sound heard
	// the same, and at a pause all of it.
	Sure string
	// Pause is that they said nothing for a moment after it. They may go on, or have by now.
	Pause bool
	Done  bool
	// Unsure is that the last of it may be something else.
	Unsure bool
	// Failed is why the end of it was not heard. What was heard before that stands in Words.
	Failed error
}
