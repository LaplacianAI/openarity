package channels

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

func newBotsCmd(opts *cli.Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bots",
		Short: "Add, change and remove the bots of a channel",
		Long: "A channel is a platform account: a Slack workspace, a Telegram bot\n" +
			"account, a WhatsApp number. A bot is one identity in it that speaks for\n" +
			"one agent: a Slack app, a Telegram bot, a WhatsApp trigger word.\n" +
			"Connecting a channel makes its first bot; these add the others.\n\n" +
			"Seeing a channel's bots needs only to be in the team. Adding, changing\n" +
			"or removing one needs channel:write. Custom and dashboard channels have\n" +
			"no bots: the agent comes with each message, or is picked.",
	}

	cmd.AddCommand(
		newBotsListCmd(opts),
		newBotsAddCmd(opts),
		newBotsUpdateCmd(opts),
		newBotsRemoveCmd(opts),
	)
	return cmd
}

// botsOf resolves the team and the channel the first two arguments name.
func botsOf(cmd *cobra.Command, opts *cli.Options, args []string) (*client.ClientWithResponses, uuid.UUID, uuid.UUID, error) {
	api, err := opts.API(cmd.Context())
	if err != nil {
		return nil, uuid.Nil, uuid.Nil, err
	}
	team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
	if err != nil {
		return nil, uuid.Nil, uuid.Nil, err
	}
	channel, err := cli.ResolveChannel(cmd.Context(), api, team, args[1])
	if err != nil {
		return nil, uuid.Nil, uuid.Nil, err
	}
	return api, team, channel, nil
}

// listCommand is `oa channels bots list` for the team and channel as they
// were typed, quoted where a shell needs it.
func listCommand(args []string) string {
	return "oa channels bots list " + shellWord(args[0]) + " " + shellWord(args[1])
}

func shellWord(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\n'\"\\$`") {
		return strconv.Quote(s)
	}
	return s
}

// botAnswers is where a bot answers, with its word when it has one.
func botAnswers(where client.AnswersIn, word string) string {
	if word == "" {
		return string(where)
	}
	return string(where) + " · " + word
}

func newBotsListCmd(opts *cli.Options) *cobra.Command {
	var paging cli.Paging

	cmd := &cobra.Command{
		Use:     "list <team> <channel>",
		Aliases: []string{"ls"},
		Short:   "List a channel's bots",
		Long: "Both arguments take a name or an id. Each bot shows its agent, where it\n" +
			"answers and its word, and which one is the channel's first: that one\n" +
			"goes only with the channel. One page per call; --cursor takes the next.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, team, channel, err := botsOf(cmd, opts, args)
			if err != nil {
				return err
			}
			limit, cursor := paging.Values()
			page, err := cli.Result(api.ListBotsWithResponse(cmd.Context(), team, channel,
				&client.ListBotsParams{Limit: limit, Cursor: cursor}))
			if err != nil {
				return err
			}
			return cli.PrintPage(opts, cli.Page[client.Bot]{
				Items:      page.Items,
				NextCursor: page.NextCursor,
				Empty:      "no bots",
				More:       listCommand(args),
				Row: func(table *printer.Table, b client.Bot) {
					first := ""
					if b.First {
						first = "first"
					}
					table.Row(opts.Styles.Value.Render(cli.Safe(b.Name)), cli.Safe(b.AgentName),
						cli.Safe(botAnswers(b.AnswersIn, b.TriggerWord)), opts.Styles.Muted.Render(first),
						opts.Styles.Muted.Render(b.ID.String()))
				},
			})
		},
	}

	paging.Flags(cmd)
	return cmd
}

func newBotsAddCmd(opts *cli.Options) *cobra.Command {
	var agent, name, answersIn, triggerWord string
	var secrets credentialFlags

	cmd := &cobra.Command{
		Use:   "add <team> <channel>",
		Short: "Add a bot to a channel",
		Long: "Both arguments take a name or an id. Needs channel:write in the team.\n\n" +
			"--agent, required, is the agent the bot speaks for, by name or id: one\n" +
			"agent has one bot in a channel. --name is the bot's, the agent's when\n" +
			"left out.\n\n" +
			"A Slack bot is another Slack app installed in the channel's workspace:\n" +
			"its token on stdin, and the app's own signing secret from a file:\n\n" +
			"    printf %s \"$SLACK_BOT_TOKEN\" | oa channels bots add platform acme \\\n" +
			"        --agent billing --credential-stdin bot_token \\\n" +
			"        --secret-file <(printf %s \"$SLACK_SIGNING_SECRET\")\n\n" +
			"A Telegram bot is another bot from @BotFather; the brain points it here\n" +
			"and generates its signing secret, printed once:\n\n" +
			"    printf %s \"$BOT_TOKEN\" | oa channels bots add platform support \\\n" +
			"        --agent billing --credential-stdin bot_token\n\n" +
			"A WhatsApp bot is a word on the channel's one linked device, with no\n" +
			"credential:\n\n" +
			"    oa channels bots add platform line --agent billing --trigger-word @bill\n\n" +
			"At most one bot of a number answers without a word, and no two words\n" +
			"may be ones a single message could hold. A bot connected anywhere\n" +
			"already, in any team, is refused: a bot has one webhook.\n\n" +
			"--answers-in says where it answers: everywhere (the default), groups\n" +
			"or direct.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(agent) == "" {
				return fmt.Errorf("--agent is required — every bot speaks for an agent (see oa agents list)")
			}
			var body client.AddBotJSONRequestBody
			if cmd.Flags().Changed("name") {
				n := strings.TrimSpace(name)
				if n == "" {
					return fmt.Errorf("--name cannot be empty — leave it out to name the bot after its agent")
				}
				body.Name = &n
			}
			if cmd.Flags().Changed("answers-in") {
				where, err := answersInFlag(answersIn)
				if err != nil {
					return err
				}
				body.AnswersIn = &where
			}
			if cmd.Flags().Changed("trigger-word") {
				w := strings.TrimSpace(triggerWord)
				body.TriggerWord = &w
			}
			var err error
			if body.Credentials, body.SigningSecret, err = secrets.read(cmd); err != nil {
				return err
			}

			api, team, channel, err := botsOf(cmd, opts, args)
			if err != nil {
				return err
			}
			if body.AgentID, err = cli.ResolveAgent(cmd.Context(), api, team, strings.TrimSpace(agent)); err != nil {
				return err
			}

			b, err := cli.Created(api.AddBotWithResponse(cmd.Context(), team, channel, body))
			if err != nil {
				return cli.Needs(err, "channel:write")
			}

			// Notes to stderr, so `-o json > bot.json` stays a document; the
			// secret is in the output, so a table sent to a file keeps it.
			if b.SigningSecret != nil {
				opts.Out.Note(opts.Styles.Muted.Render("the signing secret is shown once and cannot be read back"))
			}
			connectNotes(opts, b)

			return opts.Out.Print(b, printer.Options{
				Table: func(table *printer.Table) {
					row := []string{
						opts.Styles.OK.Render("added"), opts.Styles.Value.Render(cli.Safe(b.Name)),
						opts.Styles.Muted.Render(cli.Safe(b.Provider) + " " + b.ID.String()),
					}
					if b.TriggerWord != "" {
						row = append(row, opts.Styles.Muted.Render("word ")+cli.Safe(b.TriggerWord))
					}
					table.Row(row...)
					if b.SigningSecret != nil {
						table.Row(opts.Styles.OK.Render("secret"), opts.Styles.Value.Render(*b.SigningSecret), "")
					}
				},
			})
		},
	}

	cmd.Flags().StringVar(&agent, "agent", "", "the agent the bot speaks for, by name or id (required)")
	cmd.Flags().StringVar(&name, "name", "", "the bot's name; the agent's when left out")
	cmd.Flags().StringVar(&answersIn, "answers-in", "", "where it answers: everywhere, groups or direct")
	cmd.Flags().StringVar(&triggerWord, "trigger-word", "", "the word a message must hold to ask it, such as @bill (WhatsApp)")
	secrets.flags(cmd)
	return cmd
}

// connectNotes says what the person still has to do for a bot just added or
// given new credentials, and what the brain says of its account.
func connectNotes(opts *cli.Options, b *client.AddedBot) {
	switch {
	case b.Connected:
		opts.Out.Note(cli.Safe(b.Provider) + " now sends this bot's messages to the brain.")
	case b.Provider == "telegram" && b.HookURL != nil && b.SigningSecret != nil:
		// The brain had no public https address to point the bot at.
		opts.Out.Note(telegramHint(*b.HookURL, *b.SigningSecret))
	case b.Provider == "slack" && b.HookURL != nil:
		// Slack has no API to set it: the person pastes it.
		opts.Out.Note(slackHint(*b.HookURL))
	}
	if b.Warnings != nil {
		for _, w := range *b.Warnings {
			opts.Out.Note(opts.Styles.Warn.Render("warning") + " " + cli.Line(w))
		}
	}
}

func newBotsUpdateCmd(opts *cli.Options) *cobra.Command {
	var agent, name, answersIn, triggerWord string
	var secrets credentialFlags

	cmd := &cobra.Command{
		Use:   "update <team> <channel> <bot>",
		Short: "Change a bot's agent, name, where it answers, its word or its token",
		Long: "Each argument takes a name or an id. Needs channel:write in the team.\n" +
			"What you leave out stays as it is.\n\n" +
			"--agent gives the bot another agent to speak for; its next message is\n" +
			"the new agent's, and a run the old one has at work finishes as it\n" +
			"would. --trigger-word \"\" takes the word away (WhatsApp).\n\n" +
			"A new token, with --credential-stdin, is checked with the platform as\n" +
			"a new bot's is and replaces the old; the signing secret stays unless\n" +
			"one comes with it (--secret-file or --secret-stdin). A token for\n" +
			"another Telegram bot lets the old bot go.",
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			var body client.UpdateBotJSONRequestBody
			changed := false
			if cmd.Flags().Changed("name") {
				n := strings.TrimSpace(name)
				if n == "" {
					return fmt.Errorf("--name cannot be empty")
				}
				body.Name, changed = &n, true
			}
			if cmd.Flags().Changed("answers-in") {
				where, err := answersInFlag(answersIn)
				if err != nil {
					return err
				}
				body.AnswersIn, changed = &where, true
			}
			if cmd.Flags().Changed("trigger-word") {
				w := strings.TrimSpace(triggerWord)
				body.TriggerWord, changed = &w, true
			}
			setAgent := cmd.Flags().Changed("agent")
			if setAgent && strings.TrimSpace(agent) == "" {
				return fmt.Errorf("--agent cannot be empty — name the agent the bot speaks for (see oa agents list)")
			}
			var err error
			if body.Credentials, body.SigningSecret, err = secrets.read(cmd); err != nil {
				return err
			}
			if body.SigningSecret != nil && body.Credentials == nil {
				return fmt.Errorf("a new signing secret goes with new credentials — add --credential-stdin")
			}
			if !changed && !setAgent && body.Credentials == nil {
				return fmt.Errorf("pass --agent, --name, --answers-in, --trigger-word or --credential-stdin")
			}

			api, team, channel, err := botsOf(cmd, opts, args)
			if err != nil {
				return err
			}
			bot, err := cli.ResolveBot(cmd.Context(), api, team, channel, args[2], listCommand(args))
			if err != nil {
				return err
			}
			if setAgent {
				id, err := cli.ResolveAgent(cmd.Context(), api, team, strings.TrimSpace(agent))
				if err != nil {
					return err
				}
				body.AgentID = &id
			}

			b, err := cli.Result(api.UpdateBotWithResponse(cmd.Context(), team, channel, bot, body))
			if err != nil {
				return cli.Needs(err, "channel:write")
			}
			if body.Credentials != nil {
				connectNotes(opts, b)
			}

			return opts.Out.Print(b, printer.Options{
				Table: func(table *printer.Table) {
					var what []string
					if body.AgentID != nil {
						what = append(what, cli.Safe(b.AgentName))
					}
					if body.AnswersIn != nil {
						what = append(what, string(b.AnswersIn))
					}
					if body.TriggerWord != nil {
						if b.TriggerWord == "" {
							what = append(what, "no word")
						} else {
							what = append(what, "word "+cli.Safe(b.TriggerWord))
						}
					}
					if body.Credentials != nil {
						what = append(what, "new token checked")
					}
					table.Row(opts.Styles.OK.Render("updated"), opts.Styles.Value.Render(cli.Safe(b.Name)),
						strings.Join(what, " · "), opts.Styles.Muted.Render(b.ID.String()))
				},
			})
		},
	}

	cmd.Flags().StringVar(&agent, "agent", "", "another agent for the bot to speak for, by name or id")
	cmd.Flags().StringVar(&name, "name", "", "the bot's new name")
	cmd.Flags().StringVar(&answersIn, "answers-in", "", "where it answers: everywhere, groups or direct")
	cmd.Flags().StringVar(&triggerWord, "trigger-word", "", `the word a message must hold to ask it; "" takes it away (WhatsApp)`)
	secrets.flags(cmd)
	return cmd
}

func newBotsRemoveCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:     "remove <team> <channel> <bot>",
		Aliases: []string{"rm"},
		Short:   "Remove a bot from its channel",
		Long: "Each argument takes a name or an id. Needs channel:write in the team.\n\n" +
			"The bot and its secret are deleted, then a Telegram bot is told to stop\n" +
			"posting. The channel's first bot carries its hook URL and goes only with\n" +
			"the channel: change its agent instead, or delete the channel.",
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, team, channel, err := botsOf(cmd, opts, args)
			if err != nil {
				return err
			}
			bot, err := cli.ResolveBot(cmd.Context(), api, team, channel, args[2], listCommand(args))
			if err != nil {
				return err
			}
			if err := cli.NoContent(api.RemoveBotWithResponse(cmd.Context(), team, channel, bot)); err != nil {
				return cli.Needs(err, "channel:write")
			}
			return opts.Out.Print(
				client.Bot{ID: bot, ChannelID: channel, TeamID: team, Name: args[2]},
				printer.Options{
					Table: func(table *printer.Table) {
						table.Row(opts.Styles.OK.Render("removed"), opts.Styles.Value.Render(cli.Safe(args[2])),
							opts.Styles.Muted.Render(bot.String()))
					},
				})
		},
	}
}
