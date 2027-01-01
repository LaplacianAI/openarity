package triggers

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// TakeYes confirms what the message that started r.Run is a yes to, where that is
// all it says ("yes 4821"), and says for the agent what came of it; "" is that it
// is none. It is done as the run begins, before its agent is asked and has read
// anything. Left to the agent it was not always done: one read the code, listed
// what waits, and told its person that the yes had not registered. A yes in other
// words is still the agent's to confirm.
//
// It is the tool's own confirm and keeps every rule of it: whose message, in which
// conversation, after what, with which code, and within the hour.
func (s *Service) TakeYes(ctx context.Context, r ToolRun) (string, error) {
	code, err := s.yesOf(ctx, r)
	if err != nil || code == "" {
		return "", err
	}
	t, why, err := s.held(ctx, r)
	if err != nil || why != "" {
		return "", err
	}
	schedules, err := s.schedulesByCode(ctx, t.who, code)
	if err != nil {
		return "", fmt.Errorf("find the schedule that waits on a yes: %w", err)
	}
	watchers, err := s.watchersByCode(ctx, t.who, code)
	if err != nil {
		return "", fmt.Errorf("find the watcher that waits on a yes: %w", err)
	}
	if len(schedules)+len(watchers) != 1 { // none, or more than one to guess from
		return "", nil
	}
	o, ids := s.scheduleOps(), schedules
	if len(ids) == 0 {
		o, ids = s.watcherOps(), watchers
	}
	came, err := said(o.confirm(ctx, t, Ref{ID: ids[0]}))
	if err != nil {
		return "", fmt.Errorf("confirm what a yes is to: %w", err)
	}
	return "[Their message is the yes to what waited for it, and was acted on before you were asked. What came of it, for you to tell them, " +
		"with nothing left to confirm: " + came + "]", nil
}

// yesOf is the code that the message of r.Run says yes to, or "".
func (s *Service) yesOf(ctx context.Context, r ToolRun) (code string, err error) {
	err = s.store.InTx(ctx, func(q *db.Queries) error {
		run, err := q.GetRun(ctx, r.Run)
		if err != nil {
			return fmt.Errorf("read the run a message started: %w", err)
		}
		if run.MessageID == nil {
			return nil
		}
		msg, err := q.ConfirmingMessage(ctx, db.ConfirmingMessageParams{ID: *run.MessageID, SessionID: r.Session})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the message that started a run: %w", err)
		}
		word, err := triggerWord(ctx, q, run.BotID)
		if err != nil {
			return err
		}
		code, _ = gateway.YesCode(msg.Text, word)
		return nil
	})
	return code, err
}

// triggerWord is the word a bot is called by, "" for none.
func triggerWord(ctx context.Context, q *db.Queries, bot *uuid.UUID) (string, error) {
	if bot == nil {
		return "", nil
	}
	b, err := q.GetBot(ctx, *bot)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the bot a run answers as: %w", err)
	}
	return deref(b.TriggerWord), nil
}
