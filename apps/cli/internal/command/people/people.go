// Package people is `oa people`: a team's people, each with their accounts on
// the team's channels.
package people

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

// spokeLayout is when a person last spoke, in UTC as the CLI shows times.
const spokeLayout = "2006-01-02 15:04 UTC"

func New(opts *cli.Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "people",
		Short: "A team's people, and who they are on its channels",
		Long: "A team's people are its members: those who sign in of their own, and\n" +
			"those a channel let in. Each holds their accounts on the team's\n" +
			"channels: a Slack user, a Telegram id, a phone number.",
	}

	cmd.AddCommand(newListCmd(opts))
	return cmd
}

func newListCmd(opts *cli.Options) *cobra.Command {
	var paging cli.Paging
	var channel, kind, query string

	cmd := &cobra.Command{
		Use:     "list <team>",
		Aliases: []string{"ls"},
		Short:   "List a team's people, by name",
		Long: "Each person's role, how they came in (signin or channel), their\n" +
			"accounts on the team's channels and when they last said something\n" +
			"on one. Needs channel:read in the team, as a channel's senders do:\n" +
			"an account can be a phone number.\n\n" +
			"--channel keeps those with an account on that channel, by name or\n" +
			"id. --kind signin or --kind channel keeps one way in. --query keeps\n" +
			"those whose name or email holds it, ignoring case.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			params := client.ListTeamPeopleParams{}
			params.Limit, params.Cursor = paging.Values()
			more := "oa people list " + args[0]

			if cmd.Flags().Changed("kind") {
				k := client.ListTeamPeopleParamsKind(kind)
				if !k.Valid() {
					return fmt.Errorf("--kind is signin or channel, not %q", kind)
				}
				params.Kind = &k
				more += " --kind " + kind
			}
			channel = strings.TrimSpace(channel)
			if cmd.Flags().Changed("channel") && channel == "" {
				return fmt.Errorf("--channel names a channel, by name or id; leave it out for everyone")
			}
			if q := strings.TrimSpace(query); q != "" {
				params.Q = &q
				more += " --query " + strconv.Quote(q)
			}

			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("channel") {
				id, err := cli.ResolveChannel(cmd.Context(), api, team, channel)
				if err != nil {
					return err
				}
				params.Channel = &id
				more += " --channel " + strconv.Quote(channel)
			}

			page, err := cli.Result(api.ListTeamPeopleWithResponse(cmd.Context(), team, &params))
			if err != nil {
				return cli.Needs(err, "channel:read")
			}

			return cli.PrintPage(opts, cli.Page[client.Person]{
				Items:      page.Items,
				NextCursor: page.NextCursor,
				Empty:      "nobody",
				More:       more,
				Row: func(table *printer.Table, p client.Person) {
					name := p.Name
					if name == "" {
						name = "(no name)"
					}
					way := client.ListTeamPeopleParamsKindSignin
					if p.ChannelUser {
						way = client.ListTeamPeopleParamsKindChannel
					}
					spoke := opts.Styles.Muted.Render("never spoke")
					if p.LastSpokeAt != nil {
						spoke = opts.Styles.Muted.Render(p.LastSpokeAt.UTC().Format(spokeLayout))
					}
					table.Row(
						cli.SafeName(name),
						opts.Styles.Value.Render(p.Role),
						opts.Styles.Muted.Render(string(way)),
						accounts(opts, p.Accounts),
						spoke,
						opts.Styles.Muted.Render(p.UserID.String()),
					)
				},
			})
		},
	}

	cmd.Flags().StringVar(&channel, "channel", "", "only people with an account on this channel (name or id)")
	cmd.Flags().StringVar(&kind, "kind", "", "only those who sign in (signin) or a channel let in (channel)")
	cmd.Flags().StringVar(&query, "query", "", "only those whose name or email holds this, ignoring case")
	paging.Flags(cmd)
	return cmd
}

// accounts is a person's accounts as one cell: each channel's name and who
// they are there.
func accounts(opts *cli.Options, list []client.PersonAccount) string {
	if len(list) == 0 {
		return opts.Styles.Muted.Render("no accounts")
	}
	parts := make([]string, len(list))
	for i, a := range list {
		parts[i] = cli.Safe(a.ChannelName) + " " + opts.Styles.Value.Render(strconv.QuoteToGraphic(a.SenderRef))
	}
	return strings.Join(parts, ", ")
}
