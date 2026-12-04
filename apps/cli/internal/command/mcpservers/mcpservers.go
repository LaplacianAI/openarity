package mcpservers

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

const (
	writePermission    = "tool:write"
	settingsPermission = "team:settings"
)

func New(opts *cli.Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "mcp-servers",
		Aliases: []string{"mcp"},
		Short:   "Register the MCP servers a team's agents can be granted, and list their tools",
		Long: "A server is a URL spoken to over streamable HTTP, or a command started\n" +
			"and spoken to over stdio. Its credentials are references into the\n" +
			"secret store, teams/<team_id>/mcp/<name>#<key>, never the secret: write\n" +
			"it there with oa mcp-servers secret, and the brain reads it when it\n" +
			"connects.\n\n" +
			"A url server can instead sign in with OAuth (--oauth): someone connects\n" +
			"it once with oa mcp-servers connect, and the brain renews its token.\n\n" +
			"Seeing a team's servers and their tools needs only to be in the team.\n" +
			"Registering, replacing, discovering, connecting or deleting one needs\n" +
			"tool:write.",
	}

	cmd.AddCommand(
		newListCmd(opts),
		newGetCmd(opts),
		newCreateCmd(opts),
		newReplaceCmd(opts),
		newDeleteCmd(opts),
		newToolsCmd(opts),
		newDiscoverCmd(opts),
		newConnectCmd(opts),
		newDisconnectCmd(opts),
		newSecretCmd(opts),
		newTrustHintsCmd(opts),
	)
	return cmd
}

func newListCmd(opts *cli.Options) *cobra.Command {
	var paging cli.Paging

	cmd := &cobra.Command{
		Use:     "list <team>",
		Aliases: []string{"ls"},
		Short:   "List a team's MCP servers",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}

			limit, cursor := paging.Values()
			page, err := cli.Result(api.ListMCPServersWithResponse(cmd.Context(), team,
				&client.ListMCPServersParams{Limit: limit, Cursor: cursor}))
			if err != nil {
				return err
			}

			return cli.PrintPage(opts, cli.Page[client.MCPServer]{
				Items:      page.Items,
				NextCursor: page.NextCursor,
				Empty:      "no MCP servers",
				More:       "oa mcp-servers list " + cli.ShellWord(args[0]),
				Row: func(table *printer.Table, s client.MCPServer) {
					table.Row(opts.Styles.Value.Render(cli.Safe(s.Name)), transport(s), authOf(s), discovered(s),
						opts.Styles.Muted.Render(s.ID.String()))
				},
			})
		},
	}

	paging.Flags(cmd)
	return cmd
}

func newGetCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "get <team> <server>",
		Short: "Show an MCP server",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			id, err := cli.ResolveMCPServer(cmd.Context(), api, team, args[1])
			if err != nil {
				return err
			}

			srv, err := cli.Result(api.GetMCPServerWithResponse(cmd.Context(), team, id))
			if err != nil {
				return err
			}
			return printServer(opts, srv, "")
		},
	}
}

// definition is a server as the command line describes one: the URL or the
// command after --, and the references that go with each.
type definition struct {
	url     string
	authRef string
	env     []string
	vars    []string
	egress  []string
	bare    bool

	oauth     bool
	clientID  string
	secretRef string
	scopes    []string
}

func (d *definition) flags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&d.url, "url", "", "a remote server, spoken to over streamable HTTP")
	cmd.Flags().StringVar(&d.authRef, "auth-secret-ref", "",
		"with --url: the bearer token's reference, teams/<team_id>/mcp/<name>#<key>")
	cmd.Flags().StringArrayVar(&d.env, "env", nil,
		"with a command: NAME=teams/<team_id>/mcp/<name>#<key>, once per variable")
	cmd.Flags().StringArrayVar(&d.vars, "var", nil,
		"with a command: NAME=value, a plain setting shown as it is, once per variable; secrets go in --env")
	cmd.Flags().StringArrayVar(&d.egress, "egress", nil,
		"with a command: host:port its sandbox room may reach, once per place; npx needs registry.npmjs.org:443")
	cmd.Flags().BoolVar(&d.bare, "bare", false,
		"tools reach the model as <tool> rather than <server>__<tool>")
	cmd.Flags().BoolVar(&d.oauth, "oauth", false,
		"with --url: sign in with OAuth rather than a static token; connect it afterwards")
	cmd.Flags().StringVar(&d.clientID, "client-id", "", "with --oauth: an OAuth client registered for the server by hand; left out, openarity registers one when connecting")
	cmd.Flags().StringVar(&d.secretRef, "client-secret-ref", "",
		"with --oauth, for a confidential client: its secret's reference, teams/<team_id>/mcp/<name>#<key>")
	cmd.Flags().StringArrayVar(&d.scopes, "scope", nil,
		"with --oauth: a scope to ask for, once per scope; without, the ones the server offers")
}

// request builds the body. argv is what followed --, and it is the command;
// the brain says which combinations it refuses, and this only refuses what
// cannot be expressed at all.
func (d *definition) request(name string, argv []string) (client.MCPServerRequest, error) {
	body := client.MCPServerRequest{Name: strings.TrimSpace(name)}
	if body.Name == "" {
		return body, errors.New("a server needs a name")
	}
	if d.bare {
		body.Bare = &d.bare
	}

	switch {
	case d.url != "" && len(argv) > 0:
		return body, errors.New("give --url or a command after --, not both")
	case d.url != "":
		body.URL = &d.url
		if d.authRef != "" {
			body.AuthSecretRef = &d.authRef
		}
		if err := d.signIn(&body); err != nil {
			return body, err
		}
		if len(d.env) > 0 || len(d.vars) > 0 || len(d.egress) > 0 {
			return body, errors.New("--env, --var and --egress are for a command server; a url server takes --auth-secret-ref")
		}
	case len(argv) > 0:
		if d.signsIn() {
			return body, errors.New("--oauth and its flags are for a url server")
		}
		body.Command = &argv
		if d.authRef != "" {
			return body, errors.New("--auth-secret-ref is for a url server; a command server takes --env")
		}
		env := map[string]string{}
		for _, kv := range d.env {
			k, v, ok := strings.Cut(kv, "=")
			if !ok || strings.TrimSpace(k) == "" {
				return body, fmt.Errorf("--env %q is not NAME=reference", kv)
			}
			env[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		body.Env = &env

		vars, err := pairs("--var", "NAME=value", d.vars)
		if err != nil {
			return body, err
		}
		if len(vars) > 0 {
			body.Vars = &vars
		}
		egress, err := places(d.egress)
		if err != nil {
			return body, err
		}
		if len(egress) > 0 {
			body.Egress = &egress
		}
	default:
		return body, errors.New("give --url, or the command to start after --")
	}
	return body, nil
}

func pairs(flag, shape string, raw []string) (map[string]string, error) {
	out := make(map[string]string, len(raw))
	for _, kv := range raw {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("%s %q is not %s", flag, kv, shape)
		}
		out[strings.TrimSpace(k)] = v
	}
	return out, nil
}

// places parses host:port; the brain decides which hosts are allowed.
func places(raw []string) ([]client.Egress, error) {
	out := make([]client.Egress, 0, len(raw))
	for _, hp := range raw {
		host, p, err := net.SplitHostPort(strings.TrimSpace(hp))
		port, perr := strconv.Atoi(p)
		if err != nil || perr != nil || host == "" {
			return nil, fmt.Errorf("--egress %q is not host:port", hp)
		}
		out = append(out, client.Egress{Host: host, Port: port})
	}
	return out, nil
}

func (d *definition) signsIn() bool {
	return d.oauth || d.clientID != "" || d.secretRef != "" || len(d.scopes) > 0
}

// signIn adds the OAuth client. The client flags without --oauth are a
// mistake worth naming here: the brain would refuse them without saying which
// flag was meant.
func (d *definition) signIn(body *client.MCPServerRequest) error {
	if !d.signsIn() {
		return nil
	}
	if !d.oauth {
		return errors.New("--client-id, --client-secret-ref and --scope go with --oauth")
	}
	if d.authRef != "" {
		return errors.New("a server that signs in takes no --auth-secret-ref: its token comes from connecting it")
	}
	kind := client.MCPServerRequestAuthKindOauth
	body.AuthKind = &kind
	if d.clientID != "" {
		body.OauthClientID = &d.clientID
	}
	if d.secretRef != "" {
		body.OauthClientSecretRef = &d.secretRef
	}
	if len(d.scopes) > 0 {
		body.OauthScopes = &d.scopes
	}
	return nil
}

func newCreateCmd(opts *cli.Options) *cobra.Command {
	var def definition

	cmd := &cobra.Command{
		Use:   "create <team> <name> [-- command args...]",
		Short: "Register an MCP server",
		Long: "Needs tool:write in the team. Its tools are not known until it is\n" +
			"discovered, which `oa mcp-servers discover` does for a url server.\n\n" +
			"    oa mcp-servers create platform github --url https://api.githubcopilot.com/mcp/ \\\n" +
			"        --auth-secret-ref teams/<team_id>/mcp/github#token\n" +
			"    oa mcp-servers create platform files -- npx -y @modelcontextprotocol/server-filesystem /data\n" +
			"    oa mcp-servers create platform drive --url https://mcp.example.com/mcp --oauth\n" +
			"    oa mcp-servers create platform gmail --url https://gmailmcp.googleapis.com/mcp/v1 \\\n" +
			"        --oauth --client-id <id> --client-secret-ref teams/<team_id>/mcp/google#secret \\\n" +
			"        --scope https://www.googleapis.com/auth/gmail.readonly",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := def.request(args[1], args[2:])
			if err != nil {
				return err
			}

			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}

			srv, err := cli.Created(api.CreateMCPServerWithResponse(cmd.Context(), team, body))
			if err != nil {
				return cli.Needs(err, writePermission)
			}
			return printServer(opts, srv, "registered")
		},
	}

	def.flags(cmd)
	return cmd
}

func newReplaceCmd(opts *cli.Options) *cobra.Command {
	var def definition

	cmd := &cobra.Command{
		Use:   "replace <team> <server> <name> [-- command args...]",
		Short: "Replace an MCP server's definition",
		Long: "Needs tool:write in the team. A replace is whole. A server whose\n" +
			"transport changes is discovered again, because its old tools describe\n" +
			"a different server.",
		Args: cobra.MinimumNArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := def.request(args[2], args[3:])
			if err != nil {
				return err
			}

			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			id, err := cli.ResolveMCPServer(cmd.Context(), api, team, args[1])
			if err != nil {
				return err
			}

			srv, err := cli.Result(api.UpdateMCPServerWithResponse(cmd.Context(), team, id, body))
			if err != nil {
				return cli.Needs(err, writePermission)
			}
			return printServer(opts, srv, "replaced")
		},
	}

	def.flags(cmd)
	return cmd
}

func newDeleteCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:     "delete <team> <server>",
		Aliases: []string{"rm"},
		Short:   "Delete an MCP server and its tools",
		Long: "Needs tool:write in the team. A server an agent is granted is not\n" +
			"deleted: revoke the grant first. The secrets it referred to stay in the\n" +
			"secret store; they are the team's to remove.",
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
			id, err := cli.ResolveMCPServer(cmd.Context(), api, team, args[1])
			if err != nil {
				return err
			}

			if err := cli.NoContent(api.DeleteMCPServerWithResponse(cmd.Context(), team, id)); err != nil {
				return cli.Needs(err, writePermission)
			}

			return opts.Out.Print(
				client.MCPServer{ID: id, TeamID: team, Name: args[1], Env: map[string]string{}},
				printer.Options{
					Table: func(table *printer.Table) {
						table.Row(opts.Styles.OK.Render("deleted"),
							opts.Styles.Value.Render(cli.Safe(args[1])),
							opts.Styles.Muted.Render(id.String()))
					},
				})
		},
	}
}

func newToolsCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "tools <team> <server>",
		Short: "List the tools an MCP server offered when it was last discovered",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			id, err := cli.ResolveMCPServer(cmd.Context(), api, team, args[1])
			if err != nil {
				return err
			}

			list, err := cli.Result(api.ListMCPToolsWithResponse(cmd.Context(), team, id))
			if err != nil {
				return err
			}
			return printTools(opts, list)
		},
	}
}

func newDiscoverCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "discover <team> <server>",
		Short: "Ask an MCP server for its tools now, and record them",
		Long: "Needs tool:write in the team. The brain connects, from where it runs,\n" +
			"and only to a public address or a range its operator allowed. A command\n" +
			"server runs in the team's sandbox, chosen with oa teams settings set\n" +
			"--sandbox; the first discovery starts it, which can take minutes. The brain\n" +
			fmt.Sprintf("gives the room %d minutes, and this waits up to %d for the brain's answer.",
				int(cli.RoomStart.Minutes()), int(cli.SlowTimeout.Minutes())),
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
			id, err := cli.ResolveMCPServer(cmd.Context(), api, team, args[1])
			if err != nil {
				return err
			}

			// Only the discovery itself waits for a room to start.
			slow, err := opts.SlowAPI(cmd.Context())
			if err != nil {
				return err
			}
			list, err := cli.Result(slow.DiscoverMCPServerWithResponse(cmd.Context(), team, id))
			if err != nil {
				return cli.Needs(err, writePermission)
			}
			return printTools(opts, list)
		},
	}
}

func printTools(opts *cli.Options, list *client.MCPToolList) error {
	if list.Items == nil {
		list.Items = make([]client.MCPTool, 0)
	}
	if len(list.Items) == 0 {
		opts.Out.Note(opts.Styles.Muted.Render("no tools — has the server been discovered?"))
	}
	return opts.Out.Print(list, printer.Options{
		Table: func(table *printer.Table) {
			for _, tool := range list.Items {
				// A tool's name and description are the server's words, not the
				// team's, so they are quoted before they reach a terminal.
				table.Row(opts.Styles.Value.Render(strconv.QuoteToGraphic(tool.Name)),
					strconv.QuoteToGraphic(oneLine(tool.Description)))
			}
		},
	})
}

func printServer(opts *cli.Options, s *client.MCPServer, did string) error {
	return opts.Out.Print(s, printer.Options{
		Table: func(table *printer.Table) {
			head := transport(*s)
			if did != "" {
				head = opts.Styles.OK.Render(did)
			}
			table.Row(head, opts.Styles.Value.Render(cli.Safe(s.Name)), opts.Styles.Muted.Render(s.ID.String()))
			if s.URL != nil {
				table.Row("url", cli.Safe(*s.URL), "")
			}
			if s.AuthSecretRef != nil {
				table.Row("auth", cli.Safe(*s.AuthSecretRef), "")
			}
			if s.AuthKind == client.MCPServerAuthKindOauth {
				printSignIn(opts, table, s)
			}
			if s.Command != nil {
				table.Row("command", cli.Safe(strings.Join(*s.Command, " ")), "")
			}
			for k, v := range s.Env {
				table.Row("env", cli.Safe(k), cli.Safe(v))
			}
			if s.Vars != nil {
				for _, k := range slices.Sorted(maps.Keys(*s.Vars)) {
					table.Row("var", cli.Safe(k), cli.Safe((*s.Vars)[k]))
				}
			}
			if s.Egress != nil {
				for _, e := range *s.Egress {
					table.Row("egress", cli.Safe(net.JoinHostPort(e.Host, strconv.Itoa(e.Port))), "")
				}
			}
			table.Row("discovered", discovered(*s), "")
			if s.TrustHints != nil && *s.TrustHints {
				table.Row("trust hints", opts.Styles.Warn.Render("on"), "")
			}
			if s.LastDiscoveryError != nil && s.LastDiscoveryAt != nil {
				// A command that exited is told with its last lines, one row
				// each, so none is quoted onto one line.
				lines := strings.Split(*s.LastDiscoveryError, "\n")
				table.Row("failed", cli.Safe(lines[0]), s.LastDiscoveryAt.UTC().Format("2006-01-02 15:04"))
				for _, line := range lines[1:] {
					table.Row("", cli.Safe(line), "")
				}
			}
		},
	})
}

func transport(s client.MCPServer) string {
	if s.Command != nil {
		return "command"
	}
	return "url"
}

func discovered(s client.MCPServer) string {
	if s.DiscoveredAt == nil {
		return "never"
	}
	return s.DiscoveredAt.UTC().Format("2006-01-02 15:04")
}

// oneLine keeps a description to one row: a tool's description is the
// server's text, and some run to paragraphs.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	const width = 80
	if r := []rune(s); len(r) > width {
		return string(r[:width-1]) + "…"
	}
	return s
}
