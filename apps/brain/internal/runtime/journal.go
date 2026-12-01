package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// CodeStore keeps a run's scripts and their calls.
type CodeStore interface {
	OpenCodeCell(ctx context.Context, arg db.OpenCodeCellParams) (time.Time, error)
	GetCodeCall(ctx context.Context, arg db.GetCodeCallParams) (db.CodeCall, error)
	BeginCodeCall(ctx context.Context, arg db.BeginCodeCallParams) error
	EndCodeCall(ctx context.Context, arg db.EndCodeCallParams) error
	ListCodeCellCalls(ctx context.Context, arg db.ListCodeCellCallsParams) ([]db.ListCodeCellCallsRow, error)
}

// The states a script's call is kept in.
const (
	codeCallStarted   = "started"
	codeCallDone      = "done"
	codeCallSuspended = "suspended"
)

// journal is one run's agent.CallJournal: each write its own statement, so
// nothing is held open across a tool.
type journal struct {
	store CodeStore
	run   uuid.UUID
}

func (j journal) Open(ctx context.Context, cell string, now time.Time) (time.Time, error) {
	return j.store.OpenCodeCell(ctx, db.OpenCodeCellParams{RunID: j.run, CellKey: cell, StartedAt: now})
}

func (j journal) Lookup(ctx context.Context, cell string, seq int) (agent.JournalEntry, bool, error) {
	row, err := j.store.GetCodeCall(ctx, db.GetCodeCallParams{RunID: j.run, CellKey: cell, Seq: int64(seq)})
	if errors.Is(err, pgx.ErrNoRows) {
		return agent.JournalEntry{}, false, nil
	}
	if err != nil {
		return agent.JournalEntry{}, false, err
	}
	return agent.JournalEntry{
		Name: row.Tool, Args: json.RawMessage(row.Args),
		Done: row.State == codeCallDone, Suspended: row.State == codeCallSuspended,
		Output: row.Output, Failure: row.Failure, Files: int(row.Files),
	}, true, nil
}

func (j journal) Begin(ctx context.Context, cell string, seq int, name string, args json.RawMessage) error {
	return j.store.BeginCodeCall(ctx, db.BeginCodeCallParams{
		RunID: j.run, CellKey: cell, Seq: int64(seq), Tool: name, Args: args,
	})
}

func (j journal) End(ctx context.Context, cell string, seq int, e agent.JournalEntry) error {
	state := codeCallDone
	if e.Suspended {
		state = codeCallSuspended
	}
	return j.store.EndCodeCall(ctx, db.EndCodeCallParams{
		RunID: j.run, CellKey: cell, Seq: int64(seq), Tool: e.Name, Args: e.Args,
		State: state, Output: e.Output, Failure: e.Failure, Files: int64(e.Files),
	})
}

// The most of a stopped script's account the model reads, and of one
// call's failure in it.
const (
	accountMax        = 4 << 10
	accountFailureMax = 200
)

// scriptAccount is what the model is told of a script its worker stopped
// during: which calls finished, and which may or may not have happened. ""
// when the script is not a run_code call's, or made no call.
func scriptAccount(ctx context.Context, s CodeStore, transcript string, call agent.ToolCall) (string, error) {
	if call.Name != agent.RunCodeToolName {
		return "", nil
	}
	var a struct {
		Source string `json:"source"`
	}
	// Arguments run_code refused leave nothing recorded.
	if err := json.Unmarshal(call.Arguments, &a); err != nil || a.Source == "" {
		return "", nil //nolint:nilerr // a script that never ran has no record
	}
	rows, err := s.ListCodeCellCalls(ctx, db.ListCodeCellCallsParams{
		Transcript: transcript, CellKey: agent.CellKey(call.ID, a.Source),
	})
	if err != nil {
		return "", fmt.Errorf("reading what script %s did: %w", call.ID, err)
	}
	if len(rows) == 0 {
		return "", nil
	}
	var finished, unknown []string
	for _, r := range rows {
		name := agent.Inner(agent.ToolCall{Name: r.Tool, Arguments: json.RawMessage(r.Args)}).Name
		switch r.State {
		case codeCallDone:
			line := fmt.Sprintf("  %d %s ok", r.Seq, name)
			if r.Failure != "" {
				line = fmt.Sprintf("  %d %s failed: %s", r.Seq, name, clipTo(oneLine(r.Failure), accountFailureMax))
			}
			finished = append(finished, line)
		case codeCallSuspended:
			finished = append(finished, fmt.Sprintf("  %d %s asked to wait, and was not made", r.Seq, name))
		default:
			unknown = append(unknown, fmt.Sprintf("%d %s", r.Seq, name))
		}
	}
	var b strings.Builder
	b.WriteString("The worker stopped during this script.")
	if len(finished) > 0 {
		b.WriteString(" These calls finished:\n" + strings.Join(finished, "\n"))
	}
	if len(unknown) > 0 {
		b.WriteString("\nThese may or may not have happened: " + strings.Join(unknown, ", "))
	}
	b.WriteString("\nDecide what is left; nothing was made again.")
	return clipTo(b.String(), accountMax), nil
}
