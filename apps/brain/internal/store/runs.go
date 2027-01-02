package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/holds"
)

// Apology is what goes back to a conversation when its run fails. Never the
// error itself: that can name a model endpoint, a server or a setting.
const Apology = "Sorry, the team couldn't answer that just now. Please try again in a little while."

// FinishRunWithEvent ends a run and writes its finished event in one
// transaction. A top-level run does more in that transaction, holding the
// session's lock first, as delivery and a start do, so a message can neither
// steer it after this has looked nor start a second run beside the one this
// starts:
//
//   - the steers that came after its last model request are taken, and a run
//     of the same kind is started to answer them, in the same transcript,
//     returned for the caller to hand to the workers; those of people whose
//     access changed since are answered on theirs (carryOn);
//   - a channel's run also puts its reply in the outbox: its answer, or the
//     apology if it failed;
//   - a run a schedule or watcher started is counted on its fire or check
//     and on its schedule or watcher, and one whose whole answer is Silent
//     writes no reply.
//
// A cancelled run does neither; someone stopped it on purpose. What was sent
// to it after the cancel was asked for is answered by a run of its own
// (settleSteers).
func (s *Store) FinishRunWithEvent(
	ctx context.Context, finish db.FinishRunParams, event db.AppendRunEventParams,
) (int64, uuid.UUID, error) {
	var n int64
	var followUp uuid.UUID
	err := s.InTx(ctx, func(q *db.Queries) error {
		run, err := q.GetRun(ctx, finish.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read run %s: %w", finish.ID, err)
		}
		// Every run's end takes the session first, a child's too: its finished
		// event is numbered from the session's counter, and the session is
		// taken before any run (session_stream.go).
		top := run.ParentRunID == nil
		// The run names its user, a child its parent's, and a follow-up or a
		// fired run's count names them too. Users come before the rows that
		// name them (members.go), so a bind holding that user is waited for
		// here, holding nothing, rather than after the session.
		if top {
			if _, err := q.HoldLateWriters(ctx, run.ID); err != nil {
				return fmt.Errorf("hold who wrote to run %s: %w", run.ID, err)
			}
		}
		run, err = holds.RunUser(ctx, q, run)
		if errors.Is(err, holds.ErrRunGone) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := q.LockSession(ctx, run.SessionID); err != nil {
			return fmt.Errorf("lock session %s: %w", run.SessionID, err)
		}

		if n, err = q.FinishRun(ctx, finish); err != nil || n == 0 {
			return err
		}
		// Before the leftovers are taken, and before its finished event, so
		// a cancelled run's consumed event comes first.
		if err := settleSteers(ctx, q, run.ID, run.ParentRunID, finish.Status, run.CancelRequestedAt); err != nil {
			return err
		}
		seq, err := q.AppendRunEvent(ctx, event)
		if err != nil {
			return err
		}
		if top {
			if err := keepAnswer(ctx, q, run.ID, seq, finish); err != nil {
				return err
			}
			if err := endApprovals(ctx, q, run.ID); err != nil {
				return err
			}
		}
		silent, err := finishFired(ctx, q, run, finish)
		if err != nil {
			return err
		}
		switch {
		case !top:
			return nil
		case finish.Status == "cancelled":
			// Nothing is said for it; what was sent after the cancel was
			// asked for is answered by a run of its own.
			followUp, err = carryOn(ctx, q, run)
		case run.ReplyToChannel:
			followUp, err = answerChannel(ctx, q, run, finish, silent)
		default:
			followUp, err = carryOn(ctx, q, run)
		}
		return err
	})
	if err != nil {
		return 0, uuid.Nil, err
	}
	return n, followUp, nil
}

// carryOn has what a finished run never read answered, so a message sent as it
// finished is answered rather than lost. Each who wrote is answered by their own
// access now: words that are for the run's transcript start a run on it, as do
// those of anyone whose transcript is another by now on theirs, unless a run is
// at work there, which reads them (MoveLateWords). People who left the team are
// answered by nobody. It returns one run that started, for the caller to hand to
// the workers; where access changed there can be more, and the sweep starts those
// and a run it woke.
func carryOn(ctx context.Context, q *db.Queries, run db.Run) (uuid.UUID, error) {
	dropped, err := q.DropStrangersWords(ctx, run.ID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("drop what people who left wrote to run %s: %w", run.ID, err)
	}
	for _, message := range dropped {
		if _, err := q.ConsumeMessages(ctx, db.ConsumeMessagesParams{RunID: run.ID, Only: &message}); err != nil {
			return uuid.Nil, fmt.Errorf("end message %s, whose writer left: %w", message, err)
		}
	}
	moved, err := q.MoveLateWords(ctx, run.ID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("move what came after run %s: %w", run.ID, err)
	}
	var first uuid.UUID
	for _, m := range moved {
		if m.Busy != nil {
			if err := handToBusy(ctx, q, run.ID, *m.Busy, m.Written); err != nil {
				return uuid.Nil, err
			}
			continue
		}
		words, err := q.TakeSteersOf(ctx, m.Transcript)
		if err != nil {
			return uuid.Nil, fmt.Errorf("take what moved to %s: %w", m.Transcript, err)
		}
		left := make([]db.TakeLeftoverSteersRow, len(words))
		for i, w := range words {
			left[i] = db.TakeLeftoverSteersRow(w)
		}
		id, err := startFollowUp(ctx, q, run, left, &m.Transcript)
		if err != nil {
			return uuid.Nil, err
		}
		if first == uuid.Nil {
			first = id
		}
	}
	left, err := q.TakeLeftoverSteers(ctx, run.ID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("take the steers run %s never read: %w", run.ID, err)
	}
	if len(left) == 0 {
		return first, nil
	}
	id, err := startFollowUp(ctx, q, run, left, run.Transcript)
	if err != nil || id != uuid.Nil {
		return id, err
	}
	return first, nil
}

// handToBusy is words that run never read, and that are kept for busy now: what
// it was handed is busy's, and busy is queued again if it only waits for its
// delegates. A request or a question that it waits on stands, as the words may
// be older than it: it reads them once that is over.
func handToBusy(ctx context.Context, q *db.Queries, run, busy uuid.UUID, written []time.Time) error {
	if err := q.PassHandoversOn(ctx, db.PassHandoversOnParams{ToRun: busy, FromRun: run, Unread: written}); err != nil {
		return fmt.Errorf("pass on to run %s what run %s was handed: %w", busy, run, err)
	}
	if _, _, err := q.WakeParked(ctx, busy); err != nil {
		return fmt.Errorf("have run %s read what came after run %s: %w", busy, run, err)
	}
	return nil
}

// startFollowUp starts the run that answers left, the steers run never read, on
// transcript: a copy of run, the same agent, answering where it answered and
// through the same bot, and gives it the messages behind them. One that was for
// a run at work alone is answered by none: with nothing else left, no run
// starts, and the messages
// behind these end as run's own, so nobody waits for an answer to them. That
// is said after run has finished, as it did not read them. Beside something
// that is answered, their messages end with the run that answers that, which
// is not told of them.
func startFollowUp(ctx context.Context, q *db.Queries, run db.Run, left []db.TakeLeftoverSteersRow, transcript *string) (uuid.UUID, error) {
	left = slices.DeleteFunc(slices.Clone(left), func(l db.TakeLeftoverSteersRow) bool { return l.Passing })
	if len(left) == 0 {
		if _, err := q.ConsumeMessages(ctx, db.ConsumeMessagesParams{RunID: run.ID}); err != nil {
			return uuid.Nil, fmt.Errorf("end the messages that were for run %s alone: %w", run.ID, err)
		}
		return uuid.Nil, nil
	}
	texts, written := make([]string, len(left)), make([]time.Time, len(left))
	var person *uuid.UUID // the first who wrote
	for i, l := range left {
		texts[i], written[i] = l.Text, l.CreatedAt
		if person == nil {
			person = l.UserID
		}
	}
	if person == nil {
		person = run.UserID
	}
	id := uuid.New()
	if _, err := q.CreateFollowUpRun(ctx, db.CreateFollowUpRunParams{
		ID: id, After: run.ID, Input: strings.Join(texts, "\n"), UserID: person, Transcript: transcript,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("start a run for what came after run %s: %w", run.ID, err)
	}
	if err := q.PassHandoversOn(ctx, db.PassHandoversOnParams{ToRun: id, FromRun: run.ID, Unread: written}); err != nil {
		return uuid.Nil, fmt.Errorf("pass on what run %s was handed: %w", run.ID, err)
	}
	if _, err := q.ConsumeMessages(ctx, db.ConsumeMessagesParams{RunID: id}); err != nil {
		return uuid.Nil, fmt.Errorf("hand run %s the messages it answers: %w", id, err)
	}
	return id, nil
}

func answerChannel(ctx context.Context, q *db.Queries, run db.Run, finish db.FinishRunParams, silent bool) (uuid.UUID, error) {
	// The reply quotes only what this run read: the messages behind the
	// steers it did not are the follow-up's to answer.
	var unreadSince *time.Time
	switch first, err := q.FirstUnread(ctx, run.ID); {
	case err == nil:
		unreadSince = &first
	case !errors.Is(err, pgx.ErrNoRows):
		return uuid.Nil, fmt.Errorf("what run %s never read: %w", run.ID, err)
	}
	followUp, err := carryOn(ctx, q, run)
	if err != nil {
		return uuid.Nil, err
	}

	if silent {
		// A schedule's run with nothing to say says nothing.
		return followUp, nil
	}
	kind, text := "apology", Apology
	if finish.Status == "succeeded" && finish.Output != nil && strings.TrimSpace(*finish.Output) != "" {
		kind, text = "answer", *finish.Output
	}
	// No row is a session whose channel is gone: nowhere to send it.
	if _, err := q.InsertReply(ctx, db.InsertReplyParams{
		RunID: run.ID, Kind: kind, Text: text, UnreadSince: unreadSince,
	}); err != nil &&
		!errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("write the reply to run %s: %w", run.ID, err)
	}
	return followUp, nil
}

// endApprovals cancels what a run tree that has ended still asks, and says so
// on each asking run, so a channel can take its prompt down, ends its
// questions, so the person's next message is no answer to them, and ends what
// it still waits for in the sandbox, so the sweep makes no room for it. The
// caller holds the tree's session.
func endApprovals(ctx context.Context, q *db.Queries, root uuid.UUID) error {
	if _, err := q.EndTreeRoomWaits(ctx, db.EndTreeRoomWaitsParams{RootRunID: root, Ended: db.RoomWaitCancelled}); err != nil {
		return fmt.Errorf("end what run %s waits for in the sandbox: %w", root, err)
	}
	cancelled, err := q.CancelTreeQuestions(ctx, root)
	if err != nil {
		return fmt.Errorf("end what run %s still asks its person: %w", root, err)
	}
	for _, id := range cancelled {
		if err := q.AppendAnsweredEvent(ctx, id); err != nil {
			return fmt.Errorf("record that question %s was cancelled: %w", id, err)
		}
	}
	ended, err := q.CancelRunApprovals(ctx, root)
	if err != nil {
		return fmt.Errorf("cancel what run %s still asks: %w", root, err)
	}
	if len(ended) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(ended))
	for i, a := range ended {
		ids[i] = a.ID
	}
	if err := q.AppendDecidedEvents(ctx, ids); err != nil {
		return fmt.Errorf("record the end of what run %s asked: %w", root, err)
	}
	return nil
}

// keepAnswer writes a top-level run's answer as a post at its finished
// event, when it says something: a silent answer, an empty one and a run
// that did not succeed post nothing.
func keepAnswer(ctx context.Context, q *db.Queries, run uuid.UUID, seq int32, finish db.FinishRunParams) error {
	if finish.Status != "succeeded" {
		return nil
	}
	if words := answerWords(finish.Output); words == "" || words == Silent {
		return nil
	}
	if err := insertPost(ctx, q, run, seq, db.PostAnswer, *finish.Output); err != nil {
		return fmt.Errorf("keep run %s's answer in its conversation: %w", run, err)
	}
	return nil
}

// answerWords is an answer as Silent and an empty answer are judged:
// trimmed, and empty for none.
func answerWords(out *string) string {
	if out == nil {
		return ""
	}
	return strings.TrimSpace(*out)
}

// MaxPost is the most of a post's text kept, in bytes: what the
// conversation reads back is cut far shorter, and the whole answer or event
// stays on the run. The backfill migration cuts at as many characters.
const MaxPost = 64 << 10

// insertPost writes the post for the event the transaction has just
// written, its text cut to MaxPost on a character. That event is numbered
// in its session by its trigger, as every run's is, so no row written is a
// post lost while its event commits: an error, rolling both back.
func insertPost(ctx context.Context, q *db.Queries, run uuid.UUID, seq int32, kind, text string) error {
	if len(text) > MaxPost {
		cut := MaxPost
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	n, err := q.InsertPost(ctx, db.InsertPostParams{RunID: run, EventSeq: seq, Kind: kind, Text: text})
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("no post was written for event %d", seq)
	}
	return nil
}

// settleSteers deals with what was steered to an ended run's tree and never
// read. The cases go in this order, as a cancelled delegate is a delegate:
//   - a delegate's (finished or cancelled), its own and its delegates', go to
//     its parent, which reads them next;
//   - a cancelled root drops its tree's sent up to cancelAt, its own too, and
//     ends the messages behind them as read by it: a run stopped on purpose
//     answers nothing (it writes no reply either), and the conversation's
//     next run, which shares the root's transcript key, must not read or be
//     credited with them. Those sent after the cancel was asked for become
//     its own, and a follow-up answers them (FinishRunWithEvent's carryOn);
//     no cancelAt drops them all;
//   - any other root's delegates' become its own, answered or carried on
//     with its leftovers (TakeLeftoverSteers).
func settleSteers(
	ctx context.Context, q *db.Queries, id uuid.UUID, parent *uuid.UUID, status string, cancelAt *time.Time,
) error {
	if parent != nil {
		return handSteersUp(ctx, q, db.HandSteersUpParams{FromID: id, WithSelf: true, ToID: *parent})
	}
	if status == "cancelled" {
		if err := q.DeleteTreeSteers(ctx, db.DeleteTreeSteersParams{RootID: id, UpTo: cancelAt}); err != nil {
			return fmt.Errorf("drop the steers of cancelled run %s: %w", id, err)
		}
		if _, err := q.ConsumeMessages(ctx, db.ConsumeMessagesParams{RunID: id, UpTo: cancelAt}); err != nil {
			return fmt.Errorf("end the messages sent to cancelled run %s: %w", id, err)
		}
	}
	return handSteersUp(ctx, q, db.HandSteersUpParams{FromID: id, ToID: id})
}

func handSteersUp(ctx context.Context, q *db.Queries, arg db.HandSteersUpParams) error {
	if err := q.HandSteersUp(ctx, arg); err != nil {
		return fmt.Errorf("hand the unread steers below run %s to run %s: %w", arg.FromID, arg.ToID, err)
	}
	return nil
}
