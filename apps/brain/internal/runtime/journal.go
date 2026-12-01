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
	BeginCodeCall(ctx context.Context, arg db.BeginCodeCallParams) (int64, error)
	EndCodeCall(ctx context.Context, arg db.EndCodeCallParams) error
	ListCodeCellCalls(ctx context.Context, arg db.ListCodeCellCallsParams) ([]db.ListCodeCellCallsRow, error)
	TranscriptRunAt(ctx context.Context, arg db.TranscriptRunAtParams) (uuid.UUID, error)
}

// The states a script's call ends in; begun, it is started (the query's).
const (
	codeCallDone      = "done"
	codeCallSuspended = "suspended"
)

// The most of a tool's name and of a failure the record keeps.
const (
	toolNameMax   = 64
	failureKeptAt = 200
)

var (
	errCallBegun = errors.New("the call was begun already")
	errNoReplay  = errors.New("a script's record keeps no results, so it is not run again from it")
)

// journal is one run's agent.CallJournal, keeping only what the account of a
// stopped script needs: no call's arguments or result. Each write is its own
// statement, so nothing is held open across a tool. A run's call ids are
// unique, as its gate's approvals already need, so no cell runs twice.
type journal struct {
	store CodeStore
	run   uuid.UUID
}

func (j journal) Open(ctx context.Context, cell string, now time.Time) (time.Time, error) {
	return j.store.OpenCodeCell(ctx, db.OpenCodeCellParams{RunID: j.run, CellKey: cell, StartedAt: now})
}

// Lookup refuses any call recorded: the record keeps no result to answer it
// with, and nothing in the brain runs a cell again, its gate never
// suspending a call. A cell run again stops there rather than make the call
// twice.
func (j journal) Lookup(ctx context.Context, cell string, seq int) (agent.JournalEntry, bool, error) {
	_, err := j.store.GetCodeCall(ctx, db.GetCodeCallParams{RunID: j.run, CellKey: cell, Seq: int64(seq)})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return agent.JournalEntry{}, false, nil
	case err != nil:
		return agent.JournalEntry{}, false, err
	}
	return agent.JournalEntry{}, false, errNoReplay
}

func (j journal) Begin(ctx context.Context, cell string, seq int, name string, args json.RawMessage) error {
	n, err := j.store.BeginCodeCall(ctx, db.BeginCodeCallParams{
		RunID: j.run, CellKey: cell, Seq: int64(seq), Tool: toolName(name, args),
	})
	if err == nil && n == 0 {
		return fmt.Errorf("call %d: %w", seq, errCallBegun)
	}
	return err
}

func (j journal) End(ctx context.Context, cell string, seq int, e agent.JournalEntry) error {
	state := codeCallDone
	if e.Suspended {
		state = codeCallSuspended
	}
	return j.store.EndCodeCall(ctx, db.EndCodeCallParams{
		RunID: j.run, CellKey: cell, Seq: int64(seq), Tool: toolName(e.Name, e.Args),
		State: state, Failure: clipTo(storable(oneLine(e.Failure)), failureKeptAt),
	})
}

// toolName is the tool a call reached, through call as well, on one line as
// a text column holds it: the script names it, and a newline in it would
// forge a line of the account.
func toolName(name string, args json.RawMessage) string {
	inner := agent.Inner(agent.ToolCall{Name: name, Arguments: args}).Name
	return clipTo(storable(oneLine(inner)), toolNameMax)
}

// storable is s as a Postgres text column takes it: valid UTF-8, no NUL.
func storable(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", "")
}

// scriptAccount is what the model is told of a script its worker stopped
// during: which calls finished, and which may or may not have happened. ""
// when the call is not a script, or no record of it is found. runOf is the
// run whose record it is, asked only of a script: false when none.
func scriptAccount(ctx context.Context, s CodeStore, call agent.ToolCall, runOf func() (uuid.UUID, bool, error)) (string, error) {
	if call.Name != agent.RunCodeToolName {
		return "", nil
	}
	var a struct {
		Source string `json:"source"`
	}
	// Arguments run_code refused never ran: no source, or none recorded under it.
	_ = json.Unmarshal(call.Arguments, &a)
	if a.Source == "" {
		return "", nil
	}
	run, found, err := runOf()
	if err != nil || !found {
		return "", err
	}
	rows, err := s.ListCodeCellCalls(ctx, db.ListCodeCellCallsParams{RunID: run, CellKey: agent.CellKey(call.ID, a.Source)})
	if err != nil {
		return "", fmt.Errorf("reading what script %s did: %w", call.ID, err)
	}
	return renderAccount(rows), nil
}

// The most of a stopped script's account the model reads, and of the calls
// each closing list names.
const (
	accountMax  = 4 << 10
	listedAtMax = 10
)

// renderAccount is the account of a script's calls, within accountMax. Its
// end, the calls that may or may not have happened, is the part that keeps a
// call from being made twice, so it is never cut: each list names at most
// listedAtMax calls of at most toolNameMax bytes, and the finished calls give
// way to it, the earliest dropped first.
func renderAccount(rows []db.ListCodeCellCallsRow) string {
	if len(rows) == 0 {
		return ""
	}
	var finished, waiting, unknown []string
	for _, r := range rows {
		switch r.State {
		case codeCallDone:
			line := fmt.Sprintf("  %d %s ok", r.Seq, r.Tool)
			if r.Failure != "" {
				line = fmt.Sprintf("  %d %s failed: %s", r.Seq, r.Tool, r.Failure)
			}
			finished = append(finished, line)
		case codeCallSuspended:
			waiting = append(waiting, fmt.Sprintf("%d %s", r.Seq, r.Tool))
		default: // started, or a state the record does not know: never claimed finished
			unknown = append(unknown, fmt.Sprintf("%d %s", r.Seq, r.Tool))
		}
	}

	const head = "The worker stopped during this script."
	var tail strings.Builder
	if len(waiting) > 0 {
		tail.WriteString("\nThese asked to wait, and were not made: " + listed(waiting))
	}
	if len(unknown) > 0 {
		tail.WriteString("\nThese may or may not have happened: " + listed(unknown))
	}
	tail.WriteString("\nDecide what is left; nothing was made again.")

	const intro, dropped = " These calls finished:", "\n  … %d earlier calls not shown"
	room := accountMax - len(head) - tail.Len() - len(intro) - len(fmt.Sprintf(dropped, len(finished)))
	first, used := len(finished), 0
	for first > 0 && used+len(finished[first-1])+1 <= room {
		used += len(finished[first-1]) + 1
		first--
	}

	var b strings.Builder
	b.WriteString(head)
	if len(finished) > 0 {
		b.WriteString(intro)
		if first > 0 {
			fmt.Fprintf(&b, dropped, first)
		}
		for _, line := range finished[first:] {
			b.WriteString("\n" + line)
		}
	}
	b.WriteString(tail.String())
	return b.String()
}

// listed is the first listedAtMax items, and how many more there are.
func listed(items []string) string {
	if len(items) <= listedAtMax {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s, and %d more", strings.Join(items[:listedAtMax], ", "), len(items)-listedAtMax)
}
