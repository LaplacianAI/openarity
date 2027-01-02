package gateway

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Questions is what answering a run's question takes.
type Questions interface {
	PendingSessionQuestion(ctx context.Context, arg db.PendingSessionQuestionParams) (db.Question, error)
	StopTreeQuestions(ctx context.Context, arg db.StopTreeQuestionsParams) ([]uuid.UUID, error)
	PendingAutomationQuestion(ctx context.Context, arg db.PendingAutomationQuestionParams) (db.Question, error)
	AnswerQuestion(ctx context.Context, arg db.AnswerQuestionParams) (db.Question, error)
	AppendAnsweredEvent(ctx context.Context, id uuid.UUID) error
	LockRunSession(ctx context.Context, id uuid.UUID) (uuid.UUID, error)
	RequeueAnswered(ctx context.Context, id uuid.UUID) (db.RequeueAnsweredRow, error)
}

// pendingQuestion is the question m answers: its agent's root's, when that
// agent has a run at work for its writer's access (root), else what it asks
// of people with less, else, in a person's own chat, one their schedules or
// watchers ask there. false is none. A tap answers only what was asked of
// whoever it is from: it is no teammate's answer.
func pendingQuestion(ctx context.Context, q Queries, ch Channel, s db.Session, m Delivery, root *uuid.UUID) (db.Question, bool, error) {
	if a := answererOf(ch, s); root != nil || a.agent != nil {
		asked, ok, err := foundQuestion(q.PendingSessionQuestion(ctx, db.PendingSessionQuestionParams{
			SessionID: s.ID, UserID: m.UserID, RootRunID: root, AgentID: a.agent, TheirsOnly: m.Choice != nil,
		}))
		if ok || err != nil {
			return asked, ok, err
		}
	}
	return automationQuestion(ctx, q, ch, s, m)
}

// automationQuestion is the oldest question that a schedule or a watcher of
// m's writer asks them in this chat of theirs. false is none.
func automationQuestion(ctx context.Context, q Queries, ch Channel, s db.Session, m Delivery) (db.Question, bool, error) {
	if s.ScheduleID != nil || s.WatcherID != nil || s.ProviderRef == nil {
		return db.Question{}, false, nil
	}
	return foundQuestion(q.PendingAutomationQuestion(ctx, db.PendingAutomationQuestionParams{
		ChannelID: ch.ID, ProviderRef: *s.ProviderRef, UserID: m.UserID,
	}))
}

// foundQuestion is a question lookup as found or not: pgx.ErrNoRows is none.
func foundQuestion(asked db.Question, err error) (db.Question, bool, error) {
	switch {
	case err == nil:
		return asked, true, nil
	case errors.Is(err, pgx.ErrNoRows):
		return db.Question{}, false, nil
	}
	return db.Question{}, false, err
}

// answerQuestion is a message that answers what a run asked its person: the
// oldest question still waiting in this conversation that its sender may
// answer, the person asked or whoever may reach the work that asks (store
// query PendingSessionQuestion), or, in a person's own chat with none, the
// oldest their schedules or watchers ask there, whose runs are in
// conversations of their own. A conversation's question is only the one
// root's that works for the agent the message is for; root is nil when that
// agent has none at work for its sender. The message is the answer, not a
// steer and not a run's input, and gives up nothing else the tree waits for.
// It is left unmarked, neither asking nor a tap's answer, so it stays in the
// conversation as what they wrote, and no run takes it as its input; the run
// that asked is noted as having it (taken). false is no question it answers.
func answerQuestion(ctx context.Context, q Queries, ch Channel, s db.Session, m Delivery, messageID uuid.UUID, root *uuid.UUID) (outcome, bool, error) {
	asked, found, err := pendingQuestion(ctx, q, ch, s, m, root)
	if err != nil {
		return outcome{}, false, fmt.Errorf("questions waiting for %s: %w", m.UserID, err)
	}
	if !found {
		return outcome{}, false, nil
	}

	// Under the root's session, as every writer of a run takes it: the
	// sweep expiring it, and the tree ending, take the same lock.
	if _, err := q.LockRunSession(ctx, asked.RootRunID); err != nil {
		return outcome{}, false, fmt.Errorf("lock the session of run %s: %w", asked.RootRunID, err)
	}
	// A helper that asks works no computer, and is told nothing of one. The run it
	// works for hears at its next look that the leave was taken back. That an answer
	// came from another computer nobody hears: it is to the helper's question, and
	// about no screen.
	screen, err := aboutScreen(ctx, q, asked.RunID, m)
	if err != nil {
		return outcome{}, false, err
	}
	answered, err := q.AnswerQuestion(ctx, db.AnswerQuestionParams{
		ID: asked.ID, Answer: inputOf(m) + screen, AnsweredBy: &m.UserID, MessageID: &messageID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Ended or past its time since it was read: the message is what
		// it would have been with no question.
		return outcome{}, false, nil
	}
	if err != nil {
		return outcome{}, false, fmt.Errorf("answer question %s: %w", asked.ID, err)
	}
	if err := q.AppendAnsweredEvent(ctx, answered.ID); err != nil {
		return outcome{}, false, fmt.Errorf("record that question %s was answered: %w", answered.ID, err)
	}
	if err := taken(ctx, q, ch, s, messageID, answered.RootRunID); err != nil {
		return outcome{}, false, err
	}
	row, err := q.RequeueAnswered(ctx, answered.RootRunID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Still running or parking, or waiting on something else: its park,
		// or the last answer, queues it.
		return outcome{steered: answered.RootRunID, answers: true}, true, nil
	case err != nil:
		return outcome{}, false, fmt.Errorf("queue run %s again: %w", answered.RootRunID, err)
	}
	return outcome{steered: answered.RootRunID, answers: true, requeued: []db.RequeueAnsweredRow{row}}, true, nil
}

// stopRun has a run that was told "stop" read it: what its tree asks ends with
// no answer, and Supersede gives up what it would for any message of by's. The
// run is returned if that queued it again.
func stopRun(ctx context.Context, q Queries, run, by uuid.UUID, via string) (*db.RequeueAnsweredRow, error) {
	ended, err := q.StopTreeQuestions(ctx, db.StopTreeQuestionsParams{RootRunID: run, UserID: by})
	if err != nil {
		return nil, fmt.Errorf("end what run %s asks: %w", run, err)
	}
	for _, id := range ended {
		if err := q.AppendAnsweredEvent(ctx, id); err != nil {
			return nil, fmt.Errorf("record that question %s is no longer asked: %w", id, err)
		}
	}
	again, err := Supersede(ctx, q, run, by, via)
	if err != nil || again != nil || len(ended) == 0 {
		return again, err
	}
	row, err := q.RequeueAnswered(ctx, run)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil // Still at work, or waiting on something else.
	case err != nil:
		return nil, fmt.Errorf("queue run %s again: %w", run, err)
	}
	return &row, nil
}

// stopAsking ends what the writer's schedules and watchers ask them in this
// chat, as a "stop" there is no answer to those either. Their runs are in
// conversations of their own, each taken as answerQuestion takes one.
func stopAsking(ctx context.Context, c chat, from via) ([]uuid.UUID, []db.RequeueAnsweredRow, error) {
	var told []uuid.UUID
	var requeued []db.RequeueAnsweredRow
	for {
		asked, ok, err := automationQuestion(ctx, c.q, c.ch, c.s, c.m)
		if err != nil {
			return nil, nil, fmt.Errorf("what the automations of %s ask: %w", c.m.UserID, err)
		}
		if !ok || slices.Contains(told, asked.RootRunID) {
			return told, requeued, nil
		}
		if _, err := c.q.LockRunSession(ctx, asked.RootRunID); err != nil {
			return nil, nil, fmt.Errorf("lock the session of run %s: %w", asked.RootRunID, err)
		}
		again, err := stopRun(ctx, c.q, asked.RootRunID, c.m.UserID, from.name)
		if err != nil {
			return nil, nil, err
		}
		if again != nil {
			requeued = append(requeued, *again)
		}
		told = append(told, asked.RootRunID)
	}
}
