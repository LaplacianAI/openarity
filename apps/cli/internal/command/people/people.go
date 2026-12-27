// Package people is `oa people`: a team's people and whoever else is in its
// chats, each with their accounts on the team's channels and what agents know
// of them.
package people

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

// spokeLayout is when a person last spoke, in UTC as the CLI shows times.
const spokeLayout = "2006-01-02 15:04 UTC"

// latestChars is the most shown of the newest line agents know of someone.
const latestChars = 60

func New(opts *cli.Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "people",
		Short: "A team's people, and who they are on its channels",
		Long: "A team's people are its members: those who sign in of their own, and\n" +
			"those a channel let in. Each holds their accounts on the team's\n" +
			"channels: a Slack user, a Telegram id, a phone number. Whoever else is\n" +
			"in the team's chats, other companies' bots among them, is listed too\n" +
			"for those who may read every conversation.",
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
			"With session:read_all too, it lists other companies' bots and people\n" +
			"not let in, and the newest line agents know of each, with how many\n" +
			"more there are: `oa memory list <team> --about <name>` shows them all.\n\n" +
			"--channel keeps those with an account on that channel, by name or\n" +
			"id. --kind signin or --kind channel keeps one way in, and --kind bot\n" +
			"other companies' bots, let in or not. --query keeps\n" +
			"those whose name or email holds it, ignoring case.\n\n" +
			"The last column is the user's id or, for someone not let in, the id\n" +
			"of who they are in a chat, which --about takes.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			params := client.ListTeamPeopleParams{}
			params.Limit, params.Cursor = paging.Values()
			more := "oa people list " + args[0]

			if cmd.Flags().Changed("kind") {
				k := client.ListTeamPeopleParamsKind(kind)
				if !k.Valid() {
					return fmt.Errorf("--kind is signin, channel or bot, not %q", kind)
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
				needs := "channel:read"
				if kind == string(client.ListTeamPeopleParamsKindBot) {
					needs += " and session:read_all"
				}
				return cli.Needs(err, needs)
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
					role, id := opts.Styles.Muted.Render("none"), p.PersonID
					if p.Role != nil {
						role, id = opts.Styles.Value.Render(*p.Role), p.UserID
					}
					spoke := opts.Styles.Muted.Render("never spoke")
					if p.LastSpokeAt != nil {
						spoke = opts.Styles.Muted.Render(p.LastSpokeAt.UTC().Format(spokeLayout))
					}
					table.Row(
						cli.SafeName(name),
						role,
						opts.Styles.Muted.Render(way(p)),
						accounts(opts, p.Accounts),
						known(opts, p.Known),
						spoke,
						opts.Styles.Muted.Render(shown(id)),
					)
				},
			})
		},
	}

	cmd.Flags().StringVar(&channel, "channel", "", "only people with an account on this channel (name or id)")
	cmd.Flags().StringVar(&kind, "kind", "", "only those who sign in (signin), a channel let in (channel) or are bots (bot)")
	cmd.Flags().StringVar(&query, "query", "", "only those whose name or email holds this, ignoring case")
	paging.Flags(cmd)
	return cmd
}

// way is how someone is in the team, or that they are not. Whether a bot is
// let in is its role's to say.
func way(p client.Person) string {
	switch {
	case p.Bot:
		return string(client.ListTeamPeopleParamsKindBot)
	case p.UserID == nil:
		return "not let in"
	case p.ChannelUser:
		return string(client.ListTeamPeopleParamsKindChannel)
	default:
		return string(client.ListTeamPeopleParamsKindSignin)
	}
}

// known is the newest line agents know of someone and how many more there are;
// nothing for one in no chat, or when the caller may not be told.
func known(opts *cli.Options, k *client.PersonKnown) string {
	switch {
	case k == nil:
		return ""
	case k.Total == 0:
		return opts.Styles.Muted.Render("nothing known")
	}
	line := cli.Line(cli.OneLine(k.Latest, latestChars))
	if k.Total > 1 {
		line += opts.Styles.Muted.Render(fmt.Sprintf(" (+%d)", k.Total-1))
	}
	return line
}

// shown is an id, or nothing.
func shown(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// accounts is a person's accounts as one cell: each channel's name and who
// they are there.
func accounts(opts *cli.Options, list []client.PersonAccount) string {
	if len(list) == 0 {
		return opts.Styles.Muted.Render("no accounts")
	}
	parts := make([]string, len(list))
	for i, a := range list {
		parts[i] = cli.Safe(a.ChannelName)
		// The account of someone not let in is not told.
		if a.SenderRef != nil {
			parts[i] += " " + opts.Styles.Value.Render(strconv.QuoteToGraphic(*a.SenderRef))
		}
	}
	return strings.Join(parts, ", ")
}
