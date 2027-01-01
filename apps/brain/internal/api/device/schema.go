package device

import (
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

type claimRequest struct {
	Pass string `json:"pass"`
	// Verifier is the secret behind the challenge the device was linked
	// with, which never left the app.
	Verifier   string `json:"verifier"`
	AppVersion string `json:"app_version"`
}

// claimed is a device linked. Key is shown this once.
type claimed struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Team string    `json:"team"`
	Key  string    `json:"key"`
}

// self is what a device is told of itself: whose it is, and whom it may call.
type self struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Person string    `json:"person"`
	Team   team      `json:"team"`
	Bots   []bot     `json:"bots"`
}

type team struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// bot is who answers on the channel: its agent, by the word people say. The one
// with a null word goes by its agent's name, and hears what is for nobody else.
type bot struct {
	ID    uuid.UUID `json:"id"`
	Agent string    `json:"agent"`
	Word  *string   `json:"word"`
}

func viewBot(row db.ListDeviceBotsRow) bot {
	return bot{ID: row.Bot.ID, Agent: row.AgentName, Word: row.Bot.TriggerWord}
}

// signedOut is what a device is told whose key was taken from it. By is who
// did it, by name; empty when its person left the team.
type signedOut struct {
	SignedOutAt time.Time `json:"signed_out_at"`
	SignedOutBy string    `json:"signed_out_by,omitempty"`
}

// channel is a team's app channel, as the page that links a device lists it.
type channel struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Team team      `json:"team"`
	// MayLink is whether the caller may link a device to it: whether their
	// role in the team lets them talk to its agents.
	MayLink bool  `json:"may_link"`
	Bots    []bot `json:"bots"`
}

type channels = api.Page[channel]

type sayRequest struct {
	// Key names what is said, so the same words sent again are one message.
	Key  string `json:"key"`
	Text string `json:"text"`
	// BotID is who it is for; left out, whoever the first words call.
	BotID *uuid.UUID `json:"bot_id"`
	// With is the bot it is said to where it calls nobody, as in answer to what
	// that one's agent wanted a yes for on this computer.
	With *uuid.UUID `json:"with"`
	// Notice is that nobody says it: the app tells BotID something.
	Notice bool `json:"notice"`
	// Unasked is that a notice has work go on that no words of its person led to.
	Unasked bool `json:"unasked"`
	// OnlyAtWork is that a notice is for a run at work alone: none begins for it.
	OnlyAtWork bool `json:"only_at_work"`
	// Computer is that the agent may work this computer for it, as its person
	// allows; left out, it may not.
	Computer *computer `json:"computer"`
}

type computer struct {
	// Screen is the window in front, as the list the agent's steps go by. Left
	// out where the words are not about it: the agent looks if they are.
	Screen string `json:"screen"`
	// Picture is that window as a JPEG, where its app tells no names and the
	// person lets agents see it.
	Picture []byte `json:"picture"`
}

// shown is it as the gateway takes it.
func (c *computer) shown() *gateway.Computer {
	if c == nil {
		return nil
	}
	return &gateway.Computer{Screen: c.Screen, Picture: orNone(c.Picture)}
}

// lookAnswer is what the computer says to an agent's look.
type lookAnswer struct {
	RunID uuid.UUID `json:"run_id"`
	// Still is why the answer is yet to come: the steps go on, or the person is
	// asked something here first. It comes alone.
	Still string `json:"still"`
	// Done is what was done since the last look, a line for each step, and
	// Problem why the steps stopped before the last of them.
	Done    []string `json:"done"`
	Problem string   `json:"problem"`
	// Screen is the window as it is now; null when there is none to show.
	Screen *string `json:"screen"`
	// Picture is that window as a JPEG, where the look asked for one, or it has
	// no names.
	Picture []byte `json:"picture"`
	// Moments are pictures of the times before it that the look asked for.
	Moments []moment `json:"moments"`
}

// moment is a picture of a window as it looked at a time, which the look has as
// it is here.
type moment struct {
	At      string `json:"at"`
	Picture []byte `json:"picture"`
}

// delivered opens the answer to what was said: the message as it is stored,
// and what each agent it asks does with it.
type delivered struct {
	MessageID uuid.UUID `json:"message_id"`
	To        []taken   `json:"to"`
}

// taken is one agent's side of it: the run it starts, or the one at work it
// was sent to (Steered), whose question it may answer (Answers). All are empty
// for words sent before, which the stream shows taken, and when Unanswered says
// why nothing answers.
type taken struct {
	BotID      uuid.UUID  `json:"bot_id"`
	Agent      string     `json:"agent"`
	RunID      *uuid.UUID `json:"run_id,omitempty"`
	Steered    bool       `json:"steered,omitempty"`
	Answers    bool       `json:"answers,omitempty"`
	Unanswered string     `json:"unanswered,omitempty"`
}

// atWork is who was at work when a stream of the chat begins: nothing that
// follows says whose their runs are.
type atWork struct {
	Runs []running `json:"runs"`
}

// running is a run at work, and the one it does a part for, if it does.
type running struct {
	RunID       uuid.UUID  `json:"run_id"`
	Agent       string     `json:"agent"`
	ParentRunID *uuid.UUID `json:"parent_run_id,omitempty"`
}

func viewAtWork(rows []db.ListRunsUnderWayRow) atWork {
	out := atWork{Runs: make([]running, len(rows))}
	for i, r := range rows {
		out.Runs[i] = running{RunID: r.ID, Agent: r.AgentName, ParentRunID: r.ParentRunID}
	}
	return out
}

type decisionRequest struct {
	Approve *bool  `json:"approve"`
	Reason  string `json:"reason"`
}

// decided opens what follows an answer to a request.
type decided struct {
	ApprovalID uuid.UUID `json:"approval_id"`
	Approved   bool      `json:"approved"`
}

type stopRequest struct {
	RunID uuid.UUID `json:"run_id"`
	// Behind is the number of one piece of what goes on behind the run, which
	// alone is to stop.
	Behind *int32 `json:"behind"`
}
