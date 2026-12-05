package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// waitingPayload is the waiting event: why the run waits, and what it said
// about it in its own words, for the stream and the channel to show beside
// the request.
type waitingPayload struct {
	Reason string `json:"reason"`
	Said   string `json:"said,omitempty"`
}

// waitsFor is what a parked run waits for: a person's approval, a person's
// answer to what it asked, or room in the team's sandbox. A run that waits
// for a person and for room waits for the person, whose part is the one to
// act on, and one asked for an approval and an answer waits for the
// approval, which says more. It is stored as runs.waiting_for and sent as the waiting
// event's reason, which the stream's run_waiting carries.
type waitsFor string

const (
	waitsForPerson   waitsFor = "approval"
	waitsForQuestion waitsFor = "question"
	waitsForRoom     waitsFor = "sandbox"
)

// errNotHeld rolls back a park that finds the run no longer its worker's to
// park: another worker took it, it was cancelled while this one held it, or
// it is gone. Nothing of the park is kept, its waiting event included. It
// never leaves parkAndReply or parkChild, which report it as nothing parked.
var errNotHeld = errors.New("the run is no longer this worker's to park")

// park ends a run's attempt without finishing it: its turn ended with a
// person still to answer, or with an answer it has not been told, with
// sandbox room still to come, or with a child that waits. What it said is
// kept as its output, the transcript is saved, and it waits holding no
// worker. A root whose answers all came before it parked goes straight back
// to the queue; a delegate is left for its parent, which reads what it said
// as its report and waits in turn.
func (e *Executor) park(ctx context.Context, row db.Run, l Lineage, said string, why waitsFor) error {
	ctx = context.WithoutCancel(ctx)
	p := parking{runID: row.ID, worker: l.Worker, why: why, said: said}
	if row.ParentRunID != nil {
		if err := parkChild(ctx, e.store, p); err != nil {
			return fmt.Errorf("parking run %s: %w", row.ID, err)
		}
		return nil
	}
	parked, again, reply, err := parkAndReply(ctx, e.store, p)
	if err != nil {
		return fmt.Errorf("parking run %s: %w", row.ID, err)
	}
	// Kicked by the waiting event, as a step is: kicked by the run, it would
	// take the run's own kick, and its answer would wait for the sweep.
	if reply != nil && e.kickEvent != nil {
		if err := e.kickEvent(reply.runID, reply.seq); err != nil {
			e.logger.WarnContext(ctx, "reply not kicked; the sweep will send it", "run", row.ID, "err", err)
		}
	}
	if !parked || again == nil || e.enqueue == nil {
		return nil
	}
	if err := e.enqueue(again.ID, again.Attempt); err != nil {
		e.logger.WarnContext(ctx, "run not enqueued; the sweep will start it", "run", again.ID, "err", err)
	}
	return nil
}

// parking is a run's park as its turn ended: the run, the worker that holds
// it, what it waits for and what it said. Its waiting event carries the last
// two; what it said is also kept as its output.
type parking struct {
	runID  uuid.UUID
	worker string
	why    waitsFor
	said   string
}

// output is what the run keeps as its output: what it said, as it said it,
// or NULL when it said nothing but space.
func (p parking) output() *string {
	if blank(p.said) {
		return nil
	}
	return &p.said
}

// blank is whether a run said nothing but space.
func blank(said string) bool {
	return strings.TrimSpace(said) == ""
}

// waitEvent is the waiting event a parked run's reply is named by, so the
// reply sender is kicked by it and a park retried sends it once.
type waitEvent struct {
	runID uuid.UUID
	seq   int32
}

// parkAndReply parks a top-level run whose turn ended waiting: its waiting
// event, then the run set waiting with no worker, what it said as its output.
// A decision can land before the run has parked; if nothing of the tree is
// pending any more, it is queued again in the same transaction rather than
// left waiting for an answer already given. Its conversation's reply is
// written in that transaction too (requeueOrAsk). Parked is false when this
// worker no longer held the run, or it is gone; reply is the waiting event
// that names the reply queued, nil when none was.
func parkAndReply(ctx context.Context, s TxStore, p parking) (parked bool, again *Resumed, reply *waitEvent, err error) {
	err = s.InTx(ctx, func(q *db.Queries) error {
		seq, err := recordWaiting(ctx, q, p)
		if err != nil {
			return err
		}
		err = notHeldIfNone(q.ParkRun(ctx, db.ParkRunParams{
			ID: p.runID, Worker: p.worker, Said: p.output(), WaitingFor: string(p.why),
		}))
		if err != nil {
			return err
		}
		at := waitEvent{runID: p.runID, seq: seq}
		var sent bool
		again, sent, err = requeueOrAsk(ctx, q, at, p.said)
		if sent {
			reply = &at
		}
		return err
	})
	if errors.Is(err, errNotHeld) {
		return false, nil, nil, nil
	}
	if err != nil {
		return false, nil, nil, err
	}
	return true, again, reply, nil
}

// parkChild parks a delegate the same way, what it said kept as its report.
// It is never queued and replies to nobody: its parent's call takes it up
// again, and the root is what is queued. A delegate this worker no longer
// holds, or that is gone, is left as it is.
func parkChild(ctx context.Context, s TxStore, p parking) error {
	err := s.InTx(ctx, func(q *db.Queries) error {
		if _, err := recordWaiting(ctx, q, p); err != nil {
			return err
		}
		return notHeldIfNone(q.ParkChild(ctx, db.ParkChildParams{
			ID: p.runID, Worker: p.worker, Said: p.output(), WaitingFor: string(p.why),
		}))
	})
	if errors.Is(err, errNotHeld) {
		return nil
	}
	return err
}

// notHeldIfNone is the outcome of setting a held run waiting: errNotHeld when
// no row was updated, so the park rolls back.
func notHeldIfNone(n int64, err error) error {
	if err != nil {
		return fmt.Errorf("set it waiting: %w", err)
	}
	if n == 0 {
		return errNotHeld
	}
	return nil
}

// recordWaiting takes the run's session, as every writer of its events does,
// and appends its waiting event: why it waits and what it said, for the
// stream and the channel to show beside the request. errNotHeld when this
// worker no longer holds the run, or it is gone.
func recordWaiting(ctx context.Context, q *db.Queries, p parking) (int32, error) {
	_, err := q.LockRunSession(ctx, p.runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errNotHeld
	}
	if err != nil {
		return 0, fmt.Errorf("lock its session: %w", err)
	}
	payload, err := json.Marshal(waitingPayload{Reason: string(p.why), Said: p.said})
	if err != nil {
		return 0, fmt.Errorf("encode the waiting event: %w", err)
	}
	seq, err := q.AppendRunEvent(ctx, db.AppendRunEventParams{
		RunID: p.runID, Worker: p.worker, Kind: "waiting", Payload: payload,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errNotHeld
	}
	if err != nil {
		return 0, fmt.Errorf("record that it waits: %w", err)
	}
	return seq, nil
}

// requeueOrAsk follows a top-level run's park. With nothing of its tree
// pending any more it is queued again, and what it said still goes to its
// conversation: those words were written for the person, and the turn it
// resumes with takes them as read. Blank, nothing is sent, not even the
// waiting line, since it does not wait. With something pending, its
// conversation is asked. Sent is whether a reply was queued.
func requeueOrAsk(ctx context.Context, q *db.Queries, at waitEvent, said string) (*Resumed, bool, error) {
	row, err := q.RequeueAnswered(ctx, at.runID)
	if errors.Is(err, pgx.ErrNoRows) {
		sent, err := ask(ctx, q, at, said)
		return nil, sent, err
	}
	if err != nil {
		return nil, false, fmt.Errorf("queue it again: %w", err)
	}
	if blank(said) {
		return &row, false, nil
	}
	sent, err := sendSaid(ctx, q, at, said)
	return &row, sent, err
}
