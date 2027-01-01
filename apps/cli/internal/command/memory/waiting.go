package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/spf13/cobra"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

// What agents found in your finished private chats, and may use only once you
// say yes.

// shortID is how much of a suggestion's id a list shows: enough to name one of
// the few that wait.
const shortID = 8

func newWaitingCmd(opts *cli.Options) *cobra.Command {
	var paging cli.Paging
	cmd := &cobra.Command{
		Use:   "waiting <team> [suggestion]",
		Short: "List what agents found in your private chats and waits for your yes, or read one whole",
		Long: "In a team that learns from conversations, each of your private chats is\n" +
			"read once it has gone quiet, and what is worth remembering waits here.\n" +
			"No agent uses it, and nobody else sees it, until you keep it.\n\n" +
			"Each line says whose memory it would be: yours, the team's or an agent's,\n" +
			"and whether it would replace one. Long ones are cut: name one, by its id or\n" +
			"the first 4 or more characters of it, to read it whole before you answer.\n" +
			"Turn reading your chats off with `oa memory learning <team> off`.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 2 {
				return showWaiting(cmd.Context(), opts, args)
			}
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			limit, cursor := paging.Values()
			page, err := cli.Result(api.ListWaitingMemoriesWithResponse(cmd.Context(), team,
				&client.ListWaitingMemoriesParams{Limit: limit, Cursor: cursor}))
			if err != nil {
				return err
			}
			return cli.PrintPage(opts, cli.Page[client.WaitingMemory]{
				Items:      page.Items,
				NextCursor: page.NextCursor,
				Empty:      "nothing is waiting (`oa memory learning " + cli.ShellWord(args[0]) + "` says whether your chats are read)",
				More:       "oa memory waiting " + cli.ShellWord(args[0]) + listFlags(false, "", limit),
				Row: func(table *printer.Table, m client.WaitingMemory) {
					table.Row(opts.Styles.Muted.Render(m.ID.String()[:shortID]), whoFor(m), cut(cli.Line(m.Text)), times(m.Seen),
						opts.Styles.Muted.Render(m.LastSaidAt.Local().Format(time.DateOnly)), notes(m, time.Now()))
				},
			})
		},
	}
	paging.Flags(cmd)
	return cmd
}

// notes is what a yes would do besides, or that it can no longer be given.
func notes(m client.WaitingMemory, now time.Time) string {
	var s []string
	if m.Replaces != nil {
		s = append(s, "replaces one")
	}
	if m.ValidUntil != nil {
		s = append(s, holds(*m.ValidUntil, now))
	}
	return strings.Join(s, ", ")
}

// holds is the last day a suggestion is true, or that it has passed: one that
// has ended can only be declined.
func holds(until openapi_types.Date, now time.Time) string {
	day := until.Format(time.DateOnly)
	if day < now.UTC().Format(time.DateOnly) {
		return "ended " + day
	}
	return "until " + day
}

// showWaiting prints one suggestion whole, and the memory it would replace.
func showWaiting(ctx context.Context, opts *cli.Options, args []string) error {
	ref, err := idOf(args[1])
	if err != nil {
		return err
	}
	api, err := opts.API(ctx)
	if err != nil {
		return err
	}
	team, err := cli.ResolveTeam(ctx, api, args[0])
	if err != nil {
		return err
	}
	m, err := oneWaiting(ctx, api, team, ref)
	if err != nil {
		return err
	}
	return opts.Out.Print(m, printer.Options{Table: func(table *printer.Table) {
		label := opts.Styles.Label.Render
		table.Row("suggestion", opts.Styles.Muted.Render(m.ID.String()))
		text := func(name, s string) {
			for i, line := range cli.Lines(s) {
				l := ""
				if i == 0 {
					l = label(name)
				}
				table.Row(l, line)
			}
		}
		text("text", m.Text)
		if m.Replaces != nil {
			text("replaces", m.Replaces.Text)
		}
		table.Row(label("for"), whoFor(m))
		table.Row(label("came up"), times(m.Seen)+", last on "+m.LastSaidAt.Local().Format(time.DateOnly))
		if m.ValidUntil != nil {
			table.Row(label("holds"), holds(*m.ValidUntil, time.Now()))
		}
	}})
}

// whoFor is whose memory a suggestion would be.
func whoFor(m client.WaitingMemory) string {
	switch m.Scope {
	case client.WaitingMemoryScopeUser:
		return "you"
	case client.WaitingMemoryScopeAgent:
		if m.Agent != nil && *m.Agent != "" {
			return cli.Line(*m.Agent)
		}
		return "an agent"
	case client.WaitingMemoryScopeTeam:
	}
	return "the team"
}

func times(n int32) string {
	if n == 1 {
		return "once"
	}
	return fmt.Sprintf("%d times", n)
}

// suggestion is the team and the suggestion a command names: by its id, or by
// the start of it, as a list shows it.
func suggestion(ctx context.Context, opts *cli.Options, args []string) (*client.ClientWithResponses, uuid.UUID, uuid.UUID, error) {
	ref, err := idOf(args[1])
	if err != nil {
		return nil, uuid.Nil, uuid.Nil, err
	}
	api, err := opts.API(ctx)
	if err != nil {
		return nil, uuid.Nil, uuid.Nil, err
	}
	team, err := cli.ResolveTeam(ctx, api, args[0])
	if err != nil {
		return nil, uuid.Nil, uuid.Nil, err
	}
	if id, err := uuid.Parse(ref); err == nil {
		return api, team, id, nil
	}
	m, err := oneWaiting(ctx, api, team, ref)
	return api, team, m.ID, err
}

// idOf is a suggestion's id, or the start of one, as it was typed.
func idOf(s string) (string, error) {
	ref := strings.ToLower(strings.TrimSpace(s))
	if len(ref) < 4 || strings.Trim(ref, "0123456789abcdef-") != "" {
		return "", fmt.Errorf("a suggestion is named by its id, or the first 4 or more characters of it; %q is neither (`oa memory waiting` shows them)", s)
	}
	return ref, nil
}

// oneWaiting is the one suggestion whose id starts with ref.
func oneWaiting(ctx context.Context, api *client.ClientWithResponses, team uuid.UUID, ref string) (client.WaitingMemory, error) {
	var found []client.WaitingMemory
	limit := int32(100)
	params := &client.ListWaitingMemoriesParams{Limit: &limit}
	for {
		page, err := cli.Result(api.ListWaitingMemoriesWithResponse(ctx, team, params))
		if err != nil {
			return client.WaitingMemory{}, err
		}
		for _, m := range page.Items {
			if strings.HasPrefix(m.ID.String(), ref) {
				found = append(found, m)
			}
		}
		if page.NextCursor == nil {
			break
		}
		params.Cursor = page.NextCursor
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return client.WaitingMemory{}, fmt.Errorf("no suggestion of yours starts with %s: it was answered or updated already, or was never yours", ref)
	}
	return client.WaitingMemory{}, fmt.Errorf("%d suggestions start with %s: give more of the id (`oa memory waiting -o json` shows it whole)", len(found), ref)
}

func newKeepCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "keep <team> <suggestion> [text]",
		Short: "Keep what waits for you, in your own words if you give them",
		Long: "One about you becomes your own memory. One for the team or an agent is\n" +
			"shared: it waits in Improvements for someone who may approve it, or is kept\n" +
			"at once if that is you. A suggestion is named by its id, or the first 4 or\n" +
			"more characters of it; `oa memory waiting <team> <suggestion>` shows it whole.",
		Example: "  oa memory keep acme 3f9c21ab\n" +
			"  oa memory keep acme 3f9c21ab \"Maya works in IST.\"",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var body client.KeepMemoryRequest
			if len(args) > 2 {
				text := strings.TrimSpace(strings.Join(args[2:], " "))
				if text == "" {
					return errors.New("the new text is empty")
				}
				body.Text = &text
			}
			api, team, id, err := suggestion(cmd.Context(), opts, args)
			if err != nil {
				return err
			}
			got, err := cli.Result(api.KeepWaitingMemoryWithResponse(cmd.Context(), team, id, body))
			if err != nil {
				return cli.Needs(err, writePermission)
			}
			return opts.Out.Print(got, printer.Options{Table: func(table *printer.Table) {
				switch got.Status {
				case client.Shared:
					table.Row(opts.Styles.OK.Render("shared"), "it waits in Improvements for someone who may approve it")
				case client.Known:
					table.Row(opts.Styles.OK.Render("known"), "it was remembered, or proposed, already")
				case client.Remembered:
					table.Row(opts.Styles.OK.Render("kept"), "agents know it from their next run")
				}
			}})
		},
	}
}

func newDeclineCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "decline <team> <suggestion>",
		Short: "Turn down what waits for you, so it is not suggested again",
		Long: "What you turn down is kept only to know that, and nobody else sees it. It goes\n" +
			"when you forget your memories (`oa memory forget --mine`).",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, team, id, err := suggestion(cmd.Context(), opts, args)
			if err != nil {
				return err
			}
			if err := cli.NoContent(api.DeclineWaitingMemoryWithResponse(cmd.Context(), team, id)); err != nil {
				return err
			}
			return opts.Out.Print(map[string]string{"id": id.String(), "status": "declined"}, printer.Options{
				Table: func(table *printer.Table) {
					table.Row(opts.Styles.OK.Render("declined"), "it is not suggested again")
				},
			})
		},
	}
}

func newLearningCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "learning <team> [on|off]",
		Short: "Show or set whether agents learn from your private chats",
		Long: "Off, none of your private chats is read, whatever the team's own switch\n" +
			"says (`oa teams settings set --memory-learn`). Turned back on, what you said\n" +
			"meanwhile is never read. What waits for you already stays. Group chats are\n" +
			"the team's: this does not change whether they are read.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 2 && args[1] != "on" && args[1] != "off" {
				return fmt.Errorf("learning is on or off, not %q", args[1])
			}
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			var got *client.Learning
			if len(args) == 2 {
				got, err = cli.Result(api.SetMyLearningWithResponse(cmd.Context(), team, client.LearningRequest{Mine: args[1] == "on"}))
			} else {
				got, err = cli.Result(api.GetMyLearningWithResponse(cmd.Context(), team))
			}
			if err != nil {
				return err
			}
			return opts.Out.Print(got, printer.Options{Table: func(table *printer.Table) {
				label := opts.Styles.Label.Render
				table.Row(label("your chats"), onOff(got.Mine))
				team := "on"
				if !got.Team {
					team = "off for private chats, so none of yours is read"
				}
				table.Row(label("the team"), team)
			}})
		},
	}
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}
