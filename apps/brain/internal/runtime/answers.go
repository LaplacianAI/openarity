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
	"github.com/LaplacianAI/openarity/sdk/agent/patterns"
)

// maxAnswered caps what one approved call's result adds to the model's next
// message, as a report is capped.
const maxAnswered = 32 << 10

// whileYouWaited opens the catch-up message a resumed run's model reads first.
const whileYouWaited = "While you waited:\n\n"

// delegatesAtOnce is how many of a run's delegates it takes back at once on
// a resume: as many as a turn's calls run together.
const delegatesAtOnce = patterns.CallsAtOnce

// eachAtOnce runs each for 0 to n-1, delegatesAtOnce at a time, in order as
// slots free, and returns once every one it started has ended. Once one
// fails, or ctx ends, it starts no more: those started run on under ctx, as
// cutting a delegate off mid-call would leave it running with no worker until
// the reap. Its error is the first failure, as each returned it: each names
// its own. Else, if ctx ended, ctx's cause, after what: some may never have
// started, and none names the run. Else nil.
func eachAtOnce(ctx context.Context, what string, n int, each func(i int) error) error {
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(delegatesAtOnce)
	for i := range n {
		g.Go(func() error {
			select {
			case <-gctx.Done(): // a failure or a cancel freed this slot
				return nil
			default:
			}
			return each(i)
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%s: %w", what, context.Cause(ctx))
	}
	return nil
}

// carryOn takes up each child that was running when the run's worker
// stopped, as the run resumes. Each carries on from its own transcript,
// together as a turn's delegate calls run, delegatesAtOnce at a time. A child
// whose call in the run's last turn was closed as ended reports as that
// call's result, so the run's model reads what it asked for rather than
// asking again; those reports are saved at once, as a child carried on to
// its end is never listed again. A child whose call was answered already,
// as one woken from a wait for room is, reports in reports, in the order of
// their rows (created_at, then id: not always the order the model called
// them in, as siblings start at once), for the catch-up message, which the
// caller saves at once for the same reason. A child that beat since, or that
// could not be carried on, is left to the reap. A store that fails one
// carries on no more: those started end, what they reported in their calls
// is kept, and the error ends the run.
// carried is what carrying on left the run to read: its transcript with the
// reports written into their calls, the reports for the catch-up, and
// whether any was written into a call, which tells the run something new.
type carried struct {
	msgs    []agent.Message
	reports []string
	inCalls bool
}

func (e *Executor) carryOn(ctx context.Context, row db.Run, msgs []agent.Message, l Lineage) (carried, error) {
	listed, err := e.store.ListOrphanedChildren(ctx, db.ListOrphanedChildrenParams{
		ParentID: row.ID, StaleSeconds: e.lostAfter.Seconds(),
	})
	if err != nil {
		return carried{}, fmt.Errorf("reading which of run %s's delegates its worker left: %w", row.ID, err)
	}
	// One in the background carries on in the background: its call was
	// answered at its start, and its report comes as a note.
	orphans := make([]db.Run, 0, len(listed))
	for _, c := range listed {
		if !c.Background {
			orphans = append(orphans, c)
			continue
		}
		if err := e.carryInBackground(ctx, row, c, l); err != nil {
			return carried{}, err
		}
	}
	// The message each orphan's report goes in, if its call is open: one
	// child per call, the first by row.
	type answers struct {
		at     int
		inCall bool
	}
	open := openCalls(msgs)
	calls := make([]answers, len(orphans))
	for i, c := range orphans {
		calls[i].at, calls[i].inCall = open[startingCall(c)]
		delete(open, startingCall(c))
	}
	var (
		mu      sync.Mutex
		written []int
	)
	reports := make([]string, len(orphans)) // by orphan, not by which ends first
	failed := eachAtOnce(ctx, fmt.Sprintf("carrying on run %s's delegates", row.ID), len(orphans), func(i int) error {
		said, ok, err := e.carry(ctx, row, orphans[i], l)
		if err != nil || !ok {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		if !calls[i].inCall {
			reports[i] = said
			return nil
		}
		// Each orphan writes only its own call's message.
		msgs[calls[i].at].Content = []agent.Content{{Type: agent.ContentText, Text: said}}
		written = append(written, calls[i].at)
		return nil
	})
	if len(written) > 0 {
		// Kept even when the run ends here: a child carried on to its end
		// is never listed again, so a report not kept is lost.
		if err := e.saveFrom(context.WithoutCancel(ctx), transcriptOf(row), slices.Min(written), msgs); err != nil {
			return carried{}, errors.Join(failed, fmt.Errorf("keeping what run %s's delegates reported: %w", row.ID, err))
		}
	}
	if failed != nil {
		return carried{}, failed
	}
	return carried{
		msgs:    msgs,
		reports: slices.DeleteFunc(reports, func(r string) bool { return r == "" }),
		inCalls: len(written) > 0,
	}, nil
}

// carryInBackground takes up a background delegate its worker left, and
// runs it on in the background again. One that beat since, or that another
// worker took, is not this run's to carry: no row, nothing done. A store
// that fails to hand it over fails the run, as carry's does.
func (e *Executor) carryInBackground(ctx context.Context, row, c db.Run, l Lineage) error {
	taken, err := e.store.AdoptOrphan(ctx, db.AdoptOrphanParams{
		ID: c.ID, ParentID: row.ID, Worker: l.Worker, StaleSeconds: e.lostAfter.Seconds(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("taking up %s's run %s: %w", c.AgentName, c.ID, err)
	}
	return e.runInBackground(ctx, taken, childLineage(taken, l))
}

// childLineage is l as child's own: its agent added to the chain, as takeUp
// adds it.
func childLineage(child db.Run, l Lineage) Lineage {
	if child.AgentID != nil {
		l.Chain = append(slices.Clone(l.Chain), *child.AgentID)
	}
	return l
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
// waiting again, together as a turn's delegate calls run, its report in the
// order of their rows; each of the run's own requests that was answered is
// acted on, an approved call made then, with exactly the arguments that were
// approved; each of its waits for sandbox room that ended is told; and each
// question it asked is told with its answer, or that none came. Empty when
// nothing happened, as on a resume after a crash. caughtUp makes the message
// of it, and marked records it told once that is kept.
//
// A child that cannot be taken back takes back no more, and fails the run
// once those taken back have ended. Their reports are not read, as the run
// fails: unlike carryOn's, which are written into calls and kept, they were
// to be told in the catch-up, which is never made.
func (e *Executor) catchUp(ctx context.Context, row db.Run, built Built, l Lineage) (caught, error) {
	var told caught

	listed, err := e.store.ListWaitingChildren(ctx, row.ID)
	if err != nil {
		return caught{}, fmt.Errorf("reading which of run %s's delegates wait: %w", row.ID, err)
	}
	// One in the background that waited, for sandbox room, carries on in
	// the background: its report comes as a note, never in this catch-up.
	children := make([]db.Run, 0, len(listed))
	for _, c := range listed {
		if !c.Background {
			children = append(children, c)
			continue
		}
		// One another worker took first is not this run's, as in carryOn.
		taken, err := e.store.AdoptChild(ctx, db.AdoptChildParams{ID: c.ID, Worker: l.Worker})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return caught{}, fmt.Errorf("taking up %s's run %s: %w", c.AgentName, c.ID, err)
		}
		if err := e.runInBackground(ctx, taken, childLineage(taken, l)); err != nil {
			return caught{}, err
		}
	}
	reports := make([]string, len(children)) // by child, not by which ends first
	err = eachAtOnce(ctx, fmt.Sprintf("taking back run %s's delegates", row.ID), len(children), func(i int) error {
		got, err := e.adopt(ctx, children[i], l)
		if err != nil {
			return err
		}
		reports[i] = reportOf(ctx, e.store, got)
		return nil
	})
	if err != nil {
		return caught{}, err
	}
	told.parts = append(told.parts, reports...)

	untold, err := e.store.ListUntoldApprovals(ctx, row.ID)
	if err != nil {
		return caught{}, fmt.Errorf("reading what run %s's requests came to: %w", row.ID, err)
	}
	for _, a := range untold {
		said, attached, err := e.answered(ctx, row, built, l.Worker, a)
		if err != nil {
			return caught{}, err
		}
		told.parts = append(told.parts, fmt.Sprintf("Your request to call %s (%s): %s", a.Tool, oneLine(a.Summary), said))
		// As a turn's own calls attach theirs: named by the call, after what
		// was said.
		call := agent.ToolCall{ID: a.CallID, Name: a.Tool}
		if m, ok := agent.Attached(map[string][]agent.Content{call.ID: attached}, []agent.ToolCall{call}); ok {
			told.files = append(told.files, m.Content...)
		}
		told.approvals = append(told.approvals, a.ID)
	}

	ended, waits, err := e.roomWaitsEnded(ctx, row.ID)
	if err != nil {
		return caught{}, err
	}
	told.parts, told.waits = append(told.parts, ended...), waits

	answers, asked, err := e.questionsEnded(ctx, row.ID)
	if err != nil {
		return caught{}, err
	}
	told.parts, told.questions = append(told.parts, answers...), asked
	return told, nil
}

// caught is what a resumed run caught up on: the parts its model is told,
// the files they attach, and the answers and waits told in them, which
// marked records as told once the catch-up is kept.
type caught struct {
	parts                       []string
	files                       []agent.Content
	approvals, waits, questions []uuid.UUID
}

// marked records that the run was told what it caught up on, once the
// telling is kept: an answer marked before then would be lost with a worker
// that stops, never told. Told once: an approved call is spent as it is
// made, so a telling repeated after a stop says it was made already.
func (e *Executor) marked(ctx context.Context, row db.Run, c caught) error {
	ctx = context.WithoutCancel(ctx)
	if len(c.approvals) > 0 {
		if err := e.store.MarkApprovalsTold(ctx, c.approvals); err != nil {
			return fmt.Errorf("recording that run %s was told its answers: %w", row.ID, err)
		}
	}
	if len(c.waits) > 0 {
		if err := e.store.MarkRoomWaitsTold(ctx, c.waits); err != nil {
			return fmt.Errorf("recording that run %s was told how its waits for room ended: %w", row.ID, err)
		}
	}
	if len(c.questions) > 0 {
		if err := e.store.MarkQuestionsTold(ctx, c.questions); err != nil {
			return fmt.Errorf("recording that run %s was told its answers: %w", row.ID, err)
		}
	}
	return nil
}

// caughtUp is the message a resumed run's model reads first: each part of
// what happened while it waited, then the files they attach. None when
// nothing happened.
func caughtUp(parts []string, files []agent.Content) []agent.Content {
	if len(parts) == 0 {
		return nil
	}
	said := agent.Content{Type: agent.ContentText, Text: whileYouWaited + strings.Join(parts, "\n\n")}
	return append([]agent.Content{said}, files...)
}

// verdict is what an answer says to the run that asked: yes, to make the call,
// or what the model reads of why it was not made. A request with no answer
// yet has none to act on. Shared by a resume's catch-up and a call waiting in
// place, so the two never say it differently.
func verdict(run db.Run, a db.Approval) (said string, yes bool, err error) {
	switch a.Status {
	case "approved":
		return "", true, nil
	case "denied":
		return declinedWith(a.Reason), false, nil
	case "expired":
		return expiredCall, false, nil
	case "cancelled":
		switch {
		case a.DecidedBy == nil:
			return cancelledCall, false, nil
		case !isTopLevel(run):
			return supersededDeep, false, nil
		}
		return supersededCall, false, nil
	}
	return "", false, fmt.Errorf("request %s is %s, which has no answer to act on", a.ID, a.Status)
}

// spender is what spends an approval: the executor's store, or a wait's.
type spender interface {
	ClaimApprovalUse(ctx context.Context, id uuid.UUID) (db.Approval, error)
}

// spend spends a's approval before its call is made, so a crash during the
// call never makes it twice: used is one spent already, whose call was made.
func spend(ctx context.Context, s spender, a db.Approval) (used bool, err error) {
	_, err = s.ClaimApprovalUse(ctx, a.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("spending the approval for %s: %w", a.Tool, err)
	}
	return false, nil
}

// answered acts on one answer and says what came of it. An approved call is
// recorded as any call is, a tool_call and its tool_result, so the trace
// shows it was made, when, and what it returned.
func (e *Executor) answered(ctx context.Context, row db.Run, built Built, worker string, a db.Approval) (string, []agent.Content, error) {
	if no, yes, err := verdict(row, a); err != nil || !yes {
		return no, nil, err
	}
	tool, ok := built.answerable[a.Tool]
	if !ok {
		return "It was approved, but this run no longer has " + a.Tool + ", so it was not made.", nil, nil
	}
	if used, err := spend(ctx, e.store, a); err != nil || used {
		return usedCall, nil, err
	}
	// A script's call is recorded under its script, as the call that asked was.
	parent, err := e.store.ToolCallParent(ctx, db.ToolCallParentParams{RunID: a.RunID, CallID: a.CallID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, fmt.Errorf("reading what made %s's call %s: %w", a.Tool, a.CallID, err)
	}
	if err := e.note(ctx, row.ID, worker, "tool_call", toolCallPayload{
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
	if err := e.note(ctx, row.ID, worker, "tool_result", recorded); err != nil {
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
