package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// A run in the background (a delegate started with background: true, or a
// run beneath one) has no turn its person reads: its parent answered for it
// at once, and is busy or parked. So it asks a person as Claude Code's
// background agents do: its request goes to the conversation now, and only
// the call waits, in place, while the run beats on. The request is asked
// under the background run rather than the root, so the root's waits, wakes,
// prompts and supersedes, which go by root_run_id, never see it; the
// conversation lists it, and takes its code, as any other. It asks no
// questions: a question would need a turn the person reads.
//
// The wait counts against the task's hours, as any call in progress does,
// not as a park's wait, which is credited back: a person slower than the
// task's deadline finds the request taken back, and the delegate, as its
// task, ended for its time. A grant "for the rest of the run" is the
// background run's, which asked, and its own delegates', not its root's.

// inPlaceEvery is how often a call waiting in place reads its request.
const inPlaceEvery = 2 * time.Second

// waitingInBackground is the line the person's prompt carries: who asks,
// since the agent they are talking to did not.
const waitingInBackground = "%s, working in the background, needs your approval for this."

// InPlaceStore is what a run in the background asks a person with.
type InPlaceStore interface {
	TxStore
	BackgroundRunOf(ctx context.Context, id uuid.UUID) (uuid.UUID, error)
	GetApproval(ctx context.Context, arg db.GetApprovalParams) (db.Approval, error)
	GetApprovalByCall(ctx context.Context, arg db.GetApprovalByCallParams) (db.Approval, error)
	ClaimApprovalUse(ctx context.Context, id uuid.UUID) (db.Approval, error)
	CancelPendingApproval(ctx context.Context, id, team uuid.UUID) (int64, error)
	MarkApprovalsTold(ctx context.Context, ids []uuid.UUID) error
}

// inPlace is the builder's: the store, and how a request is put to the
// person at once (Executor.promptInPlace).
type inPlace struct {
	store  InPlaceStore
	prompt func(ctx context.Context, run db.Run, a db.Approval) error
	every  time.Duration
	logger *slog.Logger
}

// waitInPlace is one run's: the background run it asks under.
type waitInPlace struct {
	*inPlace
	run   db.Run
	under uuid.UUID
}

// backgroundOf is how run asks a person: in place under its background run,
// or nil, as any run does, when it is not in the background. A root never
// is, and is not asked about.
func (b *Builder) backgroundOf(ctx context.Context, run db.Run) (*waitInPlace, error) {
	if b.inPlace == nil || isTopLevel(run) {
		return nil, nil
	}
	under, err := b.inPlace.store.BackgroundRunOf(ctx, run.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading whether run %s is in the background: %w", run.ID, err)
	}
	return &waitInPlace{inPlace: b.inPlace, run: run, under: under}, nil
}

// wait puts the request to the person and waits in place for their answer,
// reading it every few seconds. Approved: the call is made, once, with the
// arguments approved. Anything else: the model reads why it was not. The
// answer is marked told either way, so a resume never acts on it again. A
// run stopped while it waits, cancelled or lost, takes its request back.
func (w *waitInPlace) wait(ctx context.Context, a askedFor, call func() (agent.ToolResult, error)) (agent.ToolResult, error) {
	req, err := w.read(ctx, a)
	if err != nil {
		if a.id != uuid.Nil {
			w.giveUp(ctx, a.id, a.teamID)
		}
		return agent.ToolResult{}, err
	}
	if !a.again {
		if err := w.prompt(ctx, w.run, req); err != nil {
			w.giveUp(ctx, req.ID, req.TeamID)
			return agent.ToolResult{}, fmt.Errorf("asking a person to approve %s: %w", req.Tool, err)
		}
	}
	every := w.every
	if every <= 0 {
		every = inPlaceEvery
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for req.Status == "pending" {
		select {
		case <-ctx.Done():
			w.giveUp(ctx, req.ID, req.TeamID)
			return agent.ToolResult{}, context.Cause(ctx)
		case <-tick.C:
		}
		got, err := w.store.GetApproval(ctx, db.GetApprovalParams{ID: req.ID, TeamID: req.TeamID})
		if err != nil {
			// A cancel can win the race with the tick, and fail this read
			// rather than the select: the request is taken back either way.
			w.giveUp(ctx, req.ID, req.TeamID)
			if ctx.Err() != nil {
				return agent.ToolResult{}, context.Cause(ctx)
			}
			return agent.ToolResult{}, fmt.Errorf("reading the answer to the request to approve %s: %w", a.callID, err)
		}
		req = got
	}
	return w.answered(ctx, req, call)
}

// read is the request, read whole: by id, or by its call when a gate that did
// not live to wait made it.
func (w *waitInPlace) read(ctx context.Context, a askedFor) (db.Approval, error) {
	var (
		req db.Approval
		err error
	)
	if a.id == uuid.Nil {
		req, err = w.store.GetApprovalByCall(ctx, db.GetApprovalByCallParams{RunID: w.run.ID, CallID: a.callID, TeamID: w.run.TeamID})
	} else {
		req, err = w.store.GetApproval(ctx, db.GetApprovalParams{ID: a.id, TeamID: a.teamID})
	}
	if err != nil {
		return db.Approval{}, fmt.Errorf("reading the request for call %s: %w", a.callID, err)
	}
	return req, nil
}

// answered acts on an answer as a resume's catch-up does (verdict, spend),
// and marks it told, so a resume never acts on it again: best effort, as a
// resume that finds an approved one untold finds it spent too.
func (w *waitInPlace) answered(ctx context.Context, req db.Approval, call func() (agent.ToolResult, error)) (agent.ToolResult, error) {
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
		defer cancel()
		_ = w.store.MarkApprovalsTold(ctx, []uuid.UUID{req.ID})
	}()
	said, yes, err := verdict(w.run, req)
	if err != nil {
		return agent.ToolResult{}, err
	}
	if !yes {
		return agent.ToolResult{}, toModel(said)
	}
	if used, err := spend(ctx, w.store, req); err != nil {
		return agent.ToolResult{}, err
	} else if used {
		return agent.ToolResult{}, toModel(usedCall)
	}
	return call()
}

// giveUp takes back a request the run no longer waits for, so the person is
// not asked for a call nobody will make, and their prompt closes. One
// answered first stays answered.
func (w *waitInPlace) giveUp(ctx context.Context, id, team uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	if _, err := w.store.CancelPendingApproval(ctx, id, team); err != nil && w.logger != nil {
		w.logger.WarnContext(ctx, "A request nobody waits for was not taken back; it expires instead", "approval", id, "err", err)
	}
}

// approvalPromptedPayload is the event on the root that a background run's
// prompt is sent for: a conversation's replies are named by an event of the
// root that answers it. Who asks, for what, and the code that answers it in
// a chat ride with it, so a client says so without looking the request up.
type approvalPromptedPayload struct {
	ApprovalID uuid.UUID `json:"approval_id"`
	Run        uuid.UUID `json:"run"`
	Agent      string    `json:"agent"`
	Tool       string    `json:"tool"`
	Code       string    `json:"code"`
}

// promptInPlace sends a background run's request to its conversation now,
// as a park's prompt is sent, named by an event on its root, which may be
// working, parked or held by another worker: written under the session's
// lock, as every writer of the root's events takes it. A conversation with no
// channel to post to is sent nothing; the dashboard lists the request.
func (e *Executor) promptInPlace(ctx context.Context, run db.Run, a db.Approval) error {
	root := run.RootRunID
	var (
		seq    int32
		queued int64
	)
	err := e.store.InTx(ctx, func(q *db.Queries) error {
		if _, err := q.LockRunSession(ctx, root); err != nil {
			return fmt.Errorf("lock the session of run %s: %w", root, err)
		}
		payload, err := json.Marshal(approvalPromptedPayload{
			ApprovalID: a.ID, Run: run.ID, Agent: run.AgentName, Tool: a.Tool, Code: a.Code,
		})
		if err != nil {
			return fmt.Errorf("encode the prompt's event: %w", err)
		}
		if seq, err = q.AppendBrainRunEvent(ctx, db.AppendBrainRunEventParams{
			RunID: root, Kind: "approval_prompted", Payload: payload,
		}); err != nil {
			return fmt.Errorf("record the prompt on run %s: %w", root, err)
		}
		reqs, err := promptRequests(ctx, q, []db.Approval{a})
		if err != nil {
			return err
		}
		said := fmt.Sprintf(waitingInBackground, run.AgentName)
		detail, err := json.Marshal(approval.Prompt{Requests: reqs, Said: approval.Said(said)})
		if err != nil {
			return fmt.Errorf("encode the prompt: %w", err)
		}
		queued, err = q.InsertApprovalPrompt(ctx, db.InsertApprovalPromptParams{
			RunID: root, EventSeq: seq, Text: approval.PromptText(said, reqs, time.Now()), Detail: detail,
		})
		if err != nil {
			return fmt.Errorf("ask its conversation: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if queued > 0 && e.kickEvent != nil {
		if err := e.kickEvent(root, seq); err != nil {
			e.logger.WarnContext(ctx, "prompt not kicked; the sweep will send it", "run", root, "err", err)
		}
	}
	return nil
}
