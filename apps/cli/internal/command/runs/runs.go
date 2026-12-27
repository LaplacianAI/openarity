package runs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

const (
	writePermission = "run:write"
	stampLayout     = "2006-01-02 15:04"
	maxInput        = 100 << 10
)

func New(opts *cli.Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "runs",
		Short: "Start an agent on a task, and follow what it does",
		Long: "A run is one agent working through one input: it is queued, it starts,\n" +
			"it may wait for a person to answer an approval, and it ends succeeded,\n" +
			"failed or cancelled. Every run belongs\n" +
			"to a conversation — name one with --session, or the run gets a direct\n" +
			"session of its own.\n\n" +
			"A run is visible where its session is. Starting or cancelling one needs\n" +
			"run:write in the team.",
	}

	cmd.AddCommand(
		newStartCmd(opts),
		newListCmd(opts),
		newGetCmd(opts),
		newEventsCmd(opts),
		newCancelCmd(opts),
	)
	return cmd
}

type runView struct {
	ID           string  `json:"id" yaml:"id"`
	SessionID    string  `json:"session_id" yaml:"session_id"`
	Agent        string  `json:"agent" yaml:"agent"`
	Status       string  `json:"status" yaml:"status"`
	Input        string  `json:"input" yaml:"input"`
	Output       *string `json:"output" yaml:"output"`
	Error        *string `json:"error" yaml:"error"`
	InputTokens  int64   `json:"input_tokens" yaml:"input_tokens"`
	OutputTokens int64   `json:"output_tokens" yaml:"output_tokens"`
	// Spent and TokenBudget are left out for a brain that sends no budget,
	// so -o json does not print a zero that was never counted.
	Spent       *int64     `json:"spent,omitempty" yaml:"spent,omitempty"`
	TokenBudget *int64     `json:"token_budget,omitempty" yaml:"token_budget,omitempty"`
	CreatedAt   time.Time  `json:"created_at" yaml:"created_at"`
	StartedAt   *time.Time `json:"started_at" yaml:"started_at"`
	FinishedAt  *time.Time `json:"finished_at" yaml:"finished_at"`
	ParentRunID *string    `json:"parent_run_id" yaml:"parent_run_id"`
	Depth       int32      `json:"depth" yaml:"depth"`
	Background  bool       `json:"background" yaml:"background"`
	WaitingFor  *string    `json:"waiting_for" yaml:"waiting_for"`
	Hub         bool       `json:"hub" yaml:"hub"`

	// Outcome and MyFeedback are on a single run's read, and only once there
	// is something to say; a list's rows and a run never judged carry neither.
	Outcome    *client.RunOutcome  `json:"outcome,omitempty" yaml:"outcome,omitempty"`
	MyFeedback *client.RunFeedback `json:"my_feedback,omitempty" yaml:"my_feedback,omitempty"`
	// Chain and HandedOverBy are the run's chain of hand-overs and the run
	// that handed it over; absent when it is in none.
	Chain        *client.RunChain     `json:"chain,omitempty" yaml:"chain,omitempty"`
	HandedOverBy *client.HandedOverBy `json:"handed_over_by,omitempty" yaml:"handed_over_by,omitempty"`
	// Trigger is the schedule or watcher that started it, and absent for a run
	// a person or an agent started.
	Trigger *client.RunTrigger `json:"trigger,omitempty" yaml:"trigger,omitempty"`
}

func viewOf(r *client.Run) runView {
	v := runView{
		ID: r.ID.String(), SessionID: r.SessionID.String(), Agent: r.Agent, Status: string(r.Status),
		Input: r.Input, Output: r.Output, Error: r.Error,
		InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
		CreatedAt: r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Depth: r.Depth,
		Background: r.Background, Hub: r.Hub, Outcome: r.Outcome, MyFeedback: r.MyFeedback,
		Chain: r.Chain, HandedOverBy: r.HandedOverBy, Trigger: r.Trigger,
	}
	// The client holds a null as no reason at all.
	if why := string(r.WaitingFor); why != "" {
		v.WaitingFor = &why
	}
	if r.TokenBudget > 0 {
		v.Spent, v.TokenBudget = &r.Spent, &r.TokenBudget
	}
	if r.ParentRunID != nil {
		parent := r.ParentRunID.String()
		v.ParentRunID = &parent
	}
	return v
}

func newStartCmd(opts *cli.Options) *cobra.Command {
	var (
		session   string
		following bool
		verbose   bool
	)

	cmd := &cobra.Command{
		Use:   "start <team> [agent] <input>",
		Short: "Ask the team's hub, or start an agent on a task",
		Long: "Needs run:write in the team. With no agent the run is the team's hub's:\n" +
			"the agent chosen in its settings, or the built-in orchestrator. A named\n" +
			"agent is not looked up: the brain resolves it as it queues the run. The\n" +
			"input is what is asked, at most 100 KiB; - reads it from stdin.\n\n" +
			"In a --session where that agent already has a run working, the input\n" +
			"steers that run instead; another agent's run working there does not stop\n" +
			"this one starting beside it.\n\n" +
			"--follow prints the run's events as they happen and exits once it ends,\n" +
			"non-zero unless it succeeded. Ctrl-C stops following, not the run.\n" +
			"--verbose adds each step's tokens and prints tool results whole.\n\n" +
			"    oa runs start platform 'What is due this week?'\n" +
			"    oa runs start platform triage 'Sort the issues opened today.'\n" +
			"    oa runs start platform triage - --follow < task.md\n" +
			"    oa runs start platform triage 'And the ones from yesterday?' \\\n" +
			"        --session c7e2a940-51f6-4c3b-8d7a-0e9b3f1a6c52",
		Args: cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			input, err := readInput(cmd.InOrStdin(), args[len(args)-1])
			if err != nil {
				return err
			}

			body := client.StartRunJSONRequestBody{Input: input}
			if len(args) == 3 {
				agent := strings.TrimSpace(args[1])
				if agent == "" {
					return errors.New("name an agent, or leave it out to ask the team's hub")
				}
				body.Agent = &agent
			}
			if session != "" {
				id, err := uuid.Parse(strings.TrimSpace(session))
				if err != nil {
					return fmt.Errorf("%q is not a session id — `oa sessions list %s` shows them", session, args[0])
				}
				body.SessionID = &id
			}

			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}

			run, steered, err := cli.Started(api.StartRunWithResponse(cmd.Context(), team, body))
			if err != nil {
				return cli.Needs(err, writePermission)
			}
			// That agent's run already working in the session took the input as
			// a message.
			verb := "started"
			if steered {
				verb = "steered"
			}
			if !following {
				return printRun(opts, run, verb, args[0], triggerHint(cmd.Context(), api, team, args[0]))
			}

			err = opts.Out.Line(viewOf(run), printer.Options{
				Table: func(table *printer.Table) {
					table.Row(opts.Styles.OK.Render(verb),
						opts.Styles.Value.Render(cli.Safe(run.Agent)),
						opts.Styles.Muted.Render(run.ID.String()))
				},
			})
			if err != nil {
				return err
			}
			return followRun(cmd.Context(), opts, team, run.ID, args[0],
				follow{verbose: verbose, afterStart: true})
		},
	}

	cmd.Flags().StringVar(&session, "session", "",
		"the conversation to run in, by id; without it the run gets a session of its own")
	cmd.Flags().BoolVar(&following, "follow", false,
		"print the run's events until it ends, as oa runs events does")
	cmd.Flags().BoolVar(&verbose, "verbose", false,
		"with --follow, also show each step and its tokens, and every tool result whole")
	return cmd
}

func readInput(in io.Reader, arg string) (string, error) {
	input := arg
	if arg == "-" {
		raw, err := io.ReadAll(io.LimitReader(in, maxInput+1))
		if err != nil {
			return "", fmt.Errorf("read the input: %w", err)
		}
		input = string(raw)
	}
	if strings.TrimSpace(input) == "" {
		return "", errors.New("the input is empty — say what the agent should do")
	}
	return input, nil
}

func newListCmd(opts *cli.Options) *cobra.Command {
	var paging cli.Paging

	cmd := &cobra.Command{
		Use:     "list <team> <session>",
		Aliases: []string{"ls"},
		Short:   "List the runs started in a conversation",
		Long: "Newest first. Only the runs started in the conversation are listed; a\n" +
			"run an agent delegated to belongs to the run that started it.\n\n" +
			"    oa runs list platform c7e2a940-51f6-4c3b-8d7a-0e9b3f1a6c52",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			session, err := uuid.Parse(strings.TrimSpace(args[1]))
			if err != nil {
				return fmt.Errorf("%q is not a session id — `oa sessions list %s` shows them", args[1], args[0])
			}

			limit, cursor := paging.Values()
			page, err := cli.Result(api.ListSessionRunsWithResponse(cmd.Context(), team, session,
				&client.ListSessionRunsParams{Limit: limit, Cursor: cursor}))
			if err != nil {
				return err
			}

			views := make([]runView, 0, len(page.Items))
			for i := range page.Items {
				views = append(views, viewOf(&page.Items[i]))
			}

			return cli.PrintPage(opts, cli.Page[runView]{
				Items:      views,
				NextCursor: page.NextCursor,
				Empty:      "no runs in this conversation",
				More:       "oa runs list " + args[0] + " " + args[1],
				Row: func(table *printer.Table, r runView) {
					table.Row(
						opts.Styles.Value.Render(r.ID),
						status(opts, r.Status),
						cli.Safe(r.Agent),
						opts.Styles.Muted.Render(r.CreatedAt.Format(stampLayout)),
						asked(r),
					)
				},
			})
		},
	}

	paging.Flags(cmd)
	return cmd
}

// asked is what a run was asked, on one line. A schedule's or a watcher's runs
// are all asked the same, so theirs says which one asked instead.
func asked(r runView) string {
	if r.Trigger != nil {
		return cli.Safe(string(r.Trigger.Kind)) + ": " + cli.Safe(clip(r.Trigger.Name))
	}
	return cli.Safe(clip(r.Input))
}

func newGetCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "get <team> <run>",
		Short: "Show a run: its status, input, answer and what it spent",
		Long: "The answer is printed whole, as lines, with anything a terminal would\n" +
			"act on taken out; the error is quoted if it holds any. -o json has them\n" +
			"exactly as stored.\n\n" +
			"    oa runs get platform 0b7c3e52-8a41-4f6d-9e2b-5c1a7d3f8e60",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			id, err := parseRun(args)
			if err != nil {
				return err
			}

			run, err := cli.Result(api.GetRunWithResponse(cmd.Context(), team, id))
			if err != nil {
				return err
			}
			return printRun(opts, run, "", args[0], triggerHint(cmd.Context(), api, team, args[0]))
		},
	}
}

func newEventsCmd(opts *cli.Options) *cobra.Command {
	var (
		after   int32
		verbose bool
	)

	cmd := &cobra.Command{
		Use:   "events <team> <run>",
		Short: "Follow what a run does, as it does it",
		Long: "Prints every event the run has recorded, then each new one as it\n" +
			"happens, and exits once the run ends — zero if it succeeded, non-zero\n" +
			"if it failed or was cancelled. A run that ended long ago prints its\n" +
			"whole history and exits at once.\n\n" +
			"The table reads like a transcript: each tool call with the start of\n" +
			"its result, then the answer and how the run ended. --verbose adds each\n" +
			"step's tokens and prints every result whole.\n\n" +
			"-o json prints one object per line, {id, event, data}, with data\n" +
			"exactly as the brain recorded it. Ctrl-C stops following; the run\n" +
			"carries on, and --after picks up where you left off.\n\n" +
			"    oa runs events platform 0b7c3e52-8a41-4f6d-9e2b-5c1a7d3f8e60\n" +
			"    oa runs events platform 0b7c3e52-8a41-4f6d-9e2b-5c1a7d3f8e60 -o json | jq .event",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if after < 0 {
				return errors.New("--after is an event number, and those start at 1")
			}

			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			id, err := parseRun(args)
			if err != nil {
				return err
			}

			var from *int32
			if after > 0 {
				from = &after
			}
			return followRun(cmd.Context(), opts, team, id, args[0], follow{after: from, verbose: verbose})
		},
	}

	cmd.Flags().Int32Var(&after, "after", 0,
		"skip the events up to and including this number, to resume a stream")
	cmd.Flags().BoolVar(&verbose, "verbose", false,
		"also show each step and its tokens, and every tool result whole")
	return cmd
}

func newCancelCmd(opts *cli.Options) *cobra.Command {
	var chain bool
	cmd := &cobra.Command{
		Use:   "cancel <team> <run>",
		Short: "Stop a run, or the chain of hand-overs it is in",
		Long: "Needs run:write in the team. A queued run ends at once. A running one\n" +
			"is asked to stop, and stops within about 15 seconds;\n" +
			"`oa runs events` shows it end.\n\n" +
			"--chain stops the whole chain of hand-overs the run is in: every run of\n" +
			"it at work is asked to stop as above, every hand-over still on its way\n" +
			"is called off, and nothing more is handed over in it. A stop left part-way\n" +
			"(a run it could not ask) prints what it did and exits non-zero; sending it\n" +
			"again finishes it.\n\n" +
			"    oa runs cancel platform 0b7c3e52-8a41-4f6d-9e2b-5c1a7d3f8e60\n" +
			"    oa runs cancel platform 0b7c3e52-8a41-4f6d-9e2b-5c1a7d3f8e60 --chain",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			id, err := parseRun(args)
			if err != nil {
				return err
			}

			if chain {
				return stopChain(cmd.Context(), opts, api, team, id)
			}
			res, err := api.CancelRunWithResponse(cmd.Context(), team, id, nil)
			if err == nil && res.StatusCode() == http.StatusConflict {
				return fmt.Errorf("the run has already finished — `oa runs get %s %s` shows how it ended",
					args[0], id)
			}
			body, err := cli.Accepted(res, err)
			if err != nil {
				return cli.Needs(err, writePermission)
			}
			r, err := body.AsRun()
			if err != nil {
				return fmt.Errorf("reading the cancelled run: %w", err)
			}
			run := &r

			did := "cancelled"
			if run.Status != client.RunStatusCancelled {
				did = "cancelling"
			}
			if err := printRun(opts, run, did, args[0], triggerHint(cmd.Context(), api, team, args[0])); err != nil {
				return err
			}
			if run.Status != client.RunStatusCancelled {
				opts.Out.Note(opts.Styles.Muted.Render(
					"it stops within 15 seconds — `oa runs events " + args[0] + " " + id.String() + "` shows it end"))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&chain, "chain", false, "stop the whole chain of hand-overs the run is in")
	return cmd
}

// stopChain stops the chain of hand-overs run is in, and says how many of
// its runs it asked to stop and how many hand-overs it called off.
func stopChain(ctx context.Context, opts *cli.Options, api *client.ClientWithResponses, team, run uuid.UUID) error {
	yes := true
	res, err := api.CancelRunWithResponse(ctx, team, run, &client.CancelRunParams{Chain: &yes})
	if err == nil {
		if refused := chainStopRefusal(res.StatusCode(), res.Body, run); refused != nil {
			return refused
		}
	}
	body, err := cli.Accepted(res, err)
	if err != nil {
		return cli.Needs(err, writePermission)
	}
	stopped, err := body.AsChainStopped()
	if err != nil {
		return fmt.Errorf("reading the stopped chain: %w", err)
	}
	if err := opts.Out.Print(stopped, printer.Options{
		Table: func(table *printer.Table) {
			did := opts.Styles.OK.Render("stopped")
			if stopped.PartWay {
				did = opts.Styles.Warn.Render("stopped part-way")
			}
			table.Row(did, "chain "+stopped.Chain.String(),
				opts.Styles.Muted.Render(stopSummary(len(stopped.Ended), stopped.CalledOff, stopped.PartWay)))
		},
	}); err != nil {
		return err
	}
	if stopped.Untold {
		note := "the chain is stopped, but its chat could not be told"
		if !stopped.PartWay {
			// Nothing is left to stop, so a stop sent again writes no line;
			// part-way, the one sent again tells the chat as it finishes.
			note += "; sending the stop again will not tell it"
		}
		opts.Out.Note(opts.Styles.Muted.Render(note))
	}
	if stopped.PartWay {
		// Printed, then an error: a script that goes on after the stop
		// must not take one left part-way for done.
		return errors.New("a run of the chain could not be asked to stop — send the same command again to finish it")
	}
	return nil
}

// chainStopRefusal is what a stop's answer says went wrong, nil for one to
// read as a stop.
func chainStopRefusal(status int, body []byte, run uuid.UUID) error {
	switch {
	case status == http.StatusConflict:
		return errors.New("nothing left to stop: every run of the chain ended or was already asked to stop, and nothing is left to hand over")
	case status == http.StatusBadRequest:
		return errors.New("this run was not handed over and hands nothing on: cancel it without --chain")
	case status == http.StatusNotFound:
		return fmt.Errorf("no run %s in this team — `oa runs list` shows them", run)
	case status >= http.StatusInternalServerError:
		said := ""
		if text := cli.ErrorBody(body); text != "" {
			said = ": " + text
		}
		return fmt.Errorf("the stop may not have run (%d%s) — `oa runs get` shows the chain; send the same command again to retry", status, said)
	}
	return nil
}

// stopSummary is what a chain's stop did, in the row's few words: runs
// asked to stop (one at work stops within 15 seconds) and hand-overs on
// their way called off. A part-way stop left a run unasked, so it never
// says nothing was left. The chat's own line says more
// (store.StoppedChainLine).
func stopSummary(asked int, calledOff int64, partWay bool) string {
	var parts []string
	if asked > 0 {
		parts = append(parts, plural(asked, "run")+" asked to stop")
	}
	if calledOff > 0 {
		parts = append(parts, plural(int(calledOff), "hand-over")+" called off")
	}
	switch {
	case partWay && asked == 0:
		parts = append(parts, "no run could be asked to stop")
	case len(parts) == 0:
		return "nothing was left at work"
	}
	return strings.Join(parts, ", ")
}

func parseRun(args []string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(args[1]))
	if err != nil {
		return uuid.Nil, fmt.Errorf("%q is not a run id — `oa runs list %s <session>` shows them", args[1], args[0])
	}
	return id, nil
}

// waits is what a run waits for, by its reason, in the words every command
// shows it in, and whether a person answers it: one that does is shown by
// its requests, one that does not by the run itself.
var waits = map[client.RunWaitingFor]struct {
	words    string
	byPerson bool
}{
	client.RunWaitingForApproval:  {"for a person's approval", true},
	client.RunWaitingForQuestion:  {"for the person's answer", false},
	client.RunWaitingForSandbox:   {"for room in the sandbox", false},
	client.RunWaitingForDelegates: {"for its delegates in the background", false},
}

// waitingWords says what a waiting run waits for, beside its status; empty
// for a run not waiting, and a reason this oa does not know as sent.
func waitingWords(why *string) string {
	if why == nil {
		return ""
	}
	if w, ok := waits[client.RunWaitingFor(*why)]; ok {
		return w.words
	}
	return "for " + cli.Safe(*why)
}

// waitedFor is what a run waiting for why waits for, as a stream shows it.
// A reason this oa does not know, or none, as an older brain sends, is a
// person's answer: what every wait once was.
func waitedFor(why string) string {
	if w, ok := waits[client.RunWaitingFor(why)]; ok {
		return w.words
	}
	return "for a person to answer"
}

// waitedHow is the command that shows what a run waiting for why waits on.
func waitedHow(why, teamRef string, run uuid.UUID) string {
	if w, ok := waits[client.RunWaitingFor(why)]; ok && !w.byPerson {
		return "oa runs get " + teamRef + " " + run.String()
	}
	return "oa approvals list " + teamRef + " --run " + run.String()
}

// triggerHint is the command that shows what started a run, for one who may:
// in a shared chat it is often another member's, which the brain shows only to
// one who may manage it. So it is read first, when the hint is asked for.
func triggerHint(ctx context.Context, api *client.ClientWithResponses, team client.TeamID, teamRef string) func(*client.RunTrigger) string {
	return func(t *client.RunTrigger) string {
		var err error
		noun := ""
		switch t.Kind {
		case client.RunTriggerKindSchedule:
			noun = "schedules"
			_, err = cli.Result(api.GetScheduleWithResponse(ctx, team, t.ID))
		case client.RunTriggerKindWatcher:
			noun = "watchers"
			_, err = cli.Result(api.GetWatcherWithResponse(ctx, team, t.ID))
		}
		if noun == "" || err != nil {
			return ""
		}
		return "oa " + noun + " get " + cli.Safe(teamRef) + " " + t.ID.String()
	}
}

// teamRef is the team as it was typed, for the command that reads a parent.
// hint is asked only for a table, and only of a run something started.
func printRun(opts *cli.Options, r *client.Run, did, teamRef string, hint func(*client.RunTrigger) string) error {
	view := viewOf(r)
	err := opts.Out.Print(view, printer.Options{
		Table: func(table *printer.Table) {
			head := status(opts, view.Status)
			if did != "" {
				head = opts.Styles.OK.Render(did)
			}
			table.Row(head, opts.Styles.Value.Render(cli.Safe(view.Agent)), opts.Styles.Muted.Render(view.ID))
			table.Row("status", status(opts, view.Status), opts.Styles.Muted.Render(waitingWords(view.WaitingFor)))
			table.Row("session", view.SessionID, "")
			if view.Hub {
				table.Row("hub", "answered as the team's hub", "")
			}
			if view.ParentRunID != nil {
				table.Row("delegated by", *view.ParentRunID,
					opts.Styles.Muted.Render("oa runs get "+cli.Safe(teamRef)+" "+*view.ParentRunID))
			}
			if view.Background {
				table.Row("background", "started in the background by its parent", "")
			}
			if t := view.Trigger; t != nil {
				table.Row("started by", cli.Safe(string(t.Kind))+" "+cli.Safe(t.Name),
					opts.Styles.Muted.Render(hint(t)))
			}
			chainRows(table, opts, view, teamRef)
			table.Row("input", cli.Safe(view.Input), "")
			if view.Error != nil {
				table.Row("error", opts.Styles.Err.Render(cli.Safe(*view.Error)), "")
			}
			table.Row("tokens",
				strconv.FormatInt(view.InputTokens, 10)+" in, "+strconv.FormatInt(view.OutputTokens, 10)+" out", "")
			if view.TokenBudget != nil {
				table.Row("budget", budgetCell(opts, *view.Spent, *view.TokenBudget),
					opts.Styles.Muted.Render("a cached input token counts a tenth"))
			}
			table.Row("created", view.CreatedAt.Format(stampLayout), "")
			if view.StartedAt != nil {
				table.Row("started", view.StartedAt.Format(stampLayout), "")
			}
			if view.FinishedAt != nil {
				table.Row("finished", view.FinishedAt.Format(stampLayout), "")
			}
			outcomeRows(table, opts, view)
		},
	})
	if err != nil || view.Output == nil {
		return err
	}

	// The answer is prose, often many lines, so it goes under the table rather
	// than into a cell. Note is silent under json and yaml.
	lines := answer(paintOf(opts.Styles), *view.Output)
	if len(lines) == 0 {
		return nil
	}
	text := "\n" + opts.Styles.Label.Render("Answer")
	for _, l := range lines {
		text += "\n" + strings.TrimRight("  "+l, " ")
	}
	opts.Out.Note(text)
	return nil
}

// outcomeRows shows how the run was judged apart from what people said of it:
// the judge's words are a stranger's text, a person's vote is a count and a
// word. Nothing at all for a run that was never judged and never voted on.
func outcomeRows(table *printer.Table, opts *cli.Options, v runView) {
	if o := v.Outcome; o != nil {
		table.Row("judged", verdictWords(string(o.Verdict)), opts.Styles.Muted.Render(o.JudgedAt.Format(stampLayout)))
		if o.Missed != "" {
			table.Row("  missed", cli.Safe(clip(o.Missed)), "")
		}
		if o.Why != "" {
			table.Row("  why", cli.Safe(clip(o.Why)), "")
		}
		table.Row("comes to", cli.Safe(string(o.Effective)), "")
		table.Row("members", fmt.Sprintf("👍 %d  👎 %d", o.Feedback.Up, o.Feedback.Down), "")
	}
	if f := v.MyFeedback; f != nil {
		table.Row("your feedback", thumbs(string(f.Value)), opts.Styles.Muted.Render(f.UpdatedAt.Format(stampLayout)))
		if f.Note != "" {
			table.Row("  note", cli.Safe(clip(f.Note)), "")
		}
	}
}

// verdictWords is the judge's verdict as a person reads it.
func verdictWords(v string) string {
	switch v {
	case "not_done":
		return "not done"
	case "cant_tell":
		return "can't tell"
	case "partly":
		return "partly done"
	}
	return cli.Safe(v)
}

func thumbs(v string) string {
	if v == "up" {
		return "👍 up"
	}
	return "👎 down"
}

func status(opts *cli.Options, s string) string {
	switch client.RunStatus(s) {
	case client.RunStatusSucceeded:
		return opts.Styles.OK.Render(s)
	case client.RunStatusFailed, client.RunStatusCancelled:
		return opts.Styles.Err.Render(s)
	case client.RunStatusQueued, client.RunStatusRunning:
		return opts.Styles.Muted.Render(s)
	case client.RunStatusWaiting:
		return opts.Styles.Warn.Render(s)
	default:
		return cli.Safe(s)
	}
}

// ReadInput is an input argument, or stdin for -, refused when empty.
func ReadInput(in io.Reader, arg string) (string, error) { return readInput(in, arg) }

// nearShare is the share of a budget from which it reads as nearly spent.
const nearShare = 0.9

// budgetCell is what a run spent of its budget, as the budget counts it:
// Warn from nine tenths, Err once spent.
func budgetCell(opts *cli.Options, spent, budget int64) string {
	share := float64(max(spent, 0)) / float64(budget)
	percent := int64(math.Round(share * 100))
	if share < 1 {
		percent = min(percent, 99)
	}
	cell := strconv.FormatInt(spent, 10) + " of " + strconv.FormatInt(budget, 10) +
		" (" + strconv.FormatInt(percent, 10) + "%)"
	switch {
	case share >= 1:
		return opts.Styles.Err.Render(cell + ", spent")
	case share >= nearShare:
		return opts.Styles.Warn.Render(cell + ", nearly spent")
	}
	return cell
}

// chainRows say who handed the run over and the chain it is in: its path,
// its place, its budget, and whether it was stopped. Nothing for a run in no
// chain.
func chainRows(table *printer.Table, opts *cli.Options, v runView, teamRef string) {
	if v.HandedOverBy != nil {
		hint := ""
		if v.HandedOverBy.RunID != nil {
			hint = opts.Styles.Muted.Render("oa runs get " + cli.Safe(teamRef) + " " + v.HandedOverBy.RunID.String())
		}
		place := ""
		if v.Chain != nil {
			place = fmt.Sprintf(", hand-over %d of %d", v.Chain.Hop, v.Chain.MaxHandovers)
		}
		table.Row("handed over", "by "+cli.Safe(v.HandedOverBy.Agent)+place, hint)
	}
	if v.Chain == nil {
		return
	}
	path := make([]string, len(v.Chain.Path))
	for i, p := range v.Chain.Path {
		path[i] = cli.Safe(p)
	}
	stopped := ""
	if v.Chain.StoppedAt != nil {
		stopped = opts.Styles.Muted.Render("stopped " + v.Chain.StoppedAt.Format(stampLayout))
	}
	table.Row("chain", strings.Join(path, " → "), stopped)
	table.Row("chain budget", budgetCell(opts, v.Chain.Spent, v.Chain.Budget), opts.Styles.Muted.Render("shared by the chain"))
}
