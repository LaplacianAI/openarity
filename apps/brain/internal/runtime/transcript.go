package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// endedMidCall is the result a tool call gets when its run ended before the
// call returned: a provider refuses a transcript holding a call with none.
const endedMidCall = "The run ended before this call returned; nothing is known of its result."

// transcriptOf is the SDK session a run's messages and steers are kept under:
// its agent's in its conversation for a top-level run (agent_transcript), so
// each agent's runs there continue one transcript; its own id for a delegate,
// and for a run from before shared transcripts. The steer queries key a run
// the same way, by run_steer_key in SQL: keep the two in step.
func transcriptOf(row db.Run) string {
	if row.Transcript != nil {
		return *row.Transcript
	}
	return row.ID.String()
}

// begin is where a run starts in its transcript, and whether it is resuming.
// A run that has a place, transcript_from, resumes: its first message is
// written again when it was lost before the first save. A new one takes the
// transcript's length as its place, written before its message is, then adds
// its message; when the earlier runs' results are cleared, the mark is saved
// first and the place is after it. A run from before shared transcripts
// resumes when its own has anything in it, as it always did.
func (e *Executor) begin(ctx context.Context, row db.Run, built Built, msgs []agent.Message) (bool, []agent.Message, error) {
	if row.Transcript == nil { // a delegate, or a run from before shared transcripts
		if len(msgs) > 0 {
			closed, err := e.closeCalls(ctx, row, built.works, msgs)
			return true, closed, err
		}
		first, err := e.firstMessage(ctx, row, built, nil)
		return false, []agent.Message{first}, err
	}

	if row.TranscriptFrom != nil {
		from := int(*row.TranscriptFrom)
		closed, err := e.closeCalls(ctx, row, built.works, msgs)
		if err != nil || len(msgs) > from {
			return true, closed, err
		}
		first, err := e.firstMessage(ctx, row, built, closed)
		return true, append(closed, first), err
	}

	first, err := e.firstMessage(ctx, row, built, msgs)
	if err != nil {
		return false, nil, err
	}
	// What an earlier run left open is closed: its requests are its own.
	stored := len(msgs)
	if msgs, err = e.closeCalls(ctx, row, built.works, msgs); err != nil {
		return false, nil, err
	}
	// The earlier runs' tool results are theirs too: sent as handles, which
	// read_output reads back whole, rather than whole on every request. The
	// mark is written before the run's place, so a run that stops before its
	// first save still finds its first message there.
	if mark, ok := agent.ClearingFor(msgs); ok {
		// closeCalls adds a result at the end, or before a trailing files
		// message: what is stored before stored-1 is never changed.
		from := stored
		if len(msgs) != stored {
			from = max(stored-1, 0)
		}
		msgs = append(msgs, mark)
		if err := e.saveFrom(ctx, transcriptOf(row), from, msgs); err != nil {
			return false, nil, fmt.Errorf("clearing the earlier runs' results from run %s's view: %w", row.ID, err)
		}
	}
	if err := e.store.SetTranscriptFrom(ctx, db.SetTranscriptFromParams{ID: row.ID, Position: position(len(msgs))}); err != nil {
		return false, nil, fmt.Errorf("placing run %s in its transcript: %w", row.ID, err)
	}
	return false, append(msgs, first), nil
}

// saveFrom writes msgs, keeping the stored messages before from as they are
// when the store can.
func (e *Executor) saveFrom(ctx context.Context, session string, from int, msgs []agent.Message) error {
	if s, ok := e.sessions.(agent.SavingFrom); ok {
		return s.SaveFrom(ctx, session, from, msgs)
	}
	return e.sessions.Save(ctx, session, msgs)
}

// firstMessage is what a run adds to its transcript: the date, then for a
// top-level run its catch-up, its input, and who can take work when that is
// news after earlier, the transcript so far.
//
// The date is here, not in the system prompt, so every system block stays
// cacheable: a block that changes daily would end the cached prefix there,
// and everything after it, the conversation included, would miss. Each turn
// keeps the date it was asked on, which is also the truth.
func (e *Executor) firstMessage(ctx context.Context, row db.Run, built Built, earlier []agent.Message) (agent.Message, error) {
	input, err := e.conversation(ctx, row, built.takers, earlier)
	if err != nil {
		return agent.Message{}, err
	}
	// Pinned, so a compaction that folds this turn still shows when it was asked.
	msg := agent.Message{
		Role:    agent.RoleUser,
		Content: []agent.Content{{Type: agent.ContentText, Text: today(e.now()) + "\n\n" + input}},
		Pinned:  true,
	}
	if kept := built.kept.told(); kept != "" {
		msg.Content = append(msg.Content, textPart("\n\n"+kept))
	}
	if row.MessageID != nil {
		switch asks, err := e.questionNotTheirs(ctx, row.ID); {
		case err != nil: // the chat says who can answer as well
			e.logger.WarnContext(ctx, "a run was not told of a question its person cannot answer", "run", row.ID, "err", err)
		case asks != "":
			msg.Content = append(msg.Content, textPart("\n\n"+asks))
		}
		files, err := e.store.ListAttachmentsByMessage(ctx, *row.MessageID)
		if err != nil {
			return agent.Message{}, fmt.Errorf("reading the files sent with run %s: %w", row.ID, err)
		}
		msg.Content = append(msg.Content, filesOf(files)...)
	}
	if built.works != nil {
		window, err := built.works.withWords(ctx)
		if err != nil {
			return agent.Message{}, err
		}
		msg.Content = append(msg.Content, window...)
	}
	return msg, nil
}

// closeCalls closes the transcript's open calls: a script's with what the
// record of the run that called it says it did, and this run's look with what
// the computer answered. A read that fails fails the close: telling the model
// nothing is known of a script that sent half its emails is worse than a run
// that starts again.
func (e *Executor) closeCalls(ctx context.Context, row db.Run, works *computer, msgs []agent.Message) ([]agent.Message, error) {
	return closeCallsWith(msgs, func(call agent.ToolCall, at int) (string, error) {
		caller := func() (uuid.UUID, bool, error) { return e.callerRun(ctx, row, at) }
		if works != nil && call.Name == LookToolName {
			// An earlier run's went with what it was shown.
			if run, found, err := caller(); err != nil || !found || run != row.ID {
				return "", err
			}
			return works.lookAccount(ctx, call)
		}
		return scriptAccount(ctx, e.store, call, caller)
	})
}

// callerRun is the run that wrote the message at position in row's
// transcript: row itself for a delegate, whose transcript is its own;
// otherwise the run whose place in the conversation's transcript comes at or
// before it. False when no run has a place there.
func (e *Executor) callerRun(ctx context.Context, row db.Run, at int) (uuid.UUID, bool, error) {
	if row.Transcript == nil {
		return row.ID, true, nil
	}
	run, err := e.store.TranscriptRunAt(ctx, db.TranscriptRunAtParams{Transcript: *row.Transcript, Position: position(at)})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("finding the run that wrote message %d of run %s's transcript: %w", at, row.ID, err)
	}
	return run, true, nil
}

// position is an index into a transcript as the runs table keeps it.
func position(i int) int32 {
	return int32(i) //nolint:gosec // a transcript is never 2^31 messages
}

// closeCallsWith gives a result to every call of the transcript's last turn
// that has none: a run stopped while a tool ran leaves its call open, and the
// next request would be refused for it. The result is what account says of
// the call, at the transcript's position of the message that made it, or that
// nothing is known of it. A turn's files message stays last.
func closeCallsWith(msgs []agent.Message, account func(call agent.ToolCall, at int) (string, error)) ([]agent.Message, error) {
	end := len(msgs)
	if end > 0 && msgs[end-1].Role == agent.RoleUser && msgs[end-1].Attached {
		end--
	}
	last := -1
	for i := end - 1; i >= 0; i-- {
		if msgs[i].Role == agent.RoleAssistant && len(msgs[i].ToolCalls) > 0 {
			last = i
			break
		}
		if msgs[i].Role != agent.RoleTool {
			return msgs, nil
		}
	}
	if last < 0 {
		return msgs, nil
	}
	answered := map[string]bool{}
	for _, m := range msgs[last+1 : end] {
		answered[m.ToolCallID] = true
	}
	var closing []agent.Message
	for _, call := range msgs[last].ToolCalls {
		if answered[call.ID] {
			continue
		}
		said, err := account(call, last)
		if err != nil {
			return nil, err
		}
		if said == "" {
			said = endedMidCall
		}
		closing = append(closing, agent.Message{
			Role: agent.RoleTool, ToolCallID: call.ID,
			Content: []agent.Content{{Type: agent.ContentText, Text: said}},
		})
	}
	if len(closing) == 0 {
		return msgs, nil
	}
	// msgs[end:] is the files message, when there is one.
	return slices.Concat(msgs[:end], closing, msgs[end:]), nil
}

func today(now time.Time) string {
	return "Now: " + now.UTC().Format("Monday, 2 January 2006, 15:04") + " UTC."
}
