package runtime

import (
	"context"
	"fmt"

	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

const (
	// channelContinuations is how many times a channel run carries on after
	// answering, for messages that arrived during its last model request. A
	// message after that is a leftover, answered by the run its finish starts.
	channelContinuations = 3
)

// conversation is a top-level run's first message after the date: for a
// channel's run the word its channel answers to, then its catch-up (who is
// here and what was said since its agent last worked in the conversation),
// then the new message, and last who can take work there, when that is news
// to its agent (takers.go). Its agent's earlier work, the tool calls and
// answers, is in earlier, the transcript the run continues; the catch-up is
// what it has not seen, people's messages and other agents' posts. A delegate
// gets none: its brief is its input.
//
// Who can take work is after the message, as what reads only the start of a
// turn (the tools picked for it, the opening line's history) must find what
// was asked there. A read of it that fails is logged and the run goes on
// without: it only advises, and a hand-over is decided on its own.
func (e *Executor) conversation(ctx context.Context, row db.Run, takers takerSource, earlier []agent.Message) (string, error) {
	if !isTopLevel(row) {
		return row.Input, nil
	}
	said, err := catchUp(ctx, e.store, row.ID)
	if err != nil {
		return "", err
	}
	var from db.MessageSpeakerRow
	if row.MessageID != nil {
		if from, err = e.store.MessageSpeaker(ctx, *row.MessageID); err != nil {
			return "", fmt.Errorf("reading who wrote what run %s answers: %w", row.ID, err)
		}
	}
	// A bot may have a word wherever its runs are its own (BotID), and the
	// team's app posts nothing. A run from before runs named their bot is a
	// channel's by its reply.
	called := ""
	if row.ReplyToChannel || row.BotID != nil {
		word, err := e.store.RunTriggerWord(ctx, row.ID)
		if err != nil {
			return "", fmt.Errorf("reading what run %s's channel is called: %w", row.ID, err)
		}
		// Slack keeps no such word, and its mention of the agent's own bot
		// reads as the agent's name, which nothing else tells the run is its.
		if word == "" && row.BotID != nil {
			word = mention.Called(from.Mentions, *row.BotID)
		}
		called = calledBy(word)
	}
	list, err := takers.news(ctx, earlier)
	if err != nil {
		e.logger.WarnContext(ctx, "who can take work could not be read; the run is not told", "run", row.ID, "err", err)
	}
	speaker := speakerOf(from)
	if said == "" && list == "" && speaker == "" {
		return called + row.Input, nil
	}
	if said != "" {
		said += "\n"
	}
	if list != "" {
		list = "\n\n" + list
	}
	return called + said + "The new message" + speaker + ":\n\n" + row.Input + list, nil
}

// speakerOf is who wrote the message a run answers, as its heading ends,
// where several people write: by the name the list of who is here has, so an
// agent that asked someone knows it was they who answered. "" where it goes
// without saying (a direct chat) or nobody did (a schedule, a hand-over).
func speakerOf(from db.MessageSpeakerRow) string {
	if !from.Shared {
		return ""
	}
	return ", from " + from.Speaker()
}

// calledBy tells a run the word its channel answers to. Without it a model
// reads "@Fduv can you explain this?" as asking someone else.
func calledBy(word string) string {
	if word == "" {
		return ""
	}
	return "In this chat you are called " + word + ": a message that names it is addressed to you.\n\n"
}

// forChannel lets a run answering a conversation carry on after its answer,
// for messages that came during its last model request. Never fewer than the
// agent already allows.
func forChannel(row db.Run, spec agent.Spec) agent.Spec {
	if row.ReplyToChannel {
		spec.SteerContinuations = max(spec.SteerContinuations, channelContinuations)
	}
	return spec
}
