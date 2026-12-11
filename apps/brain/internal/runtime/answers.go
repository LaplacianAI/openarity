package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// maxAnswered caps what one approved call's result adds to the model's next
// message, as a report is capped.
const maxAnswered = 32 << 10

// whileYouWaited opens the catch-up message a resumed run's model reads first.
const whileYouWaited = "While you waited:\n\n"

// carryOn takes up each child that was running when the run's worker
// stopped, as the run resumes. Each carries on from its own transcript,
// together as a pattern that runs a turn's calls together ran them. A child
// whose call in the run's last turn was closed as ended reports as that
// call's result, so the run's model reads what it asked for rather than
// asking again; those reports are saved at once, as a child carried on to
// its end is never listed again. A child whose call was answered already,
// as one woken from a wait for room is, reports in reports, for the
// catch-up message. A child that beat since, or that could not be carried
// on, is left to the reap.
func (e *Executor) carryOn(ctx context.Context, row db.Run, msgs []agent.Message, l Lineage) ([]agent.Message, []string, error) {
	orphans, err := e.store.ListOrphanedChildren(ctx, db.ListOrphanedChildrenParams{
		ParentID: row.ID, StaleSeconds: e.lostAfter.Seconds(),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("reading which of run %s's delegates its worker left: %w", row.ID, err)
	}
	open := openCalls(msgs)
	var (
		g       errgroup.Group
		mu      sync.Mutex
		written []int
		reports []string
	)
	for _, c := range orphans {
		at, inCall := open[startingCall(c)]
		delete(open, startingCall(c)) // one child per call
		g.Go(func() error {
			said, ok, err := e.carry(ctx, row, c, l)
			if err != nil || !ok {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			if !inCall {
				reports = append(reports, said)
				return nil
			}
			// Each goroutine writes only its own call's message.
			msgs[at].Content = []agent.Content{{Type: agent.ContentText, Text: said}}
			written = append(written, at)
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, nil, err
	}
	if len(written) > 0 {
		if err := e.saveFrom(ctx, transcriptOf(row), slices.Min(written), msgs); err != nil {
			return nil, nil, fmt.Errorf("keeping what run %s's delegates reported: %w", row.ID, err)
		}
	}
	return msgs, reports, nil
}

// carry takes up one child its worker left and runs it to its report: false
// when it is not the run's to report, as it beat since or another worker took
// it. A store that fails to hand it over fails the run, as asking again could
// repeat what the child did. A child that fails to carry on costs the run
// nothing but its report, unless the worker is stopping, which stops the run.
func (e *Executor) carry(ctx context.Context, row, c db.Run, l Lineage) (string, bool, error) {
	taken, err := e.store.AdoptOrphan(ctx, db.AdoptOrphanParams{
		ID: c.ID, ParentID: row.ID, Worker: l.Worker, StaleSeconds: e.lostAfter.Seconds(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("taking up %s's run %s: %w", c.AgentName, c.ID, err)
	}
	got, err := e.takeUp(ctx, taken, l)
	if err != nil {
		if ctx.Err() != nil {
			return "", false, fmt.Errorf("carrying on %s's run %s: %w", c.AgentName, c.ID, err)
		}
		e.logger.WarnContext(ctx, "A delegate was not carried on; its call stays ended",
			"run", c.ID, "agent", c.AgentName, "err", err)
		return "", false, nil
	}
	if got.Status == "running" { // lost to another worker: it reports there
		return "", false, nil
	}
	return reportOf(ctx, e.store, got), true, nil
}

// withReports adds what children carried on outside a call reported to the
// catch-up message, making one when there was none.
func withReports(said []agent.Content, reports []string) []agent.Content {
	if len(reports) == 0 {
		return said
	}
	text := strings.Join(reports, "\n\n")
	if len(said) > 0 && said[0].Type == agent.ContentText && strings.HasPrefix(said[0].Text, whileYouWaited) {
		out := slices.Clone(said)
		out[0].Text += "\n\n" + text
		return out
	}
	return append([]agent.Content{{Type: agent.ContentText, Text: whileYouWaited + text}}, said...)
}

// openCalls are the calls of the transcript's last turn that closeCalls
// closed as ended, by call id, at their result's index: read as closeCalls
// writes them, past a trailing files message, the results directly after the
// turn's calls.
func openCalls(msgs []agent.Message) map[string]int {
	end := len(msgs)
	if end > 0 && msgs[end-1].Role == agent.RoleUser && msgs[end-1].Attached {
		end--
	}
	out := map[string]int{}
	for i := end - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != agent.RoleTool {
			break
		}
		if m.Text() == endedMidCall {
			out[m.ToolCallID] = i
		}
	}
	return out
}

// startingCall is the id of the call that started a child: its
// parent_tool_call is that id, then "#" and its own run's. A call id may hold
// a "#" of its own, so the cut is at the last.
func startingCall(child db.Run) string {
	if child.ParentToolCall == nil {
		return ""
	}
	call := *child.ParentToolCall
	if i := strings.LastIndex(call, "#"); i >= 0 {
		call = call[:i]
	}
	return call
}

// catchUp is what happened while a run waited, for its model to read before
// anything else: each child that waited carries on, to its report or to
// waiting again; each of the run's own requests that was answered is acted
// on, an approved call made then, with exactly the arguments that were
// approved; each of its waits for sandbox room that ended is told; and each
// question it asked is told with its answer, or that none came.
// Empty when nothing happened, as on a resume after a crash.
func (e *Executor) catchUp(ctx context.Context, row db.Run, built Built, l Lineage) ([]agent.Content, error) {
	var (
		parts []string
		files []agent.Content
	)

	children, err := e.store.ListWaitingChildren(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("reading which of run %s's delegates wait: %w", row.ID, err)
	}
	for _, c := range children {
		got, err := e.adopt(ctx, c, l)
		if err != nil {
			return nil, err
		}
		parts = append(parts, reportOf(ctx, e.store, got))
	}

	untold, err := e.store.ListUntoldApprovals(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("reading what run %s's requests came to: %w", row.ID, err)
	}
	ids := make([]uuid.UUID, 0, len(untold))
	for _, a := range untold {
		said, attached, err := e.answered(ctx, row, built, l.Worker, a)
		if err != nil {
			return nil, err
		}
		parts = append(parts, fmt.Sprintf("Your request to call %s (%s): %s", a.Tool, oneLine(a.Summary), said))
		// As a turn's own calls attach theirs: named by the call, after what
		// was said.
		call := agent.ToolCall{ID: a.CallID, Name: a.Tool}
		if m, ok := agent.Attached(map[string][]agent.Content{call.ID: attached}, []agent.ToolCall{call}); ok {
			files = append(files, m.Content...)
		}
		ids = append(ids, a.ID)
	}
	// Told once: a crash after this and before the transcript is saved loses
	// the telling, never repeats the call, which is spent.
	if len(ids) > 0 {
		if err := e.store.MarkApprovalsTold(context.WithoutCancel(ctx), ids); err != nil {
			return nil, fmt.Errorf("recording that run %s was told its answers: %w", row.ID, err)
		}
	}

	ended, waits, err := e.roomWaitsEnded(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	parts = append(parts, ended...)
	if len(waits) > 0 {
		if err := e.store.MarkRoomWaitsTold(context.WithoutCancel(ctx), waits); err != nil {
			return nil, fmt.Errorf("recording that run %s was told how its waits for room ended: %w", row.ID, err)
		}
	}

	answers, asked, err := e.questionsEnded(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	parts = append(parts, answers...)
	// Told once, as an approval's answer is.
	if len(asked) > 0 {
		if err := e.store.MarkQuestionsTold(context.WithoutCancel(ctx), asked); err != nil {
			return nil, fmt.Errorf("recording that run %s was told its answers: %w", row.ID, err)
		}
	}

	if len(parts) == 0 {
		return nil, nil
	}
	said := agent.Content{Type: agent.ContentText, Text: whileYouWaited + strings.Join(parts, "\n\n")}
	return append([]agent.Content{said}, files...), nil
}

// answered acts on one answer and says what came of it. An approved call is
// recorded as any call is, a tool_call and its tool_result, so the trace
// shows it was made, when, and what it returned.
func (e *Executor) answered(ctx context.Context, row db.Run, built Built, worker string, a db.Approval) (string, []agent.Content, error) {
	switch a.Status {
	case "denied":
		return declinedWith(a.Reason), nil, nil
	case "expired":
		return expiredCall, nil, nil
	case "cancelled":
		switch {
		case a.DecidedBy == nil:
			return cancelledCall, nil, nil
		case row.ParentRunID != nil:
			return supersededDeep, nil, nil
		}
		return supersededCall, nil, nil
	case "approved":
	default:
		return "", nil, fmt.Errorf("request %s is %s, which has no answer to act on", a.ID, a.Status)
	}

	tool, ok := built.answerable[a.Tool]
	if !ok {
		return "It was approved, but this run no longer has " + a.Tool + ", so it was not made.", nil, nil
	}
	// Spent before it is made: a crash during the call never makes it twice.
	if _, err := e.store.ClaimApprovalUse(ctx, a.ID); errors.Is(err, pgx.ErrNoRows) {
		return usedCall, nil, nil
	} else if err != nil {
		return "", nil, fmt.Errorf("spending the approval for %s: %w", a.Tool, err)
	}
	// A script's call is recorded under its script, as the call that asked was.
	parent, err := e.store.ToolCallParent(ctx, db.ToolCallParentParams{RunID: a.RunID, CallID: a.CallID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, fmt.Errorf("reading what made %s's call %s: %w", a.Tool, a.CallID, err)
	}
	if err := appendEvent(ctx, e.store, row.ID, worker, "tool_call", toolCallPayload{
		ID: a.CallID, Name: a.Tool, Arguments: string(a.Arguments), Parent: parent,
	}); err != nil {
		return "", nil, err
	}
	began := time.Now()
	result, callable, err := tool.Call(agent.WithToolCallID(ctx, a.CallID), a.Arguments)
	recorded := toolResultPayload{ID: a.CallID, Name: a.Tool, DurationMS: time.Since(began).Milliseconds(), Parent: parent}
	var (
		said     string
		attached []agent.Content
	)
	switch {
	case !callable:
		recorded.Error = "not callable here"
		said = "It was approved, but " + a.Tool + " cannot be called here, so it was not made."
	case err != nil:
		recorded.Error, _ = clip(err.Error())
		said = "A person approved it, and it was made, but it failed: " + recorded.Error
	default:
		out, cut := withinBytes(result.Output, maxAnswered)
		recorded.Output, recorded.Truncated = out, cut
		if cut {
			out += "\n[the result was cut at 32 KiB]"
		}
		said = "A person approved it, and it was made. Its result:\n" + out
		attached = result.Attach
	}
	if err := appendEvent(ctx, e.store, row.ID, worker, "tool_result", recorded); err != nil {
		return "", nil, err
	}
	return said, attached, nil
}

// withinBytes is s within limit bytes, cut at a character's start.
func withinBytes(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
