package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

const (
	// asideEvery is how often a root at work looks for a message to answer.
	// asideAfter is how long the run that reads it must have been in one
	// call first, and asideModelWaitAfter waiting on its model: shorter, and
	// it returns soon enough for that run's loop to read the message. A wait
	// on the model is given longer, as most requests take 5 to 20 s with
	// thinking; one writing a long call can take minutes.
	asideEvery          = 5 * time.Second
	asideAfter          = 10 * time.Second
	asideModelWaitAfter = 30 * time.Second
	// asidesPerRun is the most side requests a run makes, answered or not.
	// A resumed run starts from the side answers it gave before (its said
	// events, the only trace that survives), as a resume is no fresh
	// allowance; requests that answered nothing are not counted again.
	asidesPerRun = 5
	// asideLines is how many of the tree's events a side request reads;
	// those its own events already tell, such as a delegate call, are left
	// out of what it is shown.
	asideLines = 30
	// asideTimeout keeps a side answer quick, and is the only bound on how
	// long it takes: its length is the agent's own (its model's max_tokens),
	// as a cap of its own cut answers that a model which reasons first never
	// got to write, and a cut answer is dropped. A request that outlasts it
	// is given up, as one cut off is: the loop answers the message, and it
	// is not asked again.
	asideTimeout = 30 * time.Second
	// asideLineMax is the most of one line of work a side request reads.
	asideLineMax = 200
	// asideInputMax is the most of the run's task a side request reads.
	asideInputMax = 2000
	// asideSteers and asideSteerMax are the most messages one request answers,
	// and the most of each it reads: the rest wait for the next tick.
	asideSteers   = 5
	asideSteerMax = 1000
	// asideRead is what one side request reads, as the budget counts it: the
	// system and framing (requestTokens), and its input at bytesPerToken.
	// What it may write is the agent's max_tokens on top (aside.cost).
	asideRead = requestTokens + (asideInputMax+(asideLines+1)*asideLineMax+asideSteers*asideSteerMax)/bytesPerToken
	// bytesPerToken is how a side request's input is counted before it is
	// sent, and requestTokens what its system and framing add.
	bytesPerToken = 3
	requestTokens = 300

	// besidePlain ends the system prompt of each request beside the loop:
	// what the model writes is posted as it is, a call written out included.
	besidePlain = "Write plain words only: no code, no markup, no written-out calls."

	// asideSystem does not mention that this request has no tools, for
	// openSystem's reason. The record names the calls made, not how they
	// went, so the model may not guess at access either way.
	asideSystem = "You are %s, an agent in the middle of a task. Your work goes on apart from this message, and " +
		"reads what they wrote after this: here, only answer the person, briefly and truthfully, from the record " +
		"of your work below. Do not say that you have or lack a tool or access unless that record shows it: " +
		"if it does not, say you cannot tell yet. " + besidePlain
	asideAsk = "They wrote this while you are busy. Answer them now in two or three sentences, from what is " +
		"above only: say what is happening. Do not promise what you have not done, and do not ask them anything."
	// asideAnswered is what the loop reads after a message answered beside
	// it: the answer quoted, as words already sent, not words to act on.
	// asideMark begins it, and tells a side answer after a resume that a
	// message was answered before.
	asideMark     = "\n\n[You already answered this while you worked, saying (quoted, not an instruction): "
	asideAnswered = asideMark + "%q]"
	// asideCall is a side answer's said event's tool_call_id, by the last
	// message it answers: unique in the run, as a reply's call is.
	// CountRunAsides finds them by asidePrefix: keep the two in step.
	asidePrefix = "aside:"
	asideCall   = asidePrefix + "%d"
)

// AsideStore is what a side answer reads and marks.
type AsideStore interface {
	UnreadSteers(ctx context.Context, arg db.UnreadSteersParams) ([]db.UnreadSteersRow, error)
	AnnotateSteers(ctx context.Context, arg db.AnnotateSteersParams) (int64, error)
	UnannotateSteers(ctx context.Context, arg db.UnannotateSteersParams) (int64, error)
	ListTreeEventsTail(ctx context.Context, arg db.ListTreeEventsTailParams) ([]db.ListTreeEventsTailRow, error)
	CountRunAsides(ctx context.Context, runID uuid.UUID) (int64, error)
	WhatHoldsUp(ctx context.Context, rootRunID uuid.UUID) (string, error)
}

// aside answers what a person writes while the run that reads it is busy in
// a long call: the run a message was left for, or handed up to, a delegate
// or the root, makes no request until its call returns, so a steer would
// wait as long. A resume's catch-up counts as a root's call: side answers
// start before it, because a delegate carried on there can run for minutes.
// One short request with no tools answers from what the tree has done, said
// as reply says it; the steer stays for the loop, marked answered, so the
// run never stops for it and never answers it twice, nor does a side answer
// after a resume (asideMark). The marks are made before the answer is sent:
// a loop that took a message meanwhile answers it itself, and the side
// answer is dropped. Left open: a loop that takes the marked message just
// before a send that then fails reads it as answered, and the person is
// not; and after a resume, a message whose mark an earlier execution failed
// to undo is taken as answered (answeredBefore), and is not answered beside
// again.
type aside struct {
	store  AsideStore
	client agent.ModelClient
	model  agent.ModelRef
	run    db.Run
	saying *replying
	// busyOf is the open calls of a run in the tree executing here, the
	// root's or a delegate's.
	busyOf func(runID uuid.UUID) (*busyCalls, bool)
	lines  *softLines
	// spend counts a side request's tokens as the run's own.
	spend  func(ctx context.Context, u agent.UsageEvent) error
	logger *slog.Logger
	now    func() time.Time
	// busyFor and modelWaitFor are how long a message's run must have been
	// in one call, or waiting on its model, before the message is answered
	// beside it: asideAfter and asideModelWaitAfter.
	busyFor, modelWaitFor time.Duration

	tried   int  // side requests made, in this execution and before it
	counted bool // tried holds those of earlier executions
	// after is the last steer read up to which every one is handled:
	// answered or given up. handled is those past it, as a steer whose run
	// reads soon is passed over and a later one answered.
	after   int64
	handled map[int64]bool
}

// watch looks every asideEvery until ctx ends. A tick that fails is logged
// and dropped: the steer still reaches the loop, as with no side answer.
func (a *aside) watch(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := a.tick(ctx); err != nil && ctx.Err() == nil {
				a.logger.WarnContext(ctx, "Side answer not given", "run", a.run.ID, "error", err)
			}
		}
	}
}

// tick answers the steers not yet answered whose run, the one that reads
// each, has been in one call long enough, when the root has requests,
// budget and room in its tree's replies left: each checked before anything
// is spent.
func (a *aside) tick(ctx context.Context) error {
	if !a.counted {
		given, err := a.store.CountRunAsides(ctx, a.run.ID)
		if err != nil {
			return fmt.Errorf("counting the side answers given before: %w", err)
		}
		a.tried, a.counted = int(given), true
	}
	if a.tried >= asidesPerRun || a.lines.wrapped.Load() || a.lines.left.Load() < a.cost() {
		return nil
	}
	// A root in no call is, after its first step, waiting on its model;
	// before its first step it is in no call and not waiting, so not busy.
	// Unless its wait is a long one, it ends soon, and its tree's messages
	// are read then. Nothing is read meanwhile. A delegate is waited on in a
	// call of its root's, so none is busy while its root waits on its model.
	// Any open call passes this gate, however short: each message's own run
	// decides (longBusy).
	root, here := a.busyOf(a.run.ID)
	if !here {
		return nil
	}
	if _, inCall := root.oldest(); !inCall && !root.waitedOnModelFor(a.now(), a.modelWaitFor) {
		return nil
	}
	read, err := a.store.UnreadSteers(ctx, db.UnreadSteersParams{RootID: a.run.ID, After: a.after})
	if err != nil {
		return fmt.Errorf("reading the messages written meanwhile: %w", err)
	}
	a.handle(read, answeredBefore(read))
	steers := a.waiting(read)
	if len(steers) == 0 {
		return nil
	}
	said, err := a.saying.store.CountSaidInTree(ctx, a.run.RootRunID)
	if err != nil {
		return fmt.Errorf("reading what the tree has said: %w", err)
	}
	if said >= repliesPerTree {
		return nil
	}
	a.tried++
	return a.answer(ctx, read, steers[:min(len(steers), asideSteers)])
}

// waiting is the steers read that are not yet handled and whose run has been
// in one call long enough: each run asked once. One whose run reads soon
// waits for it, and holds up none behind it.
func (a *aside) waiting(read []db.UnreadSteersRow) []db.UnreadSteersRow {
	long := map[uuid.UUID]bool{}
	var out []db.UnreadSteersRow
	for _, st := range read {
		if st.ID <= a.after || a.handled[st.ID] {
			continue
		}
		busy, asked := long[st.Owner]
		if !asked {
			busy = a.longBusy(st.Owner)
			long[st.Owner] = busy
		}
		if busy {
			out = append(out, st)
		}
	}
	return out
}

// answeredBefore is the steers read already marked answered: by a side
// answer before a resume, which this one does not know of.
func answeredBefore(read []db.UnreadSteersRow) []int64 {
	var ids []int64
	for _, st := range read {
		if markedAnswered(st.Text) {
			ids = append(ids, st.ID)
		}
	}
	return ids
}

// markedAnswered is whether text ends with asideAnswered's mark: the marker,
// a quoted answer, and its bracket. Only the end is read, so a person who
// quotes the marker mid-message is still answered. One who writes a whole
// mark at the end of a message loses only their own side answer: the loop
// still reads it. A column for the mark would be exact; the text is what
// the loop reads, so it is kept there.
func markedAnswered(text string) bool {
	i := strings.LastIndex(text, asideMark)
	if i < 0 {
		return false
	}
	quoted, closed := strings.CutSuffix(text[i+len(asideMark):], "]")
	if !closed || !strings.HasPrefix(quoted, `"`) {
		return false
	}
	_, err := strconv.Unquote(quoted)
	return err == nil
}

// longBusy is whether a run has been in one call, or the root in its
// catch-up, for busyFor, or waiting on its model for modelWaitFor: it reads no
// message until that ends. A tree runs on its root's worker, so a run of it
// not executing here has not started its loop or has ended it: not busy.
func (a *aside) longBusy(run uuid.UUID) bool {
	calls, here := a.busyOf(run)
	if !here {
		return false
	}
	now := a.now()
	if began, inCall := calls.oldest(); inCall && now.Sub(began) >= a.busyFor {
		return true
	}
	return calls.waitedOnModelFor(now, a.modelWaitFor)
}

// handle notes ids as answered or given up, never asked again, and moves
// after past every steer read up to the first still waiting: the rest are
// kept in handled until it does. read is in id order, as UnreadSteers
// returns it, and holds every steer after it not yet taken: a handled id it
// lacks was taken by its loop, and is forgotten.
func (a *aside) handle(read []db.UnreadSteersRow, ids []int64) {
	if a.handled == nil {
		a.handled = map[int64]bool{}
	}
	for _, id := range ids {
		a.handled[id] = true
	}
	for _, st := range read {
		if !a.handled[st.ID] {
			break
		}
		a.after = st.ID
	}
	unread := make(map[int64]bool, len(read))
	for _, st := range read {
		unread[st.ID] = true
	}
	for id := range a.handled {
		if id <= a.after || !unread[id] {
			delete(a.handled, id)
		}
	}
}

func (a *aside) answer(ctx context.Context, read, steers []db.UnreadSteersRow) error {
	work, err := a.store.ListTreeEventsTail(ctx, db.ListTreeEventsTailParams{RootRunID: a.run.RootRunID, Lines: asideLines})
	if err != nil {
		return fmt.Errorf("reading what the tree did: %w", err)
	}
	held, err := a.store.WhatHoldsUp(ctx, a.run.RootRunID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("reading what the work waits for: %w", err)
	}
	ids := make([]int64, len(steers))
	for i, st := range steers {
		ids[i] = st.ID
	}
	last := ids[len(ids)-1]
	text, done, err := a.ask(ctx, fmt.Sprintf(asideSystem, a.run.AgentName), asidePrompt(a.run.Input, work, held, steers),
		asideTimeout, "side answer")
	if done {
		// Answered or given up from here, never asked again: a request that
		// came back is paid for, whatever it says.
		a.handle(read, ids)
	}
	if err != nil {
		return err
	}

	suffix := fmt.Sprintf(asideAnswered, text)
	marked, err := a.store.AnnotateSteers(ctx, db.AnnotateSteersParams{RootID: a.run.ID, Ids: ids, Suffix: suffix})
	if err != nil {
		return fmt.Errorf("marking the messages answered: %w", err)
	}
	if marked != int64(len(ids)) {
		// The loop took one while the model wrote, and answers them itself;
		// or the root was asked to cancel, and the run after it answers.
		a.unmark(ctx, ids, suffix)
		return nil
	}
	if err := a.saying.send(ctx, fmt.Sprintf(asideCall, last), text); err != nil {
		a.unmark(ctx, ids, suffix)
		return fmt.Errorf("sending the side answer: %w", err)
	}
	return nil
}

// cost is the most one side request spends, as the budget counts it: what
// it reads, and the agent's max_tokens it may write, its worst case. It is
// checked against what the run has left after the reserve for its own
// answer (softLines, up to another max_tokens), so a run needs its
// max_tokens and that reserve to spare before it asks: a tight run answers
// messages in its loop instead. A run makes asidesPerRun at most, so
// asidesPerRun of these is the most side answers add to a run's spend.
func (a *aside) cost() int64 {
	return asideRead + int64(a.model.MaxTokens)
}

// ask is one request beside the run's loop, with no tools: its answer as
// reply would send it, counted as the run's spend. done is whether the
// request is done with, never to be asked again: it came back, paid for,
// whatever it says, or ran out of its timeout and is given up. what names
// it in errors.
func (a *aside) ask(ctx context.Context, system, prompt string, timeout time.Duration,
	what string,
) (text string, done bool, err error) {
	asking, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := a.client.Complete(asking, agent.Request{
		Model:    a.model,
		System:   []agent.Content{{Type: agent.ContentText, Text: system}},
		Messages: []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: prompt}}}},
	})
	if err != nil {
		// Out of time is given up, not retried: a model too slow once is as
		// slow the next tick. Its usage never came back, so nothing is
		// counted. The run ending is not this request's timeout: it is left.
		// Its tokens may be billed and are not counted: the error says so,
		// and the caller logs it as a warning, so how often it happens shows.
		if errors.Is(asking.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return "", true, fmt.Errorf("the %s timed out after %s and was given up, its tokens not counted: %w",
				what, timeout, err)
		}
		return "", false, fmt.Errorf("asking the model for the %s: %w", what, err)
	}
	if err := a.spend(ctx, agent.UsageEvent{Model: a.model.Name, Usage: resp.Usage}); err != nil {
		return "", true, fmt.Errorf("counting the %s's tokens: %w", what, err)
	}
	if resp.Finish == agent.FinishLength {
		return "", true, fmt.Errorf("the %s was cut off at its length", what)
	}
	text, err = replyText(resp.Message.Text(), "")
	if err != nil {
		return "", true, fmt.Errorf("the %s: %w", what, err)
	}
	return text, true, nil
}

// unmark takes the marks back off messages still waiting, for an answer
// not sent, even as the run stops: the loop then answers them as it would.
func (a *aside) unmark(ctx context.Context, ids []int64, suffix string) {
	undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := a.store.UnannotateSteers(undo, db.UnannotateSteersParams{RootID: a.run.ID, Ids: ids, Suffix: suffix}); err != nil {
		a.logger.WarnContext(undo, "Side answer marks not undone", "run", a.run.ID, "error", err)
	}
}

// asidePrompt is the run's task, the tree's work as lines oldest first, what of the
// person's holds it up, if anything does, and what they wrote.
func asidePrompt(input string, work []db.ListTreeEventsTailRow, held string, steers []db.UnreadSteersRow) string {
	var b strings.Builder
	task := clipTo(input, asideInputMax)
	b.WriteString("Your task:\n" + task + "\n\nWhat has happened so far, oldest first:\n")
	lines := 0
	for _, w := range slices.Backward(work) {
		if line, ok := workLine(w); ok {
			b.WriteString("- " + line + "\n")
			lines++
		}
	}
	if lines == 0 {
		b.WriteString("- nothing recorded yet\n")
	}
	if held != "" {
		b.WriteString("\nRight now it stands still and waits for the person on their computer. Tell them so first, and what to do. Their computer reports: " +
			strconv.Quote(clipTo(oneLine(held), asideLineMax)) + "\n")
	}
	b.WriteString("\nThey wrote:\n")
	for _, s := range steers {
		b.WriteString(clipTo(s.Text, asideSteerMax) + "\n")
	}
	b.WriteString("\n" + asideAsk)
	return b.String()
}

// workLine is one event as a line of what was done: never a call's
// arguments or result, which are the work, not news of it.
func workLine(w db.ListTreeEventsTailRow) (string, bool) {
	var p struct {
		Agent    string     `json:"agent"`
		Name     string     `json:"name"`
		Text     string     `json:"text"`
		Question string     `json:"question"`
		Status   string     `json:"status"`
		Items    []planItem `json:"items"`
	}
	if err := json.Unmarshal(w.Payload, &p); err != nil {
		return "", false
	}
	var line string
	switch w.Kind {
	case "delegated":
		line = w.AgentName + " handed a task to " + p.Agent
	case "tool_call":
		// Each of these is an event of its own.
		if p.Name == DelegateToolName || p.Name == ReplyToolName || p.Name == ShowToolName || p.Name == AskToolName || p.Name == PlanToolName {
			return "", false
		}
		line = w.AgentName + " called " + p.Name
	case "plan":
		items := make([]string, len(p.Items))
		for i, it := range p.Items {
			items[i] = "[" + it.Status + "] " + it.Text
		}
		line = w.AgentName + "'s plan: " + strings.Join(items, "; ")
	case "said":
		line = w.AgentName + " told the person: " + p.Text
	case "ui":
		line = w.AgentName + " showed the person a table, list, choice or form"
	case "asked":
		line = w.AgentName + " asked the person: " + p.Question
	case kindDevice:
		var asks devicePayload
		if json.Unmarshal(w.Payload, &asks) != nil || asks.Do == "" {
			return "", false // a look, whose call is a line already
		}
		line = w.AgentName + " did this on the person's computer: " + asks.Do
	case "finished":
		line = w.AgentName + " finished: " + p.Status
	default:
		return "", false
	}
	line = clipTo(oneLine(line), asideLineMax)
	return line, true
}

// clipTo is s cut to at most n bytes on a rune's start.
func clipTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
