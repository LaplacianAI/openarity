package gateway

import (
	"context"

	"github.com/google/uuid"
)

type Channel struct {
	ID     uuid.UUID
	TeamID uuid.UUID
	// ReplyURL is where a provider that posts replies to a URL sends them.
	// Empty is a channel that does not reply.
	ReplyURL string
	// AnswersIn is where the channel answers; empty is everywhere.
	AnswersIn AnswersIn
	// TriggerWord is the word a message must hold to ask the channel; empty
	// is none.
	TriggerWord string
	// BotID is the bot the messages were sent to; nil on a channel with no
	// bots.
	BotID *uuid.UUID
	// AgentID is the agent that bot speaks for, which answers what asks it;
	// nil is the team's hub.
	AgentID *uuid.UUID
}

// Answering is what decides whether a message asks a channel: where it
// answers, and the word a message must hold, if it has one.
type Answering struct {
	Where   AnswersIn
	Trigger string
}

func (c Channel) answering() Answering {
	return Answering{Where: c.AnswersIn, Trigger: c.TriggerWord}
}

// AnswersIn is where a channel answers: everywhere (direct chats, and groups
// where it is mentioned), only groups, or only direct chats. A message
// outside it asks nothing, so a number that is also a person's own can
// answer in their groups and leave their direct chats alone.
type AnswersIn string

const (
	AnswersEverywhere AnswersIn = "everywhere"
	AnswersInGroups   AnswersIn = "groups"
	AnswersInDirect   AnswersIn = "direct"
)

// Valid is whether a is a place a channel can answer.
func (a AnswersIn) Valid() bool {
	switch a {
	case AnswersEverywhere, AnswersInGroups, AnswersInDirect:
		return true
	default:
		return false
	}
}

type Delivery struct {
	Inbound
	UserID uuid.UUID
	Files  []Stored
	// Missed says, a sentence each, which files were sent and not kept, and
	// why, so the run can tell the person rather than the file vanishing.
	Missed []string
	// Device is the linked device it was said on; nil for any other way in.
	Device *uuid.UUID
	// Called are the names a person speaking calls the bots by that their words
	// go to, which stand in them with no mark, as an @ is. None where names are
	// written.
	Called []string
	// Notice is that nobody wrote it: the app on Device tells an agent something.
	// It answers nothing, stops nothing, and gives up nothing that a run waits for.
	Notice bool
	// Unasked is that a Notice has work go on that no words of its person led to.
	Unasked bool
	// OnlyAtWork is that it is for a run at work alone: none begins for it. Only a Notice is (the
	// device API refuses it otherwise).
	OnlyAtWork bool
	// Computer is that the run it starts may work Device, as its person allows;
	// nil where they do not, and on any other way in.
	Computer *Computer
}

// Computer is what an agent is shown of a computer it may work.
type Computer struct {
	// Screen is what the window in front says, as the list its steps go by.
	// Empty where the words did not seem to be about it.
	Screen string
	// Picture is that window as a JPEG, where its app tells no names.
	Picture []byte
}

type Sink interface {
	Deliver(ctx context.Context, ch Channel, msgs []Delivery) error
}
