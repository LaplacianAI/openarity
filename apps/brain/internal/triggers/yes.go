package triggers

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// TakeYes confirms what the message that started r.Run is a yes to, where that is
// all it says ("yes 4821"), and says for the agent what came of it; "" is that it
// is none. It is done as the run begins, before its agent is asked and has read
// anything. Left to the agent it was not always done: one read the code, listed
// what waits, and told its person that the yes had not registered. A yes in other
// words is still the agent's to confirm.
//
// It is for a chat that is read live, and is posted nothing. Elsewhere a yes is taken as
// its message comes (TakeMessage).
//
// It is the tool's own confirm and keeps every rule of it: whose message, in which
// conversation, after what, with which code, and within the hour.
func (s *Service) TakeYes(ctx context.Context, r ToolRun) (string, error) {
	code, err := s.yesOf(ctx, r)
	if err != nil || code == "" {
		return "", err
	}
	who := Who{Team: r.Team, User: r.User}
	schedules, err := s.schedulesByCode(ctx, who, code)
	if err != nil {
		return "", fmt.Errorf("find the schedule that waits on a yes: %w", err)
	}
	watchers, err := s.watchersByCode(ctx, who, code)
	if err != nil {
		return "", fmt.Errorf("find the watcher that waits on a yes: %w", err)
	}
	if len(schedules)+len(watchers) != 1 { // none, or more than one to guess from
		return "", nil
	}
	t, why, err := s.held(ctx, r)
	if err != nil {
		return "", err
	}
	if why != "" {
		return "[Their message is the yes to what waits for it, and was not acted on: " + why + ". Tell them.]", nil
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
		word, err := q.RunTriggerWord(ctx, r.Run)
		if err != nil {
			return fmt.Errorf("read the word a run's bot is called by: %w", err)
		}
		code, _ = gateway.YesCode(msg.Text, word)
		return nil
	})
	return code, err
}

// TakeMessage takes a plain yes as its message is stored, in that transaction (q), with
// no run: whoever asked for it may be at work, and is left alone. It says for the chat
// what came of it. Nothing that waits on the code there is no run in what it gives.
//
// It is the confirm of the tools, by the same rules, but for one: the run that asked need
// not have finished (laterMessage). The runs that a yes begins are the caller's to hand
// over, once q is committed.
func (s *Service) TakeMessage(ctx context.Context, q *db.Queries, y gateway.Yes) (gateway.Taken, error) {
	asks, err := q.AsksForYes(ctx, db.AsksForYesParams{TeamID: y.Team, Maker: y.User, Code: y.Code, SessionID: y.Session, BotID: y.Bot})
	if err != nil {
		return gateway.Taken{}, fmt.Errorf("find what waits on a yes: %w", err)
	}
	if len(asks) == 0 {
		return gateway.Taken{}, nil
	}
	a := asks[0]
	t := gateway.Taken{Run: a.Run}
	if len(asks) > 1 {
		t.Says = unchangedSays + "two things wait on that code. Confirm the one you mean on the dashboard."
		return t, nil
	}
	begun := begins{}
	in := s.within(q, &begun)
	if t.Says, err = in.mayNot(ctx, q, y, a.Granted); err != nil || t.Says != "" {
		return t, err
	}
	who := Who{Team: y.Team, User: y.User}
	if who.ChannelWrite, err = q.MemberMay(ctx, db.MemberMayParams{TeamID: y.Team, UserID: y.User, Action: channelWrite}); err != nil {
		return gateway.Taken{}, fmt.Errorf("check the person may post where a group reads: %w", err)
	}
	if t.Says, err = in.confirmSays(ctx, who, Origin{Session: y.Session, Message: y.Message}, a.Watches, a.ID); err != nil {
		return gateway.Taken{}, err
	}
	t.Begun = begun
	return t, nil
}

// begins are the runs begun in a transaction that is still open.
type begins []uuid.UUID

func (b *begins) Enqueue(_ context.Context, run uuid.UUID) error {
	*b = append(*b, run)
	return nil
}

// unchangedSays begins each line for a chat about a yes that was not taken.
const unchangedSays = "Nothing was changed: "

// mayNot is why a yes is not taken whatever it is to, for the chat, or "".
func (s *Service) mayNot(ctx context.Context, q *db.Queries, y gateway.Yes, granted bool) (string, error) {
	l, err := s.limits(ctx, y.Team)
	if err != nil {
		return "", err
	}
	may, err := q.MemberMay(ctx, db.MemberMayParams{TeamID: y.Team, UserID: y.User, Action: scheduleWrite})
	if err != nil {
		return "", fmt.Errorf("check the person may schedule: %w", err)
	}
	starts, err := q.MemberMay(ctx, db.MemberMayParams{TeamID: y.Team, UserID: y.User, Action: runWrite})
	if err != nil {
		return "", fmt.Errorf("check the person may start runs: %w", err)
	}
	switch {
	case !may:
		return unchangedSays + "you may not set up schedules in this team. An admin of it can change that.", nil
	case !starts: // a yes to an agent is a message to it
		return unchangedSays + "you may not start runs in this team. An admin of it can change that.", nil
	case !l.AgentsMaySchedule:
		return unchangedSays + "this team does not let agents set up schedules. You can confirm it on the dashboard.", nil
	case !granted:
		return unchangedSays + "that agent may not set up schedules any more. You can confirm it on the dashboard.", nil
	}
	return "", nil
}

// confirmSays confirms one, and says for the chat what came of it. What cannot be done is
// left as it was, with the ask that waits: the same yes is taken again within its hour.
func (s *Service) confirmSays(ctx context.Context, who Who, o Origin, watches bool, id uuid.UUID) (string, error) {
	var name, act, next, is string
	err := s.store.InTx(ctx, func(*db.Queries) error {
		if watches {
			v, did, err := s.confirmWatcher(ctx, who, o, Ref{ID: id})
			if err == nil {
				name, act, next = v.Name, did, "It "+watcherSays(v)+"."
			}
			return err
		}
		v, did, err := s.confirm(ctx, who, o, Ref{ID: id})
		if err != nil {
			return err
		}
		name, act = v.Name, did
		if v.NextFireAt != nil {
			next = fmt.Sprintf("Next: %s (%s).", v.NextFireAt.In(zoneOr(v.Timezone)).Format(shownTime), v.Timezone)
		}
		return nil
	})
	var refused *Error
	switch {
	case errors.As(err, &refused):
		return unchangedSays + refused.Msg + ".", nil
	case err != nil:
		return "", fmt.Errorf("confirm what a yes is to: %w", err)
	}
	name = "“" + names.CleanName(name) + "” "
	switch act {
	case askDelete:
		return name + "is deleted. Its conversation and runs are kept.", nil
	case askRunNow:
		if watches {
			return name + "checks in a moment.", nil
		}
		return name + "is begun now.", nil
	case askChange:
		is = "is changed. "
	default:
		is = "is on. "
	}
	return strings.TrimSpace(name + is + next), nil
}
