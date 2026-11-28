package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

const (
	// asideEvery is how often a root busy in a call looks for a message to
	// answer, and asideAfter how long the call must have run first: a
	// shorter one returns soon enough for the loop to read the message.
	asideEvery = 5 * time.Second
	asideAfter = 10 * time.Second
	// asidesPerRun is the most side requests a run makes, answered or not.
	asidesPerRun = 5
	// asideLines is how much of the tree's work a side request is shown.
	asideLines = 30
	// asideMaxTokens and asideTimeout keep a side answer short and quick.
	asideMaxTokens = 300
	asideTimeout   = 30 * time.Second
	// asideLineMax is the most of one line of work a side request reads.
	asideLineMax = 200
	// asideInputMax is the most of the run's task a side request reads.
	asideInputMax = 2000

	asideSystem = "You are %s, an agent in the middle of a task. You cannot stop, and you have no tools now: " +
		"you can only answer the person, briefly and truthfully, from the record of your work below."
	asideAsk = "They wrote this while you are busy. Answer them now in two or three sentences, from what is " +
		"above only: say what is happening. Do not promise what you have not done, and do not ask them anything."
	// asideAnswered is what the loop reads after a message answered beside it.
	asideAnswered = "\n\n[You already answered this while you worked: %s]"
)

// AsideStore is what a side answer reads and marks.
type AsideStore interface {
	UnreadSteers(ctx context.Context, arg db.UnreadSteersParams) ([]db.UnreadSteersRow, error)
	AnnotateSteer(ctx context.Context, arg db.AnnotateSteerParams) (int64, error)
	ListTreeEventsTail(ctx context.Context, arg db.ListTreeEventsTailParams) ([]db.ListTreeEventsTailRow, error)
}

// aside answers what a person writes while a root that answers them is busy
// in a long call, a delegate's most often: its loop makes no request until
// the call returns, so a steer would wait as long. One short request with no
// tools answers from what the tree has done, said as reply says it; the
// steer stays for the loop, marked answered, so the run never stops for it
// and never answers it twice.
type aside struct {
	store  AsideStore
	client agent.ModelClient
	model  agent.ModelRef
	run    db.Run
	saying *replying
	calls  *busyCalls
	lines  *softLines
	// spend counts a side request's tokens as the run's own.
	spend  func(ctx context.Context, u agent.UsageEvent) error
	logger *slog.Logger
	now    func() time.Time
	// busyFor is how long a call must have run before a message is
	// answered beside it: asideAfter.
	busyFor time.Duration

	tried int   // side requests made
	after int64 // the last steer answered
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

// tick answers the steers not yet answered, when the run is busy in a call
// long enough and has requests and budget left.
func (a *aside) tick(ctx context.Context) error {
	if a.tried >= asidesPerRun || a.lines.wrapped.Load() {
		return nil
	}
	began, busy := a.calls.oldest()
	if !busy || a.now().Sub(began) < a.busyFor {
		return nil
	}
	steers, err := a.store.UnreadSteers(ctx, db.UnreadSteersParams{RunID: a.run.ID, After: a.after})
	if err != nil {
		return fmt.Errorf("reading the messages written meanwhile: %w", err)
	}
	if len(steers) == 0 {
		return nil
	}
	a.tried++
	return a.answer(ctx, steers)
}

func (a *aside) answer(ctx context.Context, steers []db.UnreadSteersRow) error {
	work, err := a.store.ListTreeEventsTail(ctx, db.ListTreeEventsTailParams{RootRunID: a.run.RootRunID, Lines: asideLines})
	if err != nil {
		return fmt.Errorf("reading what the tree did: %w", err)
	}
	model := a.model
	model.MaxTokens = asideMaxTokens
	asking, cancel := context.WithTimeout(ctx, asideTimeout)
	defer cancel()
	resp, err := a.client.Complete(asking, agent.Request{
		Model:    model,
		System:   []agent.Content{{Type: agent.ContentText, Text: fmt.Sprintf(asideSystem, a.run.AgentName)}},
		Messages: []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: asidePrompt(a.run.Input, work, steers)}}}},
	})
	if err != nil {
		return fmt.Errorf("asking the model: %w", err)
	}
	if err := a.spend(ctx, agent.UsageEvent{Model: model.Name, Usage: resp.Usage}); err != nil {
		return fmt.Errorf("counting the side answer's tokens: %w", err)
	}
	text, err := replyText(resp.Message.Text(), "")
	if err != nil {
		return fmt.Errorf("the side answer: %w", err)
	}

	// From here each steer is answered or given up, never asked again.
	last := steers[len(steers)-1].ID
	a.after = last
	seq, err := a.saying.say(ctx, fmt.Sprintf("aside:%d", last), text)
	if err != nil {
		return err
	}
	if a.saying.toChannel {
		if err := a.saying.post(ctx, seq, text); err != nil {
			// Not posted: the loop answers it as if nothing had.
			return err
		}
	}
	suffix := fmt.Sprintf(asideAnswered, text)
	for _, s := range steers {
		// No row: the loop took it first, and reads it as it was.
		if _, err := a.store.AnnotateSteer(ctx, db.AnnotateSteerParams{ID: s.ID, Suffix: suffix}); err != nil {
			return fmt.Errorf("marking message %d answered: %w", s.ID, err)
		}
	}
	return nil
}

// asidePrompt is the run's task, the tree's work as lines oldest first, and
// what the person wrote.
func asidePrompt(input string, work []db.ListTreeEventsTailRow, steers []db.UnreadSteersRow) string {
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
	b.WriteString("\nThey wrote:\n")
	for _, s := range steers {
		b.WriteString(s.Text + "\n")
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
		if p.Name == DelegateToolName || p.Name == ReplyToolName || p.Name == AskToolName || p.Name == PlanToolName {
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
	case "asked":
		line = w.AgentName + " asked the person: " + p.Question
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
