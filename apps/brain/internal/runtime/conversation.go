package runtime

import (
	"context"
	"fmt"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

const (
	// channelContinuations is how many times a channel run carries on after
	// answering, for messages that arrived during its last model request. A
	// message after that is a leftover, answered by the run its finish starts.
	channelContinuations = 3
)

// conversation is a top-level run's first message before the date: for a
// channel's run the word its channel answers to, then who can take work
// there (takers.go), then its catch-up (who is here and what was said since
// its agent last worked in the conversation), then the new message. Its agent's earlier work, the tool calls and answers,
// is in the transcript the run continues; the catch-up is what it has not
// seen, people's messages and other agents' posts. A delegate gets none: its
// brief is its input.
func (e *Executor) conversation(ctx context.Context, row db.Run, takers takerSource) (string, error) {
	if !isTopLevel(row) {
		return row.Input, nil
	}
	before, err := takers.text(ctx)
	if err != nil {
		return "", fmt.Errorf("reading who can take work from run %s: %w", row.ID, err)
	}
	said, err := catchUp(ctx, e.store, row.ID)
	if err != nil {
		return "", err
	}
	called := ""
	if row.ReplyToChannel {
		word, err := e.store.RunTriggerWord(ctx, row.ID)
		if err != nil {
			return "", fmt.Errorf("reading what run %s's channel is called: %w", row.ID, err)
		}
		called = calledBy(word)
	}
	if before != "" && said != "" {
		before += "\n"
	}
	before += said
	if before == "" {
		return called + row.Input, nil
	}
	return called + before + "\nThe new message:\n\n" + row.Input, nil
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
