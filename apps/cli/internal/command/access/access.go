// Package access is oa access: who can have a team's agents use its MCP
// servers, their tools and its sandbox.
package access

import (
	"bufio"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

const (
	settingsPermission = "team:settings"
	// sandboxName is what the sandbox is called beside the servers. A server
	// of that name is set by its id, which the help says.
	sandboxName = "sandbox"
	// asServer puts a tool back with its server.
	asServer = "server"

	everyone = client.AccessLevel("everyone")
	members  = client.AccessLevel("members")
	admins   = client.AccessLevel("admins")
)

var levels = []client.AccessLevel{everyone, members, admins}

func New(opts *cli.Options) *cobra.Command {
	var person string
	cmd := &cobra.Command{
		Use:   "access <team>",
		Short: "Who can have agents use the team's MCP servers and sandbox",
		Long: "An agent is given only the tools that the person it works for may use.\n" +
			"Each MCP server and the sandbox is for everyone (guests too), members\n" +
			"(members, approvers and admins) or admins. A tool can be set apart from\n" +
			"its server. What someone may not use is never given to the agent, so\n" +
			"there is nothing to approve: `oa approvals` is about the tools left.\n\n" +
			"    oa access platform\n" +
			"    oa access platform --person tom        # what agents may use for them\n" +
			"    oa access set platform github --to everyone",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			params := &client.GetToolAccessParams{}
			if person != "" {
				id, err := cli.ResolveMember(cmd.Context(), api, team, person)
				if err != nil {
					return err
				}
				params.UserID = &id
			}
			a, err := cli.Result(api.GetToolAccessWithResponse(cmd.Context(), team, params))
			if err != nil {
				return err
			}
			if person != "" {
				return printPerson(opts, person, a)
			}
			if err := printTeam(opts, a); err != nil {
				return err
			}
			sayShared(opts, a, nil)
			return nil
		},
	}
	cmd.Flags().StringVar(&person, "person", "", "what agents may use for one person, by subject or id")
	cmd.AddCommand(newSetCmd(opts))
	return cmd
}

// printTeam is a row for the sandbox and each server.
func printTeam(opts *cli.Options, a *client.ToolAccess) error {
	return opts.Out.Print(a, printer.Options{Table: func(t *printer.Table) {
		head(opts, t, "WHAT", "EVERYONE", "MEMBERS", "ADMINS", "EXCEPTIONS")
		row := func(what string, by client.AccessLevel, apart []client.ToolException) {
			cells := []string{cli.Line(what)}
			for _, l := range levels {
				cells = append(cells, yes(opts, holds(l, by)))
			}
			t.Row(append(cells, setApart(opts, apart))...)
		}
		row(sandboxName, a.Sandbox, nil)
		for _, s := range a.Servers {
			row(s.Name, s.UsedBy, s.Exceptions)
		}
	}})
}

// mostApart is how many tools of one server are named in the table.
const mostApart = 3

// setApart is a server's tools with a level of their own, each with it. One
// the server dropped keeps its level, and says so.
func setApart(opts *cli.Options, apart []client.ToolException) string {
	if len(apart) == 0 {
		return opts.Styles.Muted.Render("-")
	}
	var out []string
	for i, e := range apart {
		if i == mostApart {
			out = append(out, fmt.Sprintf("and %d more", len(apart)-i))
			break
		}
		what := cli.Line(e.Tool) + ": " + string(e.UsedBy)
		if !e.Found {
			what += " (not there now)"
		}
		out = append(out, what)
	}
	return strings.Join(out, ", ")
}

// sayShared is a note for each server whose account more people reach through
// another, as it holds the same secret. Of one server, or of all for nil.
func sayShared(opts *cli.Options, a *client.ToolAccess, of *uuid.UUID) {
	for _, s := range a.Servers {
		if len(s.SecretAlsoOn) == 0 || of != nil && s.ID != *of {
			continue
		}
		others := make([]string, len(s.SecretAlsoOn))
		for i, name := range s.SecretAlsoOn {
			others[i] = cli.Line(name)
		}
		opts.Out.Note("More people reach " + cli.Line(s.Name) + "'s account through " + strings.Join(others, ", ") +
			", with the same secret. Set that too, if they should not.")
	}
}

func head(opts *cli.Options, t *printer.Table, cells ...string) {
	for i, c := range cells {
		cells[i] = opts.Styles.Muted.Render(c)
	}
	t.Row(cells...)
}

// holds is whether someone at a level may use what is for by.
func holds(who, by client.AccessLevel) bool {
	return slices.Index(levels, who) >= slices.Index(levels, by) && slices.Contains(levels, by)
}

func yes(opts *cli.Options, is bool) string {
	if is {
		return "yes"
	}
	return opts.Styles.Muted.Render("no")
}

// printPerson is what agents working for someone may use.
func printPerson(opts *cli.Options, person string, a *client.ToolAccess) error {
	may := func(by client.AccessLevel) bool { return slices.Contains(a.May, by) }
	if err := opts.Out.Print(a, printer.Options{Table: func(t *printer.Table) {
		head(opts, t, "WHAT", "MAY USE")
		t.Row(sandboxName, yes(opts, may(a.Sandbox)))
		for _, s := range a.Servers {
			t.Row(cli.Line(s.Name), ofServer(opts, s, may))
		}
	}}); err != nil {
		return err
	}
	opts.Out.Note("Agents may also use the web, and the files of the chat, for " + cli.Line(person) + ".")
	return nil
}

// ofServer is how much of a server someone may use, its tools named where
// they are the fewer.
func ofServer(opts *cli.Options, s client.ServerAccess, may func(client.AccessLevel) bool) string {
	all := may(s.UsedBy)
	var apart []string
	for _, e := range s.Exceptions {
		if e.Found && may(e.UsedBy) != all {
			apart = append(apart, cli.Line(e.Tool))
		}
	}
	switch {
	case len(apart) == 0:
		return yes(opts, all)
	case all:
		return "all but " + strings.Join(apart, ", ")
	}
	return "only " + strings.Join(apart, ", ")
}

func newSetCmd(opts *cli.Options) *cobra.Command {
	var to, tool string
	var sure bool
	cmd := &cobra.Command{
		Use:   "set <team> <server|sandbox> --to everyone|members|admins",
		Short: "Set who can use an MCP server, one of its tools, or the sandbox",
		Long: "It holds from the next call an agent makes. With --tool, one tool is set\n" +
			"apart from its server, and --to server puts it back. A server kept to\n" +
			"admins, or with a tool that is, is theirs to change too, with the\n" +
			"secrets that reach it. An MCP server named sandbox is set by its id.\n" +
			"Needs team:settings.\n\n" +
			"    oa access set platform mail --to admins\n" +
			"    oa access set platform github --tool merge_pull_request --to admins\n" +
			"    oa access set platform github --tool merge_pull_request --to server\n" +
			"    oa access set platform sandbox --to members",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			to = strings.ToLower(strings.TrimSpace(to))
			back := tool != "" && to == asServer
			if !back && !slices.Contains(levels, client.AccessLevel(to)) {
				if tool != "" {
					return fmt.Errorf("--to is everyone, members, admins or server, not %q", to)
				}
				return fmt.Errorf("--to is everyone, members or admins, not %q", to)
			}
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			if args[1] == sandboxName {
				if tool != "" {
					return errors.New("the sandbox is set as a whole: leave out --tool")
				}
				if err := askFirst(cmd, opts, sure, to, "the sandbox", "A command can send data to any public address."); err != nil {
					return err
				}
				a, err := cli.Result(api.SetSandboxAccessWithResponse(cmd.Context(), team, client.SetSandboxAccessJSONRequestBody{UsedBy: client.AccessLevel(to)}))
				return done(opts, a, err, to, "the sandbox")
			}

			server, err := cli.ResolveMCPServer(cmd.Context(), api, team, args[1])
			if err != nil {
				return err
			}
			if tool == "" {
				if err := askFirst(cmd, opts, sure, to, args[1], "Agents will use it, with the team's account, for anyone let in."); err != nil {
					return err
				}
				a, err := cli.Result(api.SetServerAccessWithResponse(cmd.Context(), team, server, client.SetServerAccessJSONRequestBody{UsedBy: client.AccessLevel(to)}))
				if err := done(opts, a, err, to, args[1]); err != nil {
					return err
				}
				sayShared(opts, a, &server)
				return nil
			}
			return setTool(cmd, opts, api, team, server, args[1], tool, to, back, sure)
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "who can use it: everyone, members or admins; or server, for a tool to be as its server is")
	cmd.Flags().StringVar(&tool, "tool", "", "one of the server's tools, by its name there")
	cmd.Flags().BoolVar(&sure, "yes", false, "open it to everyone without asking")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func setTool(
	cmd *cobra.Command, opts *cli.Options, api *client.ClientWithResponses, team, server uuid.UUID, name, tool, to string, back, sure bool,
) error {
	what := name + "'s " + tool
	if !back {
		if err := askFirst(cmd, opts, sure, to, what, "Agents will use it, with the team's account, for anyone let in."); err != nil {
			return err
		}
	}
	var by *client.SetServerToolAccessJSONBodyUsedBy
	if !back {
		l := client.SetServerToolAccessJSONBodyUsedBy(to)
		by = &l
	}
	a, err := cli.Result(api.SetServerToolAccessWithResponse(cmd.Context(), team, server, tool, client.SetServerToolAccessJSONRequestBody{UsedBy: by}))
	if err != nil || !back {
		if err := done(opts, a, err, to, what); err != nil {
			return err
		}
		sayShared(opts, a, &server)
		return nil
	}
	if err := opts.Out.Print(a, printer.Options{}); err != nil {
		return err
	}
	opts.Out.Note(cli.Line(what) + " is for whoever can use " + cli.Line(name) + ".")
	return nil
}

// askFirst asks before something is opened to guests, on stderr, so the
// question is seen under -o json too.
func askFirst(cmd *cobra.Command, opts *cli.Options, sure bool, to, what, risk string) error {
	if to != string(everyone) || sure {
		return nil
	}
	if opts.NonInteractive {
		return fmt.Errorf("letting everyone use %s asks first — pass --yes to skip that", cli.Line(what))
	}
	fmt.Fprintf(opts.Stderr, "%s %s\nLet everyone use %s? [y/N] ", opts.Styles.Warn.Render("Guests included."), risk, cli.Line(what))
	line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	}
	return errors.New("nothing was changed")
}

// done says who can use something now.
func done(opts *cli.Options, a *client.ToolAccess, err error, to, what string) error {
	if err != nil {
		return cli.Needs(err, settingsPermission)
	}
	if err := opts.Out.Print(a, printer.Options{}); err != nil {
		return err
	}
	who := map[client.AccessLevel]string{
		everyone: "Everyone, guests too,", members: "Members, approvers and admins", admins: "Only admins",
	}[client.AccessLevel(to)]
	opts.Out.Note(who + " can use " + cli.Line(what) + " from the next call.")
	return nil
}
