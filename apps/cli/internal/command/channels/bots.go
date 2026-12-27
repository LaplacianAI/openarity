package channels

import (
	"fmt"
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
			"one agent: a Slack app, a Telegram bot, a WhatsApp trigger word, a name\n" +
			"people say to the team's app. Connecting a channel makes its first bot;\n" +
			"these add the others.\n\n" +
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
	return "oa channels bots list " + cli.ShellWord(args[0]) + " " + cli.ShellWord(args[1])
}

// botFlags are what add and update say of a bot besides its credentials;
// adding is set where they are declared.
type botFlags struct {
	agent, name, answersIn, triggerWord string
	adding                              bool
}

func (f *botFlags) flags(cmd *cobra.Command) {
	if f.adding {
		cmd.Flags().StringVar(&f.agent, "agent", "", "the agent the bot speaks for, by name or id (required)")
		cmd.Flags().StringVar(&f.name, "name", "", "the bot's name; the agent's when left out")
		cmd.Flags().StringVar(&f.triggerWord, "trigger-word", "", "the word a message must hold to ask it, such as @bill (WhatsApp), or the name people call it by (device)")
	} else {
		cmd.Flags().StringVar(&f.agent, "agent", "", "another agent for the bot to speak for, by name or id")
		cmd.Flags().StringVar(&f.name, "name", "", "the bot's new name")
		cmd.Flags().StringVar(&f.triggerWord, "trigger-word", "",
			`the word a message must hold to ask it, or the name people call it by; "" takes it away (WhatsApp, device)`)
	}
	cmd.Flags().StringVar(&f.answersIn, "answers-in", "", "where it answers: everywhere, groups or direct")
}

// botFields are the fields the flags set, nil for each left out; agent is
// the reference given, empty when none was.
type botFields struct {
	agent     string
	name      *string
	answersIn *client.AnswersIn
	word      *string
}

func (f *botFlags) read(cmd *cobra.Command) (botFields, error) {
	var b botFields
	b.agent = strings.TrimSpace(f.agent)
	switch {
	case b.agent != "":
	case f.adding:
		return b, fmt.Errorf("--agent is required — every bot speaks for an agent (see oa agents list)")
	case cmd.Flags().Changed("agent"):
		return b, fmt.Errorf("--agent cannot be empty — name the agent the bot speaks for (see oa agents list)")
	}
	if cmd.Flags().Changed("name") {
		n := strings.TrimSpace(f.name)
		if n == "" {
			if f.adding {
				return b, fmt.Errorf("--name cannot be empty — leave it out to name the bot after its agent")
			}
			return b, fmt.Errorf("--name cannot be empty — leave it out to keep the bot's name")
		}
		b.name = &n
	}
	if cmd.Flags().Changed("answers-in") {
		where, err := answersInFlag(f.answersIn)
		if err != nil {
			return b, err
		}
		b.answersIn = &where
	}
	if cmd.Flags().Changed("trigger-word") {
		w := strings.TrimSpace(f.triggerWord)
		b.word = &w
	}
	return b, nil
}

// providerAndID is a bot's provider and id, the provider left out when a
// brain from before bots said none.
func providerAndID(b client.AddedBot) string {
	if b.Provider == "" {
		return b.ID.String()
	}
	return cli.Safe(b.Provider) + " " + b.ID.String()
}

// botConnection is what the brain says of a bot's account.
func botConnection(b *client.AddedBot) connection {
	return connection{
		provider: b.Provider, bot: true, word: b.TriggerWord != "", connected: b.Connected,
		hookURL: b.HookURL, secret: b.SigningSecret, warnings: b.Warnings,
	}
}

// secretRow is a signing secret the brain generated, in the output itself:
// a table sent to a file must still hold it.
func secretRow(opts *cli.Options, table *printer.Table, b *client.AddedBot) {
	if b.SigningSecret != nil {
		table.Row(opts.Styles.OK.Render("secret"), opts.Styles.Value.Render(*b.SigningSecret), "")
	}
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
	fields := botFlags{adding: true}
	secrets := credentialFlags{forBot: true}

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
			"A bot of the team's app is the name people call the agent by, as in\n" +
			"\"Coder, why is the build red?\":\n\n" +
			"    oa channels bots add platform \"Openarity app\" --agent coder \\\n" +
			"        --trigger-word Coder\n\n" +
			"At most one bot of a number, or of the app, answers without a word, and\n" +
			"no two words may be ones a single message could hold. A bot connected\n" +
			"anywhere already, in any team, is refused: a bot has one webhook.\n\n" +
			"--answers-in says where it answers: everywhere (the default), groups\n" +
			"or direct.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := fields.read(cmd)
			if err != nil {
				return err
			}
			body := client.AddBotJSONRequestBody{Name: f.name, AnswersIn: f.answersIn, TriggerWord: f.word}
			if body.Credentials, body.SigningSecret, err = secrets.read(cmd); err != nil {
				return err
			}

			api, team, channel, err := botsOf(cmd, opts, args)
			if err != nil {
				return err
			}
			if body.AgentID, err = cli.ResolveAgent(cmd.Context(), api, team, f.agent); err != nil {
				return err
			}

			b, err := cli.Created(api.AddBotWithResponse(cmd.Context(), team, channel, body))
			if err != nil {
				return cli.Needs(err, "channel:write")
			}
			botConnection(b).notes(opts)

			return opts.Out.Print(b, printer.Options{
				Table: func(table *printer.Table) {
					row := []string{
						opts.Styles.OK.Render("added"), opts.Styles.Value.Render(cli.Safe(b.Name)),
						opts.Styles.Muted.Render(providerAndID(*b)),
					}
					if b.TriggerWord != "" {
						row = append(row, opts.Styles.Muted.Render("word ")+cli.Safe(b.TriggerWord))
					}
					table.Row(row...)
					secretRow(opts, table, b)
				},
			})
		},
	}

	fields.flags(cmd)
	secrets.flags(cmd)
	return cmd
}

func newBotsUpdateCmd(opts *cli.Options) *cobra.Command {
	var fields botFlags
	secrets := credentialFlags{forBot: true}

	cmd := &cobra.Command{
		Use:   "update <team> <channel> <bot>",
		Short: "Change a bot's agent, name, where it answers, its word or its token",
		Long: "Each argument takes a name or an id. Needs channel:write in the team.\n" +
			"What you leave out stays as it is.\n\n" +
			"--agent gives the bot another agent to speak for; its next message is\n" +
			"the new agent's, and a run the old one has at work finishes as it\n" +
			"would. --trigger-word \"\" takes away the word (WhatsApp), or the name\n" +
			"people call it by (device): it then goes by its agent's name. Only one\n" +
			"bot of a channel can be without.\n\n" +
			"A new token, with --credential-stdin, is checked with the platform as\n" +
			"a new bot's is and replaces the old; the signing secret stays unless\n" +
			"one comes with it, from --secret-file. A token for\n" +
			"another Telegram bot lets the old bot go.",
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := fields.read(cmd)
			if err != nil {
				return err
			}
			if f.agent == "" && f.name == nil && f.answersIn == nil && f.word == nil &&
				!cmd.Flags().Changed("credential-stdin") && !cmd.Flags().Changed("secret-file") {
				return fmt.Errorf("pass --agent, --name, --answers-in, --trigger-word or --credential-stdin")
			}
			body := client.UpdateBotJSONRequestBody{Name: f.name, AnswersIn: f.answersIn, TriggerWord: f.word}
			if body.Credentials, body.SigningSecret, err = secrets.read(cmd); err != nil {
				return err
			}

			api, team, channel, err := botsOf(cmd, opts, args)
			if err != nil {
				return err
			}
			bot, err := cli.ResolveBot(cmd.Context(), api, team, channel, args[2], listCommand(args))
			if err != nil {
				return err
			}
			if f.agent != "" {
				id, err := cli.ResolveAgent(cmd.Context(), api, team, f.agent)
				if err != nil {
					return err
				}
				body.AgentID = &id
			}

			b, err := cli.Result(api.UpdateBotWithResponse(cmd.Context(), team, channel, bot, body))
			if err != nil {
				return cli.Needs(err, "channel:write")
			}
			// A change that leaves the account alone has nothing to say of it;
			// one the brain sent a secret back for has, whatever was changed.
			if body.Credentials != nil || b.SigningSecret != nil {
				botConnection(b).notes(opts)
			}

			return opts.Out.Print(b, printer.Options{
				Table: func(table *printer.Table) {
					var what []string
					if body.Name != nil {
						what = append(what, "renamed")
					}
					if body.AgentID != nil {
						what = append(what, "agent "+cli.Safe(b.AgentName))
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
					secretRow(opts, table, b)
				},
			})
		},
	}

	fields.flags(cmd)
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
			// What went is only what was named: the brain says no more of it.
			gone := removedBot{ID: bot, ChannelID: channel, TeamID: team}
			return opts.Out.Print(gone, printer.Options{
				Table: func(table *printer.Table) {
					row := []string{opts.Styles.OK.Render("removed")}
					if ref := strings.TrimSpace(args[2]); ref != bot.String() {
						row = append(row, opts.Styles.Value.Render(cli.Safe(ref)))
					}
					table.Row(append(row, opts.Styles.Muted.Render(bot.String()))...)
				},
			})
		},
	}
}

// removedBot is the bot remove took away, by its ids.
type removedBot struct {
	ID        uuid.UUID `json:"id" yaml:"id"`
	ChannelID uuid.UUID `json:"channel_id" yaml:"channel_id"`
	TeamID    uuid.UUID `json:"team_id" yaml:"team_id"`
}
